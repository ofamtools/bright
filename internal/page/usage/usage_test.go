package usage

import (
	"iter"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	page.Snapshot
	records []domain.Record
	search  string
	now     time.Time
}

var testSnapVer atomic.Int64

func (fakeSnap) Version() int64 { return testSnapVer.Add(1) }
func (fakeSnap) Epoch() int64   { return 0 }

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	if kind != "provider_usage" {
		return slices.Values([]domain.Record(nil))
	}
	return slices.Values(f.records)
}
func (f fakeSnap) Search() string                          { return f.search }
func (f fakeSnap) Now() time.Time                          { return f.now }
func (f fakeSnap) Starred(rec domain.Record) bool          { return rec.BoolProp("starred") }
func (f fakeSnap) Flag(_ string, fallback bool) bool       { return fallback }
func (f fakeSnap) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{} }

func sampleRecords() []domain.Record {
	return []domain.Record{
		{
			ID: "usage-google", Kind: "provider_usage",
			Props: map[string]any{
				"title": "Google · Gemini / Antigravity", "provider": "google", "plan": "pro",
				"accountLabel": "owner@example.com", "status": "ok",
				"sessionUsedPct": 6.4, "weeklyUsedPct": 17.2, "dailyUsedPct": -1,
				"tokensUsed": int64(71_800_000_000), "costUsd": 0.0,
				"turnCount": 1388, "turnsToday": 360, "summaryCount": 12,
				"sessionsCount": 215, "sessions24h": 18, "sessions7d": 64,
				"messagesCount": 1420, "promptsToday": 45,
				"resetAt": "2026-12-30T00:00:00Z", "checkedAt": "2026-12-29T19:28:00Z",
				"source":       "agy-cli+local-logs+mabuchii-store",
				"quotaBuckets": "Gemini Models · Weekly: 17.2% used (82.8% left, resets in 4d 2h)\nGemini Models · 5-Hour: 6.4% used (93.6% left, resets in 4h 30m)",
				"notes":        "agy conversations: 215 total (18 24h, 64 7d); mabuchii store: 1388 turns (360 today)",
			},
		},
		{
			ID: "usage-anthropic", Kind: "provider_usage",
			Props: map[string]any{
				"title": "Anthropic · Claude", "provider": "anthropic", "plan": "claude-opus-4-6",
				"status": "ok", "sessionUsedPct": -1, "weeklyUsedPct": -1, "dailyUsedPct": -1,
				"tokensUsed": int64(9_300_000), "costUsd": 14.5,
				"turnCount": 120, "turnsToday": 15, "sessionsCount": 42, "messagesCount": 510,
				"checkedAt": "2026-12-29T19:25:00Z", "source": "local-logs+mabuchii-store",
				"quotaBuckets": "claude-opus-4-6: 9.3M tok ($14.50)",
				"notes":        "claude stats: 42 sessions, 510 messages",
			},
		},
		{
			ID: "usage-openai", Kind: "provider_usage",
			Props: map[string]any{
				"title": "OpenAI · Codex", "provider": "openai", "plan": "prolite",
				"status": "warning", "sessionUsedPct": -1, "weeklyUsedPct": 88.0, "dailyUsedPct": -1,
				"tokensUsed": int64(2_100_000), "costUsd": 0.0,
				"turnCount": 55, "turnsToday": 9, "sessionsCount": 12,
				"resetAt": "2027-01-03T12:00:00Z", "checkedAt": "2026-12-29T19:20:00Z",
				"source":       "local-logs+mabuchii-store",
				"quotaBuckets": "Codex · Weekly (7d): 88.0% used (12.0% left, resets in 4d 16h)",
				"notes":        "codex sessions: 12 scanned (2.1M tok)",
			},
		},
	}
}

func screenText(scr *render.Screen) string {
	w, h := scr.Size()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestUsageDashboardRenderAndInspector(t *testing.T) {
	now := time.Date(2026, 12, 29, 19, 30, 0, 0, time.UTC)
	snap := fakeSnap{records: sampleRecords(), now: now}
	p := Spec().New()
	scr := render.NewScreen(140, 36)
	pal := render.DefaultPalette()

	p.Do(page.Settle{W: 140, H: 36}, snap)
	scr.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 36}, Palette: pal, Live: true}, snap)

	text := screenText(scr)
	for _, want := range []string{
		"TOTAL TOKENS", "71.8B",
		"TURNS (TOTAL / TODAY)", "1,563",
		"PROVIDERS STATUS", "1 Warn · 2 OK",
		"LAST SYNCED", "2m ago",
		"Google · Gemini / Antigravity", "Anthropic · Claude", "OpenAI · Codex",
		"17.2%", "6.4%", "88%", "—",
		"QUOTA & LIMITS", "TOKENS & ACTIVITY", "SOURCE & SYNC",
		"Gemini Models · Weekly",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("expected dashboard frame to contain %q", want)
		}
	}
	if strings.Contains(text, `"remaining_fraction"`) || strings.Contains(text, `"modelUsage"`) {
		t.Fatalf("dashboard leaked raw JSON onto screen")
	}

	// Verify hit zones for Refresh All, status chips, sort chips, cards, and inspector exist.
	for _, hz := range []struct {
		kind, id string
		idx      int
	}{
		{"action", "refresh_all", 0},
		{"status", "warning", 0},
		{"sort", "quota", 0},
		{"card", "usage-google", 0},
		{"inspector", "inspector", 0},
	} {
		if _, ok := scr.FindHit("page", hz.kind, hz.id, hz.idx); !ok {
			t.Errorf("missing hit zone kind=%s id=%s idx=%d", hz.kind, hz.id, hz.idx)
		}
	}
}

func TestUsageNavigationFilteringSortingAndActions(t *testing.T) {
	now := time.Date(2026, 12, 29, 19, 30, 0, 0, time.UTC)
	snap := fakeSnap{records: sampleRecords(), now: now}
	p := Spec().New()
	p.Do(page.Settle{W: 140, H: 36}, snap)

	// 2D motion right moves across cards and never enters insert mode.
	for _, in := range []page.Intent{page.Column{Step: 1}, page.Column{Step: -1}, page.Select{Index: 2}} {
		effs := p.Do(in, snap)
		for _, e := range effs {
			if m, ok := e.(page.Mode); ok && m.Insert {
				t.Fatalf("motion %T must never enter insert mode", in)
			}
		}
	}
	if f := p.Facts(snap); !f.HasFocused || f.Focused.ID != "usage-openai" {
		t.Fatalf("expected focused usage-openai, got %+v", f.Focused.ID)
	}

	// Refresh focused provider targets openai; Refresh All targets all.
	effOne := p.Do(page.Command{Name: "refresh_one"}, snap)
	if len(effOne) != 1 {
		t.Fatalf("expected 1 effect for refresh_one, got %d", len(effOne))
	}
	if run, ok := effOne[0].(page.Run); !ok || run.Action != "usage.refresh" || run.Args["provider"] != "openai" {
		t.Fatalf("unexpected refresh_one effect: %#v", effOne[0])
	}
	effAll := p.Do(page.Command{Name: "refresh_all"}, snap)
	if run, ok := effAll[0].(page.Run); !ok || run.Action != "usage.refresh" || len(run.Args) != 0 {
		t.Fatalf("unexpected refresh_all effect: %#v", effAll[0])
	}

	// Tab toggles between cards and inspector panes.
	p.Do(page.Command{Name: "toggle_pane"}, snap)
	if p.Facts(snap).Extra["pane"] != "inspector" {
		t.Fatalf("expected inspector pane after tab")
	}
	p.Do(page.Column{Step: -1}, snap)
	if p.Facts(snap).Extra["pane"] != "cards" {
		t.Fatalf("expected cards pane after h from inspector")
	}

	// Click status filter chip "warning" narrows to OpenAI only.
	p.Do(page.Click{Kind: "status", ID: "warning"}, snap)
	if f := p.Facts(snap); f.Cursor.Size != 1 || f.Focused.ID != "usage-openai" {
		t.Fatalf("warning filter failed: size=%d focused=%s", f.Cursor.Size, f.Focused.ID)
	}

	// Reveal clears filter to bring hidden Google record into focus.
	p.Do(page.Reveal{Record: sampleRecords()[0]}, snap)
	if f := p.Facts(snap); f.Focused.ID != "usage-google" || f.Extra["statusFilter"] != "all" {
		t.Fatalf("reveal failed: focused=%s filter=%s", f.Focused.ID, f.Extra["statusFilter"])
	}

	// Sort by quota puts OpenAI (88%) first.
	p.Do(page.Click{Kind: "sort", ID: "quota"}, snap)
	p.Do(page.Select{Index: 0}, snap)
	if f := p.Facts(snap); f.Focused.ID != "usage-openai" {
		t.Fatalf("quota sort expected usage-openai first, got %s", f.Focused.ID)
	}

	// Narrow layout (<100 cols) renders stacked grid + inspector cleanly without panic.
	scr := render.NewScreen(80, 32)
	p.Do(page.Settle{W: 80, H: 32}, snap)
	scr.BeginFrame(render.DefaultPalette().Bg)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 80, H: 32}, Palette: render.DefaultPalette(), Live: true}, snap)
	if !strings.Contains(screenText(scr), "QUOTA & LIMITS") {
		t.Fatalf("narrow layout missing inspector")
	}
}

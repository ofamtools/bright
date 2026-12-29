package feed

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
)

type scopedFeedSnap struct {
	fakeSnap
	projects    map[domain.Ref][]domain.Record
	linkedTasks map[domain.Ref][]string
}

func (s scopedFeedSnap) Projects(ref domain.Ref) []domain.Record {
	return s.projects[ref]
}

func (s scopedFeedSnap) LinkedTasks(ref domain.Ref) []string {
	return s.linkedTasks[ref]
}

func renderFeedRow(scr *render.Screen, y int) string {
	w, _ := scr.Size()
	var sb strings.Builder
	for x := 0; x < w; x++ {
		c := scr.CellAt(x, y)
		if c.Width == 0 {
			continue
		}
		r := c.Rune
		if r == 0 {
			r = ' '
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func TestFeedActiveScopeFilteringOptOutAndNonFocusChip(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	trByPane := domain.Record{
		ID: "tr-pane", Kind: "turn", CreatedAt: t0.Add(4 * time.Minute),
		Props: map[string]any{"prompt": "Auth pane turn", "paneId": "p-auth", "status": "done"},
	}
	trByTask := domain.Record{
		ID: "tr-task", Kind: "turn", CreatedAt: t0.Add(3 * time.Minute),
		Props: map[string]any{"prompt": "Auth task turn", "paneId": "p-other", "taskId": "t-auth", "status": "done"},
	}
	trByProject := domain.Record{
		ID: "tr-proj", Kind: "turn", CreatedAt: t0.Add(2 * time.Minute),
		Props: map[string]any{"prompt": "Auth project turn", "paneId": "p-proj", "status": "done"},
	}
	trByTag := domain.Record{
		ID: "tr-tag", Kind: "turn", CreatedAt: t0.Add(time.Minute),
		Props: map[string]any{"prompt": "Auth tag turn", "paneId": "p-tag", "tags": []any{"security"}, "status": "done"},
	}
	trOut := domain.Record{
		ID: "tr-out", Kind: "turn", CreatedAt: t0,
		Props: map[string]any{"prompt": "Unrelated billing turn", "paneId": "p-bill", "taskId": "t-bill", "status": "done"},
	}

	qIn := domain.Record{
		ID: "q-in", Kind: "question",
		Props: map[string]any{"title": "Auth token rotation?", "taskId": "t-auth", "status": "open"},
	}
	qOut := domain.Record{
		ID: "q-out", Kind: "question",
		Props: map[string]any{"title": "Billing invoice format?", "taskId": "t-bill", "status": "open"},
	}

	scopeRec := domain.Record{
		ID:   "sc-auth",
		Kind: "scope",
		Props: map[string]any{
			"title":       "Auth Sprint",
			"icon":        "◎",
			"color":       "violet",
			"paneIds":     []any{"p-auth"},
			"taskIds":     []any{"t-auth"},
			"projectIds":  []any{"proj-auth"},
			"tags":        []any{"security"},
			"filterQuery": "auth",
			"active":      true,
		},
	}

	s := scopedFeedSnap{
		fakeSnap: fakeSnap{
			records: map[string][]domain.Record{
				"turn":     {trByPane, trByTask, trByProject, trByTag, trOut},
				"question": {qIn, qOut},
				"scope":    {scopeRec},
				"setting": {
					{ID: "scope.active", Kind: "setting", Props: map[string]any{"value": "sc-auth"}},
				},
			},
			latest: map[string]time.Time{
				"p-auth":  trByPane.CreatedAt,
				"p-other": trByTask.CreatedAt,
				"p-proj":  trByProject.CreatedAt,
				"p-tag":   trByTag.CreatedAt,
				"p-bill":  trOut.CreatedAt,
			},
			dotFocus: -1,
			flags:    map[string]bool{"ui.scope_enabled": true},
		},
		projects: map[domain.Ref][]domain.Record{
			trByProject.Ref(): {{ID: "proj-auth", Kind: "project"}},
		},
	}

	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New()

	// Active scope filters turns down to the 4 matching cards (pane, task, project edge, tag) + filterQuery "auth".
	if got := p.Facts(s).Cursor.Size; got != 4 {
		t.Fatalf("scoped feed turn count = %d, want 4", got)
	}
	// Signals view also filters via page.ScopeMatches (q-in matches, q-out hidden).
	p.Do(Filter("signals"), s)
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "q-in" {
		t.Fatalf("scoped signals = size:%d focused:%s, want size:1 focused:q-in", f.Cursor.Size, f.Focused.ID)
	}
	p.Do(Filter("signals"), s)

	// Draw filter strip: renders non-Focus scope chip ("◎ Auth Sprint") using pal.Violet, never pal.Focus/pal.FocusBg!
	pal := render.DefaultPalette()
	scr := render.NewScreen(140, 30)
	p.Do(page.Settle{W: 140, H: 30}, s)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 30}, Palette: pal, Live: true}, s)

	row1 := renderFeedRow(scr, 1)
	if !strings.Contains(row1, "◎ Auth Sprint") {
		t.Fatalf("expected active scope chip in feed filter strip, got row1=%q", row1)
	}
	// Every cell in the filter strip row must be strictly non-Focus!
	for x := 0; x < 140; x++ {
		cell := scr.CellAt(x, 1)
		if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
			t.Fatalf("feed filter strip scope chip must never use Focus colors at x=%d: %+v", x, cell)
		}
	}
	// Verify the chip actually painted with pal.Violet background.
	foundViolet := false
	for x := 0; x < 140; x++ {
		if scr.CellAt(x, 1).BG == pal.Violet {
			foundViolet = true
			break
		}
	}
	if !foundViolet {
		t.Fatalf("expected scope chip in feed filter strip to paint with pal.Violet")
	}

	// Opt-out via ui.scope_enabled=false restores all 5 turns and both signals, and hides the chip!
	s.flags["ui.scope_enabled"] = false
	if got := p.Facts(s).Cursor.Size; got != 5 {
		t.Fatalf("opt-out turn count = %d, want 5", got)
	}
	p.Do(Filter("signals"), s)
	if got := p.Facts(s).Cursor.Size; got != 2 {
		t.Fatalf("opt-out signal count = %d, want 2", got)
	}
	p.Do(Filter("signals"), s)
	scrOff := render.NewScreen(140, 30)
	p.Do(page.Settle{W: 140, H: 30}, s)
	p.Draw(page.Canvas{Screen: scrOff, Area: render.Rect{W: 140, H: 30}, Palette: pal, Live: true}, s)
	if strings.Contains(renderFeedRow(scrOff, 1), "◎ Auth Sprint") {
		t.Fatalf("opt-out must hide scope chip, got row1=%q", renderFeedRow(scrOff, 1))
	}
}

func TestComposerProjectLabelNamesTheProjectOfTheLaunch(t *testing.T) {
	for _, tc := range []struct {
		name, active, want string
		scoped             []any
	}{
		{name: "nothing active", want: "auto"},
		{name: "tag-only scope", scoped: []any{}, want: "auto"},
		{name: "tag-only scope and active project", scoped: []any{}, active: "proj-a", want: "Alpha"},
		{name: "scope of many projects", scoped: []any{"proj-a", "proj-b"}, want: "auto"},
		{name: "scope of one project", scoped: []any{"proj-b"}, active: "proj-a", want: "Beta"},
		{name: "active project without scope", active: "proj-a", want: "Alpha"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := []domain.Record{{ID: "project.active", Kind: "setting", Props: map[string]any{"value": tc.active}}}
			if tc.scoped != nil {
				settings = append(settings, domain.Record{ID: "scope.active", Kind: "setting", Props: map[string]any{"value": "sc"}})
			}
			s := fakeSnap{records: map[string][]domain.Record{
				"setting": settings,
				"scope":   {{ID: "sc", Kind: "scope", Props: map[string]any{"title": "Security", "tags": []any{"security"}, "projectIds": tc.scoped}}},
				"project": {
					{ID: "proj-a", Kind: "project", Props: map[string]any{"title": "Alpha"}},
					{ID: "proj-b", Kind: "project", Props: map[string]any{"title": "Beta"}},
				},
			}, flags: map[string]bool{"ui.scope_enabled": true}}
			p := &Page{composer: composer.New()}
			if got := p.composerProjectLabel(s); got != tc.want {
				t.Errorf("label = %q, want %q", got, tc.want)
			}
		})
	}
}

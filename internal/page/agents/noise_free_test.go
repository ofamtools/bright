package agents

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type nfWorld struct {
	world
	now       time.Time
	panes     []page.Pane
	turns     []domain.Record
	artifacts []domain.Record
	flags     map[string]bool
}

func (w nfWorld) Workspace(taskID string) []page.Pane {
	if len(w.panes) == 0 {
		return w.world.Workspace(taskID)
	}
	var out []page.Pane
	for _, p := range w.panes {
		if taskID == "" || p.Task == taskID {
			out = append(out, p)
		}
	}
	return out
}

func (w nfWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "turn" {
		return slices.Values(w.turns)
	}
	return slices.Values([]domain.Record(nil))
}

func (w nfWorld) Artifacts(paneID, _ string) []domain.Record {
	var out []domain.Record
	for _, a := range w.artifacts {
		pid := strings.TrimSpace(a.StringProp("paneId"))
		if pid == "" || pid == paneID {
			out = append(out, a)
		}
	}
	return out
}

func (w nfWorld) Flag(setting string, fallback bool) bool {
	if w.flags != nil {
		if v, ok := w.flags[setting]; ok {
			return v
		}
	}
	return w.world.Flag(setting, fallback)
}

func (w nfWorld) Now() time.Time {
	if !w.now.IsZero() {
		return w.now
	}
	return time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
}

func (w nfWorld) Style(kind string) (string, string) {
	switch kind {
	case "pr":
		return "⌥", "pink"
	case "document":
		return "▤", "cyan"
	case "question":
		return "?", "amber"
	default:
		return "◆", "violet"
	}
}

func screenText(sc *render.Screen) string {
	w, h := sc.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func rectText(sc *render.Screen, r render.Rect) string {
	var b strings.Builder
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			ch := sc.CellAt(x, y).Rune
			if ch == 0 {
				ch = ' '
			}
			b.WriteRune(ch)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestNoiseFreePerPaneToggleAndDefaultSetting(t *testing.T) {
	s := nfWorld{
		world: world{layout: "grid"},
		panes: []page.Pane{
			{Record: domain.Record{Kind: "pane", ID: "p0", Props: map[string]any{"title": "Alpha", "runStatus": "running"}}, Task: "t1"},
			{Record: domain.Record{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Beta", "runStatus": "idle"}}, Task: "t1"},
		},
		flags: map[string]bool{},
	}
	p := Spec().New()

	// Default is false: both panes render live terminals.
	_, terms := draw(p, s, 120, 30)
	if len(terms) != 2 {
		t.Fatalf("expected 2 live terminals by default, got %d", len(terms))
	}
	if f := p.Facts(s); f.Extra["noiseFree"] != "" {
		t.Fatalf("expected noiseFree empty by default, got %q", f.Extra["noiseFree"])
	}

	// Toggle focused pane p0 -> only p0 switches to Noise-Free; p1 stays live terminal.
	effs := p.Do(page.Command{Name: "toggle_noise_free"}, s)
	if len(effs) == 0 {
		t.Fatal("expected status effect on toggle_noise_free")
	}
	if f := p.Facts(s); f.Extra["noiseFree"] != "true" {
		t.Fatalf("expected noiseFree=true on p0, got %+v", f.Extra)
	}
	sc, terms := draw(p, s, 120, 30)
	if len(terms) != 1 || terms[0].Pane != "p1" {
		t.Fatalf("expected only p1 live terminal after toggling p0, got %+v", terms)
	}
	txt := screenText(sc)
	if !strings.Contains(txt, "· clean") {
		t.Fatalf("expected header badge '· clean' on Noise-Free pane:\n%s", txt)
	}
	if !strings.Contains(txt, "No turns captured yet") {
		t.Fatalf("expected clean empty state message when 0 turns:\n%s", txt)
	}

	// Switch to p1: noiseFree should be false on p1.
	p.Do(Pane(1), s)
	if f := p.Facts(s); f.Extra["noiseFree"] != "" {
		t.Fatalf("expected p1 to remain live terminal, got %+v", f.Extra)
	}

	// Enable ui.pane_noise_free_default=true: p1 becomes Noise-Free, and toggling p1 overrides it back to live.
	s.flags[settingNoiseFreeDefault] = true
	if f := p.Facts(s); f.Extra["noiseFree"] != "true" {
		t.Fatalf("expected p1 to follow ui.pane_noise_free_default=true, got %+v", f.Extra)
	}
	_, terms = draw(p, s, 120, 30)
	if len(terms) != 0 {
		t.Fatalf("expected 0 live terminals when default is true and both are noise-free, got %+v", terms)
	}
	p.Do(page.Command{Name: "toggle_noise_free"}, s)
	_, terms = draw(p, s, 120, 30)
	if len(terms) != 1 || terms[0].Pane != "p1" {
		t.Fatalf("expected p1 toggled back to live while p0 stays Noise-Free, got %+v", terms)
	}
}

func TestNoiseFreeChronologicalStylingAndZeroFocusLeak(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 10, 0, 0, time.UTC)
	s := nfWorld{
		world: world{layout: "focus"},
		now:   now,
		panes: []page.Pane{
			{Record: domain.Record{Kind: "pane", ID: "p0", Props: map[string]any{"title": "Builder", "harness": "claude", "runStatus": "done"}}, Task: "t1"},
		},
		turns: []domain.Record{
			// Deliberately out of order to verify chronological sorting (oldest -> newest at bottom).
			{
				Kind: "turn", ID: "turn-2", CreatedAt: now.Add(-2 * time.Minute),
				Props: map[string]any{
					"paneId":   "p0",
					"harness":  "claude",
					"prompt":   "Second prompt: ship the fix",
					"response": "<thinking>secret inner thoughts</thinking>\n<tool_call>{\"tool\":\"bash\",\"command\":\"go test\"}</tool_call>\n{\"type\":\"tool_use\",\"name\":\"read_file\",\"input\":{\"path\":\"a.go\"}}\nAll tests pass now.",
					"thinking": "Extra stored reasoning blob",
					"commandResults": []map[string]any{
						{"title": "Run tests", "command": "go test ./...", "exitCode": 0, "output": "ok bright/internal/page/agents"},
					},
					"touchedFiles": []string{"internal/page/agents/noise_free.go"},
				},
			},
			{
				Kind: "turn", ID: "turn-1", CreatedAt: now.Add(-8 * time.Minute),
				Props: map[string]any{
					"paneId":   "p0",
					"harness":  "claude",
					"prompt":   "First prompt: inspect the layout",
					"response": "Layout looks clean and modular.",
				},
			},
		},
		artifacts: []domain.Record{
			{Kind: "pr", ID: "pr-42", Props: map[string]any{"paneId": "p0", "turnId": "turn-2", "title": "Add Noise-Free Pane View"}},
		},
		flags: map[string]bool{
			settingNoiseFreeDefault: true,
		},
	}

	p := Spec().New()
	sc, terms := draw(p, s, 120, 36)
	if len(terms) != 0 {
		t.Fatalf("expected 0 live terminals in Noise-Free mode, got %d", len(terms))
	}

	ap := p.(*Page)
	_, inner, ok := ap.paneInnerRect("p0", 120, 36, s)
	if !ok {
		t.Fatal("expected inner rect for p0")
	}
	body := rectText(sc, inner)

	// Chronological order: Turn 1 above Turn 2, latest turn at the bottom!
	idxT1 := strings.Index(body, "Turn 1")
	idxT2 := strings.Index(body, "Turn 2")
	idxP1 := strings.Index(body, "First prompt: inspect the layout")
	idxP2 := strings.Index(body, "Second prompt: ship the fix")
	idxR2 := strings.Index(body, "All tests pass now.")
	if idxT1 < 0 || idxT2 < 0 || idxP1 < 0 || idxP2 < 0 || idxR2 < 0 {
		t.Fatalf("missing expected turn headers/prompts/responses in body:\n%s", body)
	}
	if !(idxT1 < idxP1 && idxP1 < idxT2 && idxT2 < idxP2 && idxP2 < idxR2) {
		t.Fatalf("expected strict chronological order (Turn 1 -> Prompt 1 -> Turn 2 -> Prompt 2 -> Response 2):\n%s", body)
	}
	if !strings.Contains(body, "8m ago") || !strings.Contains(body, "2m ago") {
		t.Fatalf("expected relative timestamps in turn separators:\n%s", body)
	}
	if !strings.Contains(body, "YOU") || !strings.Contains(body, "AGENT · claude") {
		t.Fatalf("expected distinct YOU and AGENT · claude labels:\n%s", body)
	}

	// Default hides thinking, tools, raw tool JSON, and artifacts!
	for _, hidden := range []string{"THINKING", "secret inner thoughts", "Extra stored reasoning blob", "TOOLS", "go test", "read_file", "touchedFiles", "ARTIFACTS", "Add Noise-Free Pane View"} {
		if strings.Contains(body, hidden) {
			t.Fatalf("default Noise-Free view must hide %q, but found it in:\n%s", hidden, body)
		}
	}

	// Distinct gutter styling (pal.Cyan for prompts vs pal.Emerald for responses) + ZERO pal.Focus/FocusBg leakage!
	pal := render.DefaultPalette()
	sawCyanPromptGutter := false
	sawEmeraldRespGutter := false
	for y := inner.Y; y < inner.Y+inner.H; y++ {
		for x := inner.X; x < inner.X+inner.W; x++ {
			cell := sc.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.FG == pal.FocusBg || cell.BG == pal.FocusBg {
				t.Fatalf("pal.Focus/FocusBg leaked into Noise-Free pane body at (%d,%d): %+v", x, y, cell)
			}
			if cell.Rune == '┃' && cell.FG == pal.Cyan {
				sawCyanPromptGutter = true
			}
			if cell.Rune == '│' && cell.FG == pal.Emerald {
				sawEmeraldRespGutter = true
			}
		}
	}
	if !sawCyanPromptGutter {
		t.Fatal("expected distinct pal.Cyan '┃' prompt gutter in Noise-Free view")
	}
	if !sawEmeraldRespGutter {
		t.Fatal("expected distinct pal.Emerald '│' agent response gutter in Noise-Free view")
	}
}

func TestNoiseFreeContentToggles(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 10, 0, 0, time.UTC)
	s := nfWorld{
		world: world{layout: "focus"},
		now:   now,
		panes: []page.Pane{
			{Record: domain.Record{Kind: "pane", ID: "p0", Props: map[string]any{"title": "Builder", "harness": "codex"}}, Task: "t1"},
		},
		turns: []domain.Record{
			{
				Kind: "turn", ID: "turn-1", CreatedAt: now.Add(-1 * time.Minute),
				Props: map[string]any{
					"paneId":   "p0",
					"harness":  "codex",
					"prompt":   "Refactor the parser",
					"response": "<thinking>Checking edge cases carefully</thinking>\nParser refactored cleanly.",
					"commandResults": []map[string]any{
						{"title": "Unit tests", "command": "go test ./internal/parser", "exitCode": 0, "output": "PASS"},
					},
					"touchedFiles": []string{"internal/parser/parse.go"},
				},
			},
		},
		artifacts: []domain.Record{
			{Kind: "document", ID: "doc-1", Props: map[string]any{"paneId": "p0", "turnId": "turn-1", "title": "Parser Design Doc"}},
		},
		flags: map[string]bool{
			settingNoiseFreeDefault: true,
		},
	}
	p := Spec().New()

	renderBody := func() string {
		sc, _ := draw(p, s, 120, 40)
		_, inner, _ := p.(*Page).paneInnerRect("p0", 120, 40, s)
		return rectText(sc, inner)
	}

	// Enable thinking -> shows THINKING block.
	s.flags[settingNoiseFreeThinking] = true
	if body := renderBody(); !strings.Contains(body, "THINKING") || !strings.Contains(body, "Checking edge cases carefully") {
		t.Fatalf("expected THINKING block when enabled:\n%s", body)
	}
	s.flags[settingNoiseFreeThinking] = false

	// Enable tools -> shows TOOLS block with command + touchedFiles.
	s.flags[settingNoiseFreeTools] = true
	if body := renderBody(); !strings.Contains(body, "TOOLS") || !strings.Contains(body, "go test ./internal/parser") || !strings.Contains(body, "internal/parser/parse.go") {
		t.Fatalf("expected TOOLS block when enabled:\n%s", body)
	}
	s.flags[settingNoiseFreeTools] = false

	// Enable artifacts -> shows ARTIFACTS block with readable title (no raw JSON).
	s.flags[settingNoiseFreeArtifacts] = true
	body := renderBody()
	if !strings.Contains(body, "ARTIFACTS (1)") || !strings.Contains(body, "[document] Parser Design Doc") {
		t.Fatalf("expected ARTIFACTS block when enabled:\n%s", body)
	}
	if strings.Contains(body, `"title"`) {
		t.Fatalf("artifacts block must not dump raw JSON:\n%s", body)
	}
	s.flags[settingNoiseFreeArtifacts] = false

	// Disable prompts -> hides YOU prompt while keeping AGENT response.
	s.flags[settingNoiseFreePrompts] = false
	body = renderBody()
	if strings.Contains(body, "Refactor the parser") || strings.Contains(body, "YOU") {
		t.Fatalf("disabling prompts must hide prompt block:\n%s", body)
	}
	if !strings.Contains(body, "Parser refactored cleanly.") {
		t.Fatalf("disabling prompts must keep agent response:\n%s", body)
	}

	// Disable responses too -> shows helpful hidden-blocks hint.
	s.flags[settingNoiseFreeResponses] = false
	body = renderBody()
	if !strings.Contains(body, "All Noise-Free content blocks are hidden") {
		t.Fatalf("hiding all blocks should show helpful message:\n%s", body)
	}
}

func TestNoiseFreeScrollUnpinsAndRepins(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 30, 0, 0, time.UTC)
	turns := make([]domain.Record, 0, 8)
	for i := 1; i <= 8; i++ {
		turns = append(turns, domain.Record{
			Kind: "turn", ID: fmt.Sprintf("turn-%02d", i), CreatedAt: now.Add(-time.Duration(10-i) * time.Minute),
			Props: map[string]any{
				"paneId":   "p0",
				"harness":  "claude",
				"prompt":   fmt.Sprintf("Prompt number %d for testing scroll", i),
				"response": fmt.Sprintf("Response number %d with detail line one\nResponse number %d line two", i, i),
			},
		})
	}
	s := nfWorld{
		world: world{layout: "focus"},
		now:   now,
		panes: []page.Pane{
			{Record: domain.Record{Kind: "pane", ID: "p0", Props: map[string]any{"title": "LongChat", "harness": "claude"}}, Task: "t1"},
		},
		turns: turns,
		flags: map[string]bool{
			settingNoiseFreeDefault: true,
		},
	}

	p := Spec().New()
	// Initial render is pinned to bottom (Turn 8 visible, Turn 1 scrolled off top, no "lines below" indicator).
	sc, _ := draw(p, s, 100, 22)
	_, inner, _ := p.(*Page).paneInnerRect("p0", 100, 22, s)
	body := rectText(sc, inner)
	if !strings.Contains(body, "Response number 8") {
		t.Fatalf("expected newest turn (Turn 8) pinned at bottom initially:\n%s", body)
	}
	if strings.Contains(body, "lines below") {
		t.Fatalf("expected no scroll-below badge while pinned at bottom:\n%s", body)
	}

	// Scroll up with K -> unpins and shows "↓ N lines below".
	p.Do(page.Command{Name: "noise_free_scroll_up", N: 6}, s)
	sc, _ = draw(p, s, 100, 22)
	body = rectText(sc, inner)
	if !strings.Contains(body, "↓ 6 lines below") {
		t.Fatalf("expected '↓ 6 lines below' badge after scrolling up 6 lines:\n%s", body)
	}

	// Scroll up further with mouse wheel (Delta < 0 scrolls up).
	p.Do(page.Wheel{Delta: -2, Kind: "noise_free", ID: "p0"}, s)
	sc, _ = draw(p, s, 100, 22)
	body = rectText(sc, inner)
	if !strings.Contains(body, "↓ 12 lines below") {
		t.Fatalf("expected '↓ 12 lines below' badge after wheel up:\n%s", body)
	}

	// Scroll down past bottom with J -> re-pins to bottom (offset 0, badge disappears, Turn 8 visible).
	p.Do(page.Command{Name: "noise_free_scroll_down", N: 20}, s)
	sc, _ = draw(p, s, 100, 22)
	body = rectText(sc, inner)
	if strings.Contains(body, "lines below") {
		t.Fatalf("expected scroll-below badge gone after re-pinning to bottom:\n%s", body)
	}
	if !strings.Contains(body, "Response number 8") {
		t.Fatalf("expected Turn 8 visible again after re-pinning:\n%s", body)
	}
}

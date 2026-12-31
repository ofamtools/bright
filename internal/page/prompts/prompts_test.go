package prompts

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type stubSnap struct {
	page.Snapshot
	prompts  []domain.Record
	projects []domain.Record
	schemas  []domain.NounSchema
	starred  map[string]bool
	flags    map[string]bool
}

func (stubSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (stubSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (s stubSnap) Latest(kind string, limit int) []domain.Record {
	var src []domain.Record
	switch kind {
	case "prompt":
		src = s.prompts
	case "project":
		src = s.projects
	}
	if limit > 0 && len(src) > limit {
		return src[:limit]
	}
	return src
}

func (s stubSnap) FilterMode(kind string) domain.FilterModeSpec {
	mode := domain.ResolveFilterMode(nil, "")
	if s.flags["search"] {
		return mode.KeepingRows()
	}
	return mode
}

func (s stubSnap) Schemas() []domain.NounSchema { return s.schemas }

func (s stubSnap) Starred(rec domain.Record) bool {
	if s.starred == nil {
		return rec.BoolProp("starred")
	}
	return s.starred[rec.ID] || rec.BoolProp("starred")
}

func (s stubSnap) Style(kind string) (string, string) {
	for _, sc := range s.schemas {
		if sc.Kind == kind {
			return sc.Icon, sc.Color
		}
	}
	return "◆", "cyan"
}

func (s stubSnap) ProjectMark(rec domain.Record) page.ProjectMark {
	pid := rec.StringProp("projectId")
	for _, pr := range s.projects {
		if pr.ID == pid {
			return page.ProjectMark{Title: pr.Title(), Assigned: true}
		}
	}
	return page.ProjectMark{Assigned: true}
}

func (s stubSnap) Flag(setting string, fallback bool) bool {
	if s.flags == nil {
		return fallback
	}
	if v, ok := s.flags[setting]; ok {
		return v
	}
	return fallback
}

func sampleSnap() stubSnap {
	return stubSnap{
		schemas: []domain.NounSchema{
			{Kind: "task", Plural: "Tasks", Icon: "☑", Color: "cyan"},
			{Kind: "pane", Plural: "Panes", Icon: "▣", Color: "emerald"},
			{Kind: "turn", Plural: "Turns", Icon: "▸", Color: "amber"},
			{Kind: "pr", Plural: "Pull Requests", Icon: "⎇", Color: "magenta"},
		},
		projects: []domain.Record{
			{Kind: "project", ID: "proj-bright", Props: map[string]any{"title": "Mabuchii"}},
			{Kind: "project", ID: "proj-core", Props: map[string]any{"title": "Core Engine"}},
		},
		prompts: []domain.Record{
			{
				Kind: "prompt", ID: "prompt-sum-task",
				Props: map[string]any{
					"title":      "Task Summary Template",
					"category":   "summarize",
					"scopeKind":  "kind",
					"targetKind": "task",
					"model":      "claude-sonnet-4",
					"body":       "Summarize task progress in 3 concise bullets.\nHighlight blockers and next step.",
					"tags":       []string{"daily", "summarize"},
				},
			},
			{
				Kind: "prompt", ID: "prompt-sum-pane",
				Props: map[string]any{
					"title":      "Pane Output Digest",
					"category":   "summarize",
					"scopeKind":  "kind",
					"targetKind": "pane",
					"group":      "digest",
					"body":       "Extract key file changes and test results from the pane transcript.",
					"tags":       []string{"digest"},
				},
			},
			{
				Kind: "prompt", ID: "prompt-sum-proj",
				Props: map[string]any{
					"title":     "Mabuchii Weekly Brief",
					"category":  "summarize",
					"scopeKind": "project",
					"projectId": "proj-bright",
					"group":     "weekly",
					"model":     "gemini-2.5-pro",
					"body":      "Produce an executive weekly brief for the Mabuchii workspace.",
					"tags":      []string{"weekly"},
				},
			},
			{
				Kind: "prompt", ID: "prompt-gen-review",
				Props: map[string]any{
					"title":     "Adversarial Diff Review",
					"category":  "review",
					"scopeKind": "general",
					"model":     "o3",
					"body":      "Audit the git diff for race conditions, nil dereferences, and encapsulation leaks.",
					"tags":      []string{"security", "review"},
				},
			},
			{
				Kind: "prompt", ID: "prompt-gen-plan",
				Props: map[string]any{
					"title":     "Vertical Slice Planner",
					"category":  "general",
					"scopeKind": "general",
					"body":      "Break the specification into independent vertical slices with clear ownership.",
				},
			},
		},
		starred: map[string]bool{
			"prompt-sum-task": true,
		},
	}
}

func renderText(sc *render.Screen) string {
	w, h := sc.Size()
	var sb strings.Builder
	for y := range h {
		for x := range w {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestNestedDrillDownAndClimbUp(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Root has 3 folders: Summarize, General Prompts, All Prompts.
	f := p.Facts(s)
	if f.Cursor.Size != 3 || f.Extra["depth"] != "0" || f.Extra["rowKind"] != "folder" {
		t.Fatalf("unexpected root facts: size=%d extra=%+v", f.Cursor.Size, f.Extra)
	}
	if f.HasFocused {
		t.Fatalf("folder row must not set HasFocused")
	}

	// Drill into Summarize via `l` (Column{+1}).
	p.Do(page.Column{Step: 1}, s)
	f = p.Facts(s)
	if f.Extra["depth"] != "1" || f.Extra["path"] != "summarize" {
		t.Fatalf("after l on Summarize: extra=%+v", f.Extra)
	}
	// Summarize level: row 0 = ← Back, rows 1..3 = By Kind/By Project/By Category, rows 4..6 = 3 summarize prompts.
	if f.Cursor.Size != 7 {
		t.Fatalf("Summarize size = %d, want 7 (Back + 3 groups + 3 prompts)", f.Cursor.Size)
	}
	if f.Extra["rowKind"] != "back" {
		t.Fatalf("row 0 inside nested level must be back, got %q", f.Extra["rowKind"])
	}

	// Move to By Kind (row 1) and drill in via `space` ("drill").
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Command{Name: "drill"}, s)
	f = p.Facts(s)
	if f.Extra["depth"] != "2" || f.Extra["path"] != "summarize/kind" {
		t.Fatalf("after space on By Kind: extra=%+v", f.Extra)
	}
	// By Kind: ← Back + 4 noun schemas (task, pane, turn, pr).
	if f.Cursor.Size != 5 {
		t.Fatalf("By Kind size = %d, want 5", f.Cursor.Size)
	}

	// Select first kind with prompts (sorted populated first: pane or task — find task).
	taskRow := -1
	for i := 1; i < f.Cursor.Size; i++ {
		p.Do(page.Select{Index: i}, s)
		effs := p.Do(page.Command{Name: "create"}, s)
		props := effs[0].(page.Ask).Args["props"].(map[string]any)
		if props["targetKind"] == "task" {
			taskRow = i
			break
		}
	}
	if taskRow < 0 {
		t.Fatalf("could not find task kind folder in By Kind")
	}

	// Drill into `task` via `enter` ("activate").
	p.Do(page.Select{Index: taskRow}, s)
	p.Do(page.Command{Name: "activate"}, s)
	f = p.Facts(s)
	if f.Extra["depth"] != "3" || f.Extra["path"] != "summarize/kind/task" {
		t.Fatalf("after enter on task kind: extra=%+v", f.Extra)
	}
	if f.Cursor.Size != 2 {
		t.Fatalf("task prompts size = %d, want 2 (Back + Task Summary Template)", f.Cursor.Size)
	}

	// Select prompt row 1 and press enter -> page.Open{Ref: prompt:prompt-sum-task}.
	p.Do(page.Select{Index: 1}, s)
	f = p.Facts(s)
	if !f.HasFocused || f.Focused.ID != "prompt-sum-task" {
		t.Fatalf("expected focused prompt-sum-task, got has=%v id=%q", f.HasFocused, f.Focused.ID)
	}
	openEff := p.Do(page.Command{Name: "activate"}, s)
	if len(openEff) != 1 {
		t.Fatalf("expected 1 effect on prompt enter, got %v", openEff)
	}
	if got := openEff[0].(page.Open).Ref; got != (domain.Ref{Kind: "prompt", ID: "prompt-sum-task"}) {
		t.Fatalf("Open ref = %v, want prompt:prompt-sum-task", got)
	}

	// Climb up via `enter` on row 0 (← Back) -> back to By Kind with cursor restored on taskRow.
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Command{Name: "activate"}, s)
	f = p.Facts(s)
	if f.Extra["depth"] != "2" || f.Cursor.At != taskRow {
		t.Fatalf("← Back enter expected depth=2 cursor=%d, got depth=%s cursor=%d", taskRow, f.Extra["depth"], f.Cursor.At)
	}

	// Climb up via `h` (Column{-1}) -> back to Summarize with cursor restored on By Kind (1).
	p.Do(page.Column{Step: -1}, s)
	f = p.Facts(s)
	if f.Extra["depth"] != "1" || f.Cursor.At != 1 {
		t.Fatalf("h climb expected depth=1 cursor=1, got depth=%s cursor=%d", f.Extra["depth"], f.Cursor.At)
	}

	// Drill into By Project (row 2), then Mabuchii project.
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.Command{Name: "activate"}, s)
	if got := p.Facts(s).Extra["path"]; got != "summarize/project" {
		t.Fatalf("expected summarize/project, got %q", got)
	}
	// Row 1 is Mabuchii (1 prompt, sorted before Core Engine with 0).
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Command{Name: "activate"}, s)
	if got := p.Facts(s).Extra["path"]; got != "summarize/project/proj-bright" {
		t.Fatalf("expected summarize/project/proj-bright, got %q", got)
	}
	p.Do(page.Select{Index: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "prompt-sum-proj" {
		t.Fatalf("expected prompt-sum-proj under Mabuchii, got %q", got)
	}

	// Climb up twice via backspace ("back") -> Summarize -> Root.
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Command{Name: "back"}, s)
	if got := p.Facts(s).Extra["depth"]; got != "0" {
		t.Fatalf("expected depth=0 after climbing all the way up, got %q", got)
	}
}

func TestSummarizeByCategoryAndGeneralAndAll(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Summarize -> By Category (row 3)
	p.Do(page.Command{Name: "activate"}, s)
	p.Do(page.Select{Index: 3}, s)
	p.Do(page.Command{Name: "activate"}, s)
	f := p.Facts(s)
	if f.Extra["path"] != "summarize/category" {
		t.Fatalf("expected summarize/category, got %q", f.Extra["path"])
	}
	// Back + 3 categories (daily, digest, weekly).
	if f.Cursor.Size != 4 {
		t.Fatalf("By Category size = %d, want 4", f.Cursor.Size)
	}

	// Back to root, open General Prompts (row 1).
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Command{Name: "activate"}, s)
	f = p.Facts(s)
	if f.Extra["path"] != "general" || f.Cursor.Size != 3 {
		t.Fatalf("General Prompts: path=%q size=%d, want general & 3 (Back + 2 general prompts)", f.Extra["path"], f.Cursor.Size)
	}

	// Back to root, open All Prompts (row 2).
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.Command{Name: "activate"}, s)
	f = p.Facts(s)
	if f.Extra["path"] != "all" || f.Cursor.Size != 6 {
		t.Fatalf("All Prompts: path=%q size=%d, want all & 6 (Back + 5 prompts)", f.Extra["path"], f.Cursor.Size)
	}
}

func TestCreateEditAndRunEffects(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)

	// On folder row: edit & run return helpful status instead of crashing.
	if effs := p.Do(page.Command{Name: "edit"}, s); len(effs) != 1 {
		t.Fatalf("expected status on folder edit, got %v", effs)
	} else if _, ok := effs[0].(page.Status); !ok {
		t.Fatalf("expected page.Status on folder edit, got %T", effs[0])
	}
	if effs := p.Do(page.Command{Name: "run"}, s); len(effs) != 1 {
		t.Fatalf("expected status on folder run, got %v", effs)
	} else if _, ok := effs[0].(page.Status); !ok {
		t.Fatalf("expected page.Status on folder run, got %T", effs[0])
	}

	// Drill into Summarize -> By Project -> Mabuchii and press `n` ("create").
	p.Do(page.Command{Name: "activate"}, s)
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.Command{Name: "activate"}, s)
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Command{Name: "activate"}, s)

	createEff := p.Do(page.Command{Name: "create"}, s)
	ask, ok := createEff[0].(page.Ask)
	if !ok || ask.Action != "record.create" {
		t.Fatalf("create effect = %#v, want Ask{record.create}", createEff)
	}
	if ask.Args["kind"] != "prompt" {
		t.Fatalf("create kind = %v, want prompt", ask.Args["kind"])
	}
	props := ask.Args["props"].(map[string]any)
	if props["category"] != "summarize" || props["scopeKind"] != "project" || props["projectId"] != "proj-bright" {
		t.Fatalf("unexpected prefilled props in project folder: %+v", props)
	}

	// Select Mabuchii Weekly Brief (row 1): `e` opens Form, `r` runs with model & projectId.
	p.Do(page.Select{Index: 1}, s)
	editEff := p.Do(page.Command{Name: "edit"}, s)
	formEff, ok := editEff[0].(page.Form)
	if !ok || formEff.Record.ID != "prompt-sum-proj" {
		t.Fatalf("edit effect = %#v, want Form{prompt-sum-proj}", editEff)
	}

	runEff := p.Do(page.Command{Name: "run"}, s)
	runAsk, ok := runEff[0].(page.Ask)
	if !ok || runAsk.Action != "pane.spawn" {
		t.Fatalf("run effect = %#v, want Ask{pane.spawn}", runEff)
	}
	if runAsk.Args["model"] != "gemini-2.5-pro" || runAsk.Args["projectId"] != "proj-bright" {
		t.Fatalf("run args missing model/projectId: %+v", runAsk.Args)
	}
	if !strings.Contains(fmt.Sprint(runAsk.Args["prompt"]), "executive weekly brief") {
		t.Fatalf("run prompt arg missing body: %+v", runAsk.Args)
	}
}

func TestSearchFilteringAtRootAndNested(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Type "adversarial" at root -> surfaces Adversarial Diff Review directly.
	for _, r := range "adversarial" {
		p.Do(page.Search{Rune: r}, s)
	}
	f := p.Facts(s)
	if f.Search == nil || f.Search.Text != "adversarial" {
		t.Fatalf("search facts = %+v", f.Search)
	}
	if f.Cursor.Size != 1 || !f.HasFocused || f.Focused.ID != "prompt-gen-review" {
		t.Fatalf("expected single matching prompt at root, got size=%d has=%v id=%q", f.Cursor.Size, f.HasFocused, f.Focused.ID)
	}

	// Clear search -> back to 3 root folders.
	p.Do(page.Search{Op: "clear"}, s)
	if got := p.Facts(s).Cursor.Size; got != 3 {
		t.Fatalf("after search clear, root size = %d, want 3", got)
	}

	// Drill into Summarize and search by model override ("gemini-2.5-pro").
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Command{Name: "activate"}, s)
	for _, r := range "gemini-2.5-pro" {
		p.Do(page.Search{Rune: r}, s)
	}
	f = p.Facts(s)
	// Row 0 = ← Back, Row 1 = Mabuchii Weekly Brief.
	if f.Cursor.Size != 2 {
		t.Fatalf("nested Summarize search size = %d, want 2 (Back + matching prompt)", f.Cursor.Size)
	}
	p.Do(page.Select{Index: 1}, s)
	if got := p.Facts(s).Focused.ID; got != "prompt-sum-proj" {
		t.Fatalf("nested Summarize search focused = %q, want prompt-sum-proj", got)
	}
}

func TestPreviewRenderingStarGutterAndFocusExclusivity(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	w, h := 120, 28
	p.Do(page.Settle{W: w, H: h}, s)

	// Drill into All Prompts (row 2) and focus first prompt (starred Task Summary Template).
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.Command{Name: "activate"}, s)
	p.Do(page.Select{Index: 1}, s)

	sc := render.NewScreen(w, h)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{
		Screen:  sc,
		Area:    render.Rect{X: 0, Y: 0, W: w, H: h},
		Palette: pal,
		Live:    true,
	}, s)

	out := renderText(sc)
	for _, want := range []string{
		"Saved Prompts",
		"Prompts › All Prompts",
		"← Back",
		"Task Summary Template",
		"PROMPT TEMPLATE",
		"Summarize task progress in 3 concise bullets.",
		"claude-sonnet-4",
		"kind:task",
		"#daily",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("wide draw output missing %q:\n%s", want, out)
		}
	}

	// Verify star gutter alignment: starred row has '★' at x=3, unstarred row has ' ' at x=3,
	// and both rows' icons start at x=5 (padX=3 + StarGutterWidth=2).
	starredRowY, unstarredRowY := -1, -1
	for y := range h {
		line := ""
		for x := range 45 {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			line += string(r)
		}
		if strings.Contains(line, "Task Summary Template") {
			starredRowY = y
		}
		if strings.Contains(line, "Pane Output Digest") {
			unstarredRowY = y
		}
	}
	if starredRowY < 0 || unstarredRowY < 0 {
		t.Fatalf("could not locate starred (%d) and unstarred (%d) rows", starredRowY, unstarredRowY)
	}
	if got := sc.CellAt(3, starredRowY).Rune; got != '★' {
		t.Fatalf("starred row gutter cell(3,%d) = %q, want '★'", starredRowY, got)
	}
	if got := sc.CellAt(3, unstarredRowY).Rune; got != ' ' {
		t.Fatalf("unstarred row gutter cell(3,%d) = %q, want ' '", unstarredRowY, got)
	}
	// Exclusive pal.Focus check: only the selected row (starredRowY) may contain pal.Focus or pal.FocusBg.
	for y := range h {
		for x := range w {
			cell := sc.CellAt(x, y)
			if y != starredRowY && (cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg) {
				t.Fatalf("pal.Focus leaked onto non-selected cell (%d,%d) rune=%q", x, y, cell.Rune)
			}
		}
	}

	// Preview scroll commands J/K work without panicking.
	p.Do(page.Command{Name: "preview_down", N: 1}, s)
	p.Do(page.Command{Name: "preview_up", N: 1}, s)

	// Narrow terminal (no preview pane) still renders cleanly.
	narrow := render.NewScreen(60, 20)
	narrow.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: 60, H: 20}, s)
	p.Draw(page.Canvas{
		Screen:  narrow,
		Area:    render.Rect{X: 0, Y: 0, W: 60, H: 20},
		Palette: pal,
		Live:    true,
	}, s)
	if strings.Contains(renderText(narrow), "PROMPT TEMPLATE") {
		t.Fatalf("narrow layout (w=60) must omit right-hand preview pane")
	}
}

func TestResumeKeepsTheScrollOfThePreview(t *testing.T) {
	s, p := sampleSnap(), Spec().New()
	p.Do(page.Settle{W: 120, H: 28}, s)
	p.Do(page.Show{Record: s.prompts[0]}, s)
	p.Do(page.Command{Name: "preview_down", N: 1}, s)
	raw, err := json.Marshal(p.(page.Keeper).Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	next := newPage()
	next.Resume(raw, s)
	next.Do(page.Settle{W: 120, H: 28}, s)
	if f := next.Facts(s); next.previewScroll != 1 || f.Focused.ID != s.prompts[0].ID {
		t.Fatalf("came back to %q with the preview at %d, want %q at 1", f.Focused.ID, next.previewScroll, s.prompts[0].ID)
	}
}

func TestOptOutFlagFlatModeAndScrolling(t *testing.T) {
	// Populate 20 prompts to verify scrolling viewport and flat mode flag.
	var recs []domain.Record
	for i := range 20 {
		recs = append(recs, domain.Record{
			Kind: "prompt",
			ID:   fmt.Sprintf("p-%02d", i),
			Props: map[string]any{
				"title":    fmt.Sprintf("Prompt %02d", i),
				"category": "general",
				"body":     "Body line",
			},
		})
	}
	s := stubSnap{
		prompts: recs,
		flags:   map[string]bool{"ui.prompts_page": false},
	}
	p := Spec().New()
	p.Do(page.Settle{W: 100, H: 14}, s)

	f := p.Facts(s)
	if f.Extra["layout"] != "flat" || f.Cursor.Size != 20 {
		t.Fatalf("flat mode facts: layout=%q size=%d", f.Extra["layout"], f.Cursor.Size)
	}
	if !f.Cursor.HasViewport || f.Cursor.ViewTop != 0 || f.Cursor.ViewBottom >= 19 {
		t.Fatalf("initial scrolled viewport = [%d,%d] has=%v", f.Cursor.ViewTop, f.Cursor.ViewBottom, f.Cursor.HasViewport)
	}

	// Scroll to last row and confirm ViewTop advances and ViewBottom reaches 19.
	p.Do(page.Select{Index: 19}, s)
	f = p.Facts(s)
	if f.Cursor.ViewTop == 0 || f.Cursor.ViewBottom != 19 {
		t.Fatalf("scrolled viewport = [%d,%d], want top>0 bottom=19", f.Cursor.ViewTop, f.Cursor.ViewBottom)
	}
}

func TestShowDeepLinksAndJumpRoot(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Show deep-links straight to a prompt record from root.
	p.Do(page.Show{Record: s.prompts[3]}, s)
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.ID != "prompt-gen-review" {
		t.Fatalf("Show failed to focus prompt-gen-review: has=%v id=%q", f.HasFocused, f.Focused.ID)
	}

	// Navigate to Summarize and test JumpRoot across sections (Back -> SUMMARIZE GROUPS -> SUMMARIZE PROMPTS).
	p.Do(page.Command{Name: "back"}, s)
	p.Do(page.Select{Index: 0}, s)
	p.Do(page.Command{Name: "activate"}, s)
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Cursor.At; got != 1 {
		t.Fatalf("JumpRoot(+1) from Back = %d, want 1", got)
	}
	p.Do(page.JumpRoot{Delta: 1}, s)
	if got := p.Facts(s).Cursor.At; got != 4 {
		t.Fatalf("JumpRoot(+1) from groups to prompts = %d, want 4", got)
	}
	p.Do(page.JumpRoot{Delta: -1}, s)
	if got := p.Facts(s).Cursor.At; got != 1 {
		t.Fatalf("JumpRoot(-1) back to groups = %d, want 1", got)
	}
}

func TestClickRowsAndBreadcrumbs(t *testing.T) {
	s := sampleSnap()
	p := Spec().New()
	pal := render.DefaultPalette()
	p.Do(page.Settle{W: 120, H: 26}, s)

	// Drill into Summarize so breadcrumbs have ["Prompts", "Summarize"].
	p.Do(page.Command{Name: "activate"}, s)
	sc := render.NewScreen(120, 26)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 120, H: 26}, Palette: pal, Live: true}, s)

	var rowHit, rootCrumb render.HitZone
	for y := range 26 {
		for x := range 120 {
			hz, ok := sc.HitAt(x, y)
			if !ok {
				continue
			}
			if hz.Kind == "row" && hz.Index == 2 && rowHit.Kind == "" {
				rowHit = hz
			}
			if hz.Kind == "crumb" && hz.Index == 0 && rootCrumb.Kind == "" {
				rootCrumb = hz
			}
		}
	}
	if rowHit.Kind != "row" || rootCrumb.Kind != "crumb" {
		t.Fatalf("missing hits: row=%+v crumb=%+v", rowHit, rootCrumb)
	}
	p.Do(page.Click{Kind: rowHit.Kind, ID: rowHit.ID, Index: rowHit.Index}, s)
	if got := p.Facts(s).Cursor.At; got != 2 {
		t.Fatalf("after clicking row 2: at=%d, want 2", got)
	}
	// Clicking root crumb pops back to depth 0.
	p.Do(page.Click{Kind: rootCrumb.Kind, ID: rootCrumb.ID, Index: rootCrumb.Index}, s)
	if got := p.Facts(s).Extra["depth"]; got != "0" {
		t.Fatalf("after clicking root crumb: depth=%q, want 0", got)
	}
}

// As a search the rows stay, and those that match are the ones the filter would leave.
func TestFoundAreTheRowsOfTheFilter(t *testing.T) {
	for _, tc := range []struct {
		folder int // the root folder to open, or -1
		text   string
	}{{-1, "general"}, {-1, "adversarial"}, {0, "project"}, {0, "gemini-2.5-pro"}, {2, "slice"}} {
		type rowID struct {
			target navTarget
			ref    domain.Ref
		}
		rows := func(search bool) (all, found map[rowID]bool, size int) {
			s := sampleSnap()
			s.flags = map[string]bool{"search": search, "ui.prompts_page": true}
			p := Spec().New().(*Page)
			p.Do(page.Settle{W: 120, H: 30}, s)
			if tc.folder >= 0 {
				p.Do(page.Select{Index: tc.folder}, s)
				p.Do(page.Command{Name: "activate"}, s)
			}
			for _, r := range tc.text {
				p.Do(page.Search{Rune: r}, s)
			}
			all, found = map[rowID]bool{}, map[rowID]bool{}
			shown := p.rows(s)
			for _, r := range shown {
				if r.kind != rowBack {
					all[rowID{r.target, r.rec.Ref()}] = true
				}
			}
			at, _ := p.Found(s, domain.CompileFilterMode(s.FilterMode("prompt").Narrowing(), tc.text))
			for _, i := range at {
				found[rowID{shown[i].target, shown[i].rec.Ref()}] = true
			}
			return all, found, len(shown)
		}
		left, _, few := rows(false)
		_, found, many := rows(true)
		if len(left) == 0 || many <= few || !maps.Equal(left, found) {
			t.Errorf("%q in folder %d: the filter leaves %v of %d rows, the search finds %v", tc.text, tc.folder, left, many, found)
		}
	}
}

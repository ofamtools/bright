package feed

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func sideFocusFixture(flags map[string]bool) (fakeSnap, domain.Record, domain.Record, []domain.Record) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	trA1 := domain.Record{
		ID:        "tr-a1",
		Kind:      "turn",
		CreatedAt: t0,
		Props:     map[string]any{"prompt": "Older turn A1", "paneId": "p-a", "taskId": "t-1", "status": "done"},
	}
	trA2 := domain.Record{
		ID:        "tr-a2",
		Kind:      "turn",
		CreatedAt: t0.Add(time.Minute),
		Props:     map[string]any{"prompt": "Newest turn A2", "paneId": "p-a", "taskId": "t-1", "status": "working"},
	}
	trB1 := domain.Record{
		ID:        "tr-b1",
		Kind:      "turn",
		CreatedAt: t0.Add(30 * time.Second),
		Props:     map[string]any{"prompt": "Row B no children", "paneId": "p-b", "taskId": "t-2", "status": "done"},
	}
	parentPane := domain.Record{
		ID:    "p-a",
		Kind:  "pane",
		Props: map[string]any{"title": "Claude Worker", "harness": "claude", "runStatus": "running", "taskId": "t-1", "cwd": "/repo/app"},
	}
	sh1 := domain.Record{
		ID:    "p-sh1",
		Kind:  "pane",
		Props: map[string]any{"title": "Test Shell", "harness": "shell", "runStatus": "idle", "parentId": "p-a", "command": "zsh"},
	}
	sh2 := domain.Record{
		ID:    "p-sh2",
		Kind:  "pane",
		Props: map[string]any{"title": "Build Watcher", "harness": "shell", "runStatus": "running", "parentId": "p-a", "command": "go test"},
	}
	sh3 := domain.Record{
		ID:    "p-sh3",
		Kind:  "pane",
		Props: map[string]any{"title": "Logs Tail", "harness": "shell", "runStatus": "idle", "parentId": "p-a", "command": "tail -f"},
	}

	s := fakeSnap{
		records: map[string][]domain.Record{
			"turn": {trA1, trA2, trB1},
			"pane": {parentPane, sh1, sh2, sh3},
		},
		children: map[string][]domain.Record{"p-a": {sh1, sh2, sh3}},
		alive:    map[string]bool{"p-a": true, "p-b": true, "p-sh1": true, "p-sh2": true, "p-sh3": true},
		latest:   map[string]time.Time{"p-a": trA2.CreatedAt, "p-b": trB1.CreatedAt},
		dotFocus: -1,
		flags:    flags,
	}
	return s, trA2, trA1, []domain.Record{sh1, sh2, sh3}
}

func rectHasFocusColor(scr *render.Screen, r render.Rect, focus vt.Color) bool {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			cell := scr.CellAt(x, y)
			if cell.FG == focus || cell.BG == focus {
				return true
			}
		}
	}
	return false
}

func TestFeedSideFocusDirectionalCyclingAndTurnPagingPreserved(t *testing.T) {
	s, trA2, trA1, kids := sideFocusFixture(nil)
	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New()

	// Starts on Primary Card; h/l still pages primary turns untouched!
	f := p.Facts(s)
	if f.Focused.ID != trA2.ID || f.Extra["sideFocus"] != "primary" || f.Extra["sideFocused"] != "" || f.Extra["sideFocusEnabled"] != "true" {
		t.Fatalf("initial facts unexpected: focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Focused.ID; got != trA1.ID {
		t.Fatalf("h on primary card must page turn: got %q, want %q", got, trA1.ID)
	}
	p.Do(page.Column{Step: 1}, s)
	if got := p.Facts(s).Focused.ID; got != trA2.ID {
		t.Fatalf("l on primary card must page turn back: got %q, want %q", got, trA2.ID)
	}

	// Move right into Side Shell (Col 3) via Window (ctrl+w l) -> focuses kids[0] (p-sh1).
	p.Do(page.Window{Step: 1}, s)
	f = p.Facts(s)
	if f.Focused.ID != kids[0].ID || f.Focused.Kind != "pane" || f.Extra["sideFocus"] != "shell" || f.Extra["sideFocused"] != "true" {
		t.Fatalf("expected Col 3 side shell focus on %s, got focused=%+v extra=%+v", kids[0].ID, f.Focused.Ref(), f.Extra)
	}

	// Move right into Extra Side Panes (Col 4, idx 0 -> p-sh2) via Column (l while in side focus).
	p.Do(page.Column{Step: 1}, s)
	f = p.Facts(s)
	if f.Focused.ID != kids[1].ID || f.Extra["sideFocus"] != "extra" || f.Extra["sideExtraIdx"] != "0" {
		t.Fatalf("expected Col 4 extra[0]=%s, got focused=%s extra=%+v", kids[1].ID, f.Focused.ID, f.Extra)
	}

	// Move right again -> Extra Side Pane idx 1 (p-sh3).
	p.Do(SideFocus(1), s)
	f = p.Facts(s)
	if f.Focused.ID != kids[2].ID || f.Extra["sideFocus"] != "extra" || f.Extra["sideExtraIdx"] != "1" {
		t.Fatalf("expected Col 4 extra[1]=%s, got focused=%s extra=%+v", kids[2].ID, f.Focused.ID, f.Extra)
	}

	// Clamps at last extra pane.
	p.Do(SideFocus(1), s)
	if got := p.Facts(s).Focused.ID; got != kids[2].ID {
		t.Fatalf("clamped extra focus = %q, want %q", got, kids[2].ID)
	}

	// Step left back through extra[0] -> Col 3 -> Primary Card.
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Focused.ID; got != kids[1].ID {
		t.Fatalf("left from extra[1] = %q, want %q", got, kids[1].ID)
	}
	p.Do(page.Window{Step: -1}, s)
	if got := p.Facts(s).Focused.ID; got != kids[0].ID {
		t.Fatalf("left from extra[0] = %q, want %q", got, kids[0].ID)
	}
	p.Do(page.Column{Step: -1}, s)
	f = p.Facts(s)
	if f.Focused.ID != trA2.ID || f.Extra["sideFocus"] != "primary" || f.Extra["sideFocused"] != "" {
		t.Fatalf("left from Col 3 must return to primary card: focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}

	// Cycle (backtab): primary -> sh1 -> sh2 -> sh3 -> primary.
	wantCycle := []string{kids[0].ID, kids[1].ID, kids[2].ID, trA2.ID}
	for i, want := range wantCycle {
		p.Do(SideFocusCycle(), s)
		if got := p.Facts(s).Focused.ID; got != want {
			t.Fatalf("cycle step %d: focused=%q, want %q", i, got, want)
		}
	}

	// Switching to another Feed row resets column focus back to Primary Card.
	p.Do(SideFocus(1), s)
	if p.Facts(s).Extra["sideFocused"] != "true" {
		t.Fatalf("expected sideFocused before row change")
	}
	p.Do(page.Select{Index: 1}, s)
	f = p.Facts(s)
	if f.Focused.ID != "tr-b1" || f.Extra["sideFocus"] != "primary" {
		t.Fatalf("row switch must reset to primary card, got focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}
	// Row without child panes stays on primary card and reports status.
	effs := p.Do(SideFocus(1), s)
	if p.Facts(s).Focused.ID != "tr-b1" || len(effs) != 1 {
		t.Fatalf("row with no side panes must stay on primary with status, got focused=%s effs=%+v", p.Facts(s).Focused.ID, effs)
	}
}

func TestFeedSideFocusAttachVsPrimaryExpandAndDrawFocusChrome(t *testing.T) {
	s, trA2, _, kids := sideFocusFixture(nil)
	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New()

	// Primary Card: enter opens expanded Card modal, NOT Attach.
	effs := p.Do(page.Command{Name: "expand"}, s)
	if len(effs) != 1 || !reflect.DeepEqual(effs[0], page.OpenModal{Kind: "card", Record: trA2}) {
		t.Fatalf("primary enter effects = %+v, want OpenModal card", effs)
	}

	// Verify key table routes i/a to side_attach when sideFocused, and preserves vim when !sideFocused
	// (enter routes via minor.page.feed bindings in bindings.json using Facts.Guards["sideFocused"]).
	for _, name := range []string{"i", "a"} {
		hasSide, hasPrimary := false, false
		for _, k := range fullSpec.Keys {
			if k.Mode != "normal" || k.Name != name {
				continue
			}
			if k.When == "sideFocused" && k.Intent == SideAttach() {
				hasSide = true
			}
			if k.When == "!sideFocused" && k.Intent != SideAttach() {
				hasPrimary = true
			}
		}
		if !hasSide || !hasPrimary {
			t.Fatalf("key %q missing sideFocused (%v) or !sideFocused (%v) binding", name, hasSide, hasPrimary)
		}
	}

	// Focus Side Shell (Col 3) -> SideAttach emits page.Attach{Pane: "p-sh1"}.
	p.Do(SideFocus(1), s)
	effs = p.Do(SideAttach(), s)
	if len(effs) != 1 || effs[0] != (page.Attach{Pane: kids[0].ID}) {
		t.Fatalf("Col 3 attach = %+v, want Attach{%s}", effs, kids[0].ID)
	}

	// Focus Extra Side Pane 1 (Col 4) -> SideAttach emits page.Attach{Pane: "p-sh3"}.
	p.Do(SideFocus(1), s)
	p.Do(SideFocus(1), s)
	effs = p.Do(SideAttach(), s)
	if len(effs) != 1 || effs[0] != (page.Attach{Pane: kids[2].ID}) {
		t.Fatalf("Col 4 extra[1] attach = %+v, want Attach{%s}", effs, kids[2].ID)
	}

	// Visual focus chrome check: pal.Focus must appear ONLY on the focused column!
	pal := render.DefaultPalette()
	area := render.Rect{X: 0, Y: 0, W: 160, H: 40}
	p.Do(page.Settle{W: area.W, H: area.H}, s)
	padX := area.X + 3
	contentW := area.W - 6
	// Row starts below filter strip (2) + composer (height) + 1; compute exact card Y by scanning for row cols.
	// Draw three states and inspect the 3 horizontal zones at row Y.
	drawAndCheck := func(label string, wantCard, wantShell, wantExtra bool) {
		scr := render.NewScreen(area.W, area.H)
		p.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)
		// Find the top border of the first row box (at cardX, or cardX+peekEdgeReserve when peeking left).
		cardX := ComputeRowCols(padX, 0, contentW, 6).Card.X
		rowY := -1
		for y := 3; y < area.H; y++ {
			if scr.CellAt(cardX, y).Rune == '╭' || scr.CellAt(cardX+peekEdgeReserve, y).Rune == '╭' {
				rowY = y
				break
			}
		}
		if rowY < 0 {
			t.Fatalf("%s: could not locate primary card box", label)
		}
		cols := ComputeRowCols(padX, rowY, contentW, 6)
		slots := scr.RecordSlots()
		if len(slots) < 2 {
			t.Fatalf("%s: %d records are marked, want the card and its shell", label, len(slots))
		}
		for _, sl := range slots { // what is painted at its right edge leaves the frame whole
			if r := scr.CellAt(sl.Rect.X+sl.Rect.W-1, sl.Rect.Y).Rune; strings.ContainsRune("╮│╯─", r) {
				t.Errorf("%s: the mark of %s ends on the frame %q", label, sl.Record.ID, r)
			}
		}
		gotCard := rectHasFocusColor(scr, cols.Card, pal.Focus)
		gotShell := rectHasFocusColor(scr, cols.Shell, pal.Focus)
		gotExtra := rectHasFocusColor(scr, cols.Extra, pal.Focus)
		if gotCard != wantCard || gotShell != wantShell || gotExtra != wantExtra {
			t.Fatalf("%s: pal.Focus presence (card,shell,extra)=(%v,%v,%v), want (%v,%v,%v)",
				label, gotCard, gotShell, gotExtra, wantCard, wantShell, wantExtra)
		}
	}

	// Currently on Col 4 Extra[1]
	drawAndCheck("Col 4 Extra focused", false, false, true)
	// Move left to Col 3 Shell
	p.Do(SideFocus(-1), s)
	p.Do(SideFocus(-1), s)
	drawAndCheck("Col 3 Side Shell focused", false, true, false)
	// Move left to Col 2 Primary Card
	p.Do(SideFocus(-1), s)
	drawAndCheck("Col 2 Primary Card focused", true, false, false)
}

func TestFeedPromoteAndCycleChildPanesAcrossFeedAndModal(t *testing.T) {
	s, trA2, _, kids := sideFocusFixture(nil)
	fullSpec, modalSpec := Specs(composer.New())
	p, m := fullSpec.New(), modalSpec.New()

	// Move to Col 4 extra[1] (p-sh3) and promote it to primary Side Shell slot.
	p.Do(SideFocus(1), s)
	p.Do(SideFocus(1), s)
	p.Do(SideFocus(1), s)
	if got := p.Facts(s).Focused.ID; got != kids[2].ID {
		t.Fatalf("before promote: focused=%q, want %q", got, kids[2].ID)
	}
	p.Do(SidePromote(), s)
	f := p.Facts(s)
	if f.Focused.ID != kids[2].ID || f.Extra["sideFocus"] != "shell" {
		t.Fatalf("after promote: expected %s focused in Col 3 shell, got focused=%s extra=%+v", kids[2].ID, f.Focused.ID, f.Extra)
	}

	// Expanded Card modal PTY split uses the promoted side shell (p-sh3) too!
	m.Do(page.Show{Record: trA2}, s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	m.Do(page.Command{Name: "cycle_view_status"}, s)
	var terms []page.Terminal
	m.Draw(page.Canvas{
		Screen:   render.NewScreen(120, 36),
		Area:     render.Rect{X: 10, Y: 4, W: 100, H: 28},
		Palette:  render.DefaultPalette(),
		Live:     true,
		Terminal: func(tm page.Terminal) { terms = append(terms, tm) },
	}, s)
	if len(terms) != 2 || terms[1].Pane != kids[2].ID {
		t.Fatalf("modal PTY side shell after promote = %+v, want %s", terms, kids[2].ID)
	}

	// Cycle child panes forward (`>`) visits all 3 children without oscillating, then backward (`<`).
	// Currently promoted is kids[2] (idx 2): +1 -> kids[0], +1 -> kids[1], +1 -> kids[2], -1 -> kids[1].
	wantSteps := []struct {
		delta int
		id    string
	}{
		{1, kids[0].ID},
		{1, kids[1].ID},
		{1, kids[2].ID},
		{-1, kids[1].ID},
	}
	for i, step := range wantSteps {
		p.Do(SideCycleChild(step.delta), s)
		if got := p.Facts(s).Focused.ID; got != step.id {
			t.Fatalf("cycle child step %d (delta=%d): Col 3 shell = %q, want %q", i, step.delta, got, step.id)
		}
	}
}

func TestFeedSpawnSideTerminalWithParentID(t *testing.T) {
	s, _, _, _ := sideFocusFixture(nil)
	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New()

	// Spawn from Primary Card -> pane.spawn with parentId=p-a, harness=shell, taskId=t-1, cwd=/repo/app.
	effs := p.Do(SpawnSideShell(), s)
	if len(effs) != 1 {
		t.Fatalf("spawn effects = %+v, want 1 Run effect", effs)
	}
	run, ok := effs[0].(page.Run)
	if !ok || run.Action != "pane.spawn" {
		t.Fatalf("spawn effect = %#v, want page.Run{Action: pane.spawn}", effs[0])
	}
	if run.Args["harness"] != "shell" || run.Args["parentId"] != "p-a" || run.Args["taskId"] != "t-1" || run.Args["cwd"] != "/repo/app" {
		t.Fatalf("unexpected pane.spawn args: %+v", run.Args)
	}

	// On successful Finished{Action: "pane.spawn"}, focus moves to Col 3 side shell.
	p.Do(page.Finished{Action: "pane.spawn"}, s)
	if f := p.Facts(s); f.Extra["sideFocus"] != "shell" || f.Focused.Kind != "pane" {
		t.Fatalf("after pane.spawn Finished, expected Col 3 shell focus, got focused=%+v extra=%+v", f.Focused.Ref(), f.Extra)
	}

	// Spawning while already focused on a side shell still attaches parentId to the card's primary pane (p-a)!
	effs = p.Do(SpawnSideShell(), s)
	run, ok = effs[0].(page.Run)
	if !ok || run.Args["parentId"] != "p-a" {
		t.Fatalf("spawn from Col 3 must use primary parentId p-a, got %+v", effs)
	}

	// Turn without paneId reports an error status instead of spawning.
	noPaneSnap := fakeSnap{
		records: map[string][]domain.Record{
			"turn": {{ID: "tr-orphan", Kind: "turn", Props: map[string]any{"prompt": "No pane"}}},
		},
		dotFocus: -1,
	}
	p2 := fullSpec.New()
	effs = p2.Do(SpawnSideShell(), noPaneSnap)
	if len(effs) != 1 {
		t.Fatalf("orphan spawn effects = %+v, want 1 Status error", effs)
	}
	if st, ok := effs[0].(page.Status); !ok || !st.IsErr {
		t.Fatalf("orphan spawn effect = %#v, want Status{IsErr: true}", effs[0])
	}
}

func TestFeedSideFocusOptOutSetting(t *testing.T) {
	s, trA2, trA1, _ := sideFocusFixture(map[string]bool{"ui.feed_side_focus": false})
	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New()

	if f := p.Facts(s); f.Extra["sideFocusEnabled"] != "" || f.Extra["sideFocused"] != "" || f.Focused.ID != trA2.ID {
		t.Fatalf("opt-out facts unexpected: focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}

	// All column focus and promotion intents are no-ops when ui.feed_side_focus=false.
	p.Do(SideFocus(1), s)
	p.Do(SideFocusCycle(), s)
	p.Do(page.Window{Step: 1}, s)
	p.Do(SidePromote(), s)
	p.Do(SideCycleChild(1), s)
	if f := p.Facts(s); f.Focused.ID != trA2.ID || f.Extra["sideFocus"] != "primary" || f.Extra["sideFocused"] != "" {
		t.Fatalf("opt-out must keep focus on primary card, got focused=%s extra=%+v", f.Focused.ID, f.Extra)
	}

	// Turn paging with h/l still works normally.
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Focused.ID; got != trA1.ID {
		t.Fatalf("opt-out h turn paging failed: got %q, want %q", got, trA1.ID)
	}
	p.Do(page.Column{Step: 1}, s)

	// Draw highlights ONLY Col 2 Primary Card, never Col 3 or Col 4.
	pal := render.DefaultPalette()
	area := render.Rect{X: 0, Y: 0, W: 160, H: 40}
	scr := render.NewScreen(area.W, area.H)
	p.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, s)
	padX := area.X + 3
	contentW := area.W - 6
	cardX := ComputeRowCols(padX, 0, contentW, 6).Card.X
	rowY := -1
	for y := 3; y < area.H; y++ {
		if scr.CellAt(cardX, y).Rune == '╭' || scr.CellAt(cardX+peekEdgeReserve, y).Rune == '╭' {
			rowY = y
			break
		}
	}
	if rowY < 0 {
		t.Fatalf("opt-out: could not locate primary card box")
	}
	cols := ComputeRowCols(padX, rowY, contentW, 6)
	if !rectHasFocusColor(scr, cols.Card, pal.Focus) || rectHasFocusColor(scr, cols.Shell, pal.Focus) || rectHasFocusColor(scr, cols.Extra, pal.Focus) {
		t.Fatalf("opt-out must paint pal.Focus strictly on primary card only")
	}

	// Stacked layout also disables side focus even when ui.feed_side_focus=true.
	stackedSnap, _, _, _ := sideFocusFixture(map[string]bool{"ui.feed_side_focus": true})
	stackedSnap.records["setting"] = []domain.Record{
		{ID: "ui.feed_layout", Kind: "setting", Props: map[string]any{"value": "stacked"}},
	}
	p3 := fullSpec.New()
	if f := p3.Facts(stackedSnap); f.Extra["sideFocusEnabled"] != "" {
		t.Fatalf("stacked layout must disable sideFocusEnabled, got %+v", f.Extra)
	}
}

// The agents that an orchestrator has spawned, and shells that are gone, are no side shells.
func TestSideShellsAreOpenShellsOnly(t *testing.T) {
	kid := func(id, harness, status string, archived bool) domain.Record {
		return domain.Record{ID: id, Kind: "pane", Props: map[string]any{
			"title": id, "harness": harness, "runStatus": status, "parentId": "p-a", "archived": archived}}
	}
	others := []domain.Record{
		kid("w1", "claude", "running", false), kid("w2", "codex", "idle", false), kid("w3", "antigravity", "running", false),
		kid("w4", "opencode", "needs_input", false), kid("w5", "claude", "exited", false),
		kid("gone", "shell", "exited", false), kid("disconnected", "shell", "idle", false), kid("put-away", "shell", "idle", true),
	}
	fullSpec, _ := Specs(composer.New())
	p := fullSpec.New().(*Page)
	s := fakeSnap{children: map[string][]domain.Record{"p-a": others}, alive: map[string]bool{"sh": true, "gone": true, "w1": true, "put-away": true}}
	if first, extra := p.childPanes("p-a", s); first != nil || len(extra) != 0 {
		t.Fatalf("without an open shell: %v and %d more, want none", first, len(extra))
	}
	s.children["p-a"] = append(others, kid("sh", "zsh", "idle", false))
	if first, extra := p.childPanes("p-a", s); first == nil || first.ID != "sh" || len(extra) != 0 {
		t.Fatalf("with one open shell: %v and %d more, want only sh", first, len(extra))
	}
}

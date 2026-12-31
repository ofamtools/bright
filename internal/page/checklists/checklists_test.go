package checklists

import (
	"iter"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type stubSnap struct {
	page.Snapshot
	lists    []domain.Record
	items    []domain.Record
	settings map[string]string
	search   string
	flags    map[string]bool
}

var testSnapVer atomic.Int64

func (stubSnap) Version() int64 { return testSnapVer.Add(1) }
func (stubSnap) Epoch() int64   { return 0 }
func (stubSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (stubSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (s stubSnap) Record(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "setting" && s.settings != nil {
		if v, ok := s.settings[ref.ID]; ok {
			return domain.Record{Kind: "setting", ID: ref.ID, Props: map[string]any{"value": v}}, true
		}
	}
	return domain.Record{}, false
}

func (s stubSnap) Records(kind string) iter.Seq[domain.Record] {
	switch kind {
	case "checklist":
		return slices.Values(s.lists)
	case "checklist_item":
		return slices.Values(s.items)
	default:
		return slices.Values([]domain.Record(nil))
	}
}

func (s stubSnap) Search() string { return s.search }
func (s stubSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(nil, "")
}
func (s stubSnap) Starred(rec domain.Record) bool { return rec.BoolProp("starred") }
func (s stubSnap) Flag(k string, def bool) bool {
	if s.flags == nil {
		return def
	}
	if v, ok := s.flags[k]; ok {
		return v
	}
	return def
}

func renderText(scr *render.Screen) string {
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

func drawPage(p page.Page, s page.Snapshot, w, h int) (*render.Screen, render.Palette) {
	pal := render.DefaultPalette()
	scr := render.NewScreen(w, h)
	scr.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{
		Screen:  scr,
		Area:    render.Rect{X: 0, Y: 0, W: w, H: h},
		Palette: pal,
		Live:    true,
	}, s)
	return scr, pal
}

func typeString(p page.Page, s page.Snapshot, text string) {
	for _, r := range text {
		p.Do(page.Type{Rune: r}, s)
	}
}

func TestMultipleChecklistsNamedAndUnnamedAndInlineRename(t *testing.T) {
	spec := Spec()
	p := spec.New()
	snap := stubSnap{}

	// 1. Create a named checklist via N -> Created -> type -> enter
	effects := p.Do(page.Command{Name: "new_list"}, snap)
	var createEff page.Create
	for _, e := range effects {
		if ce, ok := e.(page.Create); ok {
			createEff = ce
		}
	}
	if createEff.Kind != "checklist" {
		t.Fatalf("new_list effect kind = %q, want checklist", createEff.Kind)
	}

	cl1 := domain.Record{
		Kind: "checklist", ID: "cl-alpha-999",
		Props: map[string]any{"title": "", "states": []string{"open", "done"}, "order": 10},
	}
	snap.lists = append(snap.lists, cl1)
	effects = p.Do(page.Created{Record: cl1}, snap)
	if !p.Facts(snap).Editing {
		t.Fatalf("expected inline rename editor active right after creating checklist")
	}
	typeString(p, snap, "Release Launch")
	effects = p.Do(page.Command{Name: "commit_list_enter"}, snap)
	var patchedTitle string
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == cl1.Ref() {
			patchedTitle, _ = pe.Props["title"].(string)
		}
	}
	if patchedTitle != "Release Launch" {
		t.Fatalf("patched title = %q, want %q", patchedTitle, "Release Launch")
	}
	snap.lists[0].Props["title"] = patchedTitle

	// 2. Create a second UNNAMED checklist and commit blank with esc -> stays unnamed & renders "Untitled checklist"
	cl2 := domain.Record{
		Kind: "checklist", ID: "cl-beta-888",
		Props: map[string]any{"title": "", "states": []string{"open", "done"}, "order": 20},
	}
	snap.lists = append(snap.lists, cl2)
	p.Do(page.Created{Record: cl2}, snap)
	effects = p.Do(page.Command{Name: "commit_list"}, snap)
	for _, e := range effects {
		if _, isDel := e.(page.Delete); isDel {
			t.Fatalf("blank newly created checklist must NOT be deleted on esc (unnamed checklists are first-class)")
		}
	}
	if got := ChecklistTitle(cl2); got != "Untitled checklist" {
		t.Fatalf("ChecklistTitle(unnamed) = %q, want %q", got, "Untitled checklist")
	}

	// Render and verify both named & unnamed lists appear, with zero raw IDs or JSON!
	scr, _ := drawPage(p, snap, 100, 24)
	out := renderText(scr)
	if !strings.Contains(out, "Release Launch") {
		t.Errorf("expected Release Launch in rendered output:\n%s", out)
	}
	if !strings.Contains(out, "Untitled checklist") {
		t.Errorf("expected Untitled checklist in rendered output:\n%s", out)
	}
	if strings.Contains(out, "cl-alpha-999") || strings.Contains(out, "cl-beta-888") {
		t.Errorf("raw internal checklist ID leaked onto screen:\n%s", out)
	}

	// 3. Switch to list 1 and rename inline via rename_list
	p.Do(page.Select{Index: 0}, snap)
	if f := p.Facts(snap); f.Focused.ID != cl1.ID {
		t.Fatalf("focused list = %q, want %q", f.Focused.ID, cl1.ID)
	}
	p.Do(page.Command{Name: "rename_list", Arg: "A"}, snap)
	p.Do(page.Edit{Op: "kill-start"}, snap)
	typeString(p, snap, "Ship Checklist")
	effects = p.Do(page.Command{Name: "commit_list"}, snap)
	renamed := ""
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == cl1.Ref() {
			renamed, _ = pe.Props["title"].(string)
		}
	}
	if renamed != "Ship Checklist" {
		t.Fatalf("inline rename patched %q, want %q", renamed, "Ship Checklist")
	}
}

func TestPerChecklistCustomStatesIndependentCyclingAndRendering(t *testing.T) {
	spec := Spec()
	p := spec.New()

	listA := domain.Record{
		Kind: "checklist", ID: "cl-editorial",
		Props: map[string]any{
			"title":  "Blog Editorial",
			"states": []any{"draft", "review", "published"},
			"order":  10,
		},
	}
	listB := domain.Record{
		Kind: "checklist", ID: "cl-groceries",
		Props: map[string]any{
			"title":  "Groceries",
			"states": []any{"open", "done"},
			"order":  20,
		},
	}
	itemA := domain.Record{
		Kind: "checklist_item", ID: "ci-post-1",
		Props: map[string]any{
			"title": "Write launch post", "checklistId": listA.ID, "state": "draft", "level": 1, "order": 10,
		},
	}
	itemB := domain.Record{
		Kind: "checklist_item", ID: "ci-milk-1",
		Props: map[string]any{
			"title": "Oat milk", "checklistId": listB.ID, "state": "open", "level": 1, "order": 10,
		},
	}
	snap := stubSnap{
		lists: []domain.Record{listA, listB},
		items: []domain.Record{itemA, itemB},
	}

	// Focus items on List A
	p.Do(page.Settle{W: 110, H: 24}, snap)
	p.Do(page.Command{Name: "focus_items"}, snap)

	// Cycle itemA forward: draft -> review -> published -> draft
	wantA := []string{"review", "published", "draft"}
	for _, want := range wantA {
		effects := p.Do(page.Command{Name: "cycle_state", N: 1}, snap)
		var got string
		for _, e := range effects {
			if pe, ok := e.(page.Patch); ok && pe.Ref == itemA.Ref() {
				got, _ = pe.Props["state"].(string)
			}
		}
		if got != want {
			t.Fatalf("List A cycle forward = %q, want %q", got, want)
		}
		snap.items[0].Props["state"] = got
	}

	// Cycle itemA backward: draft -> published
	effects := p.Do(page.Command{Name: "cycle_state", N: -1}, snap)
	var backState string
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == itemA.Ref() {
			backState, _ = pe.Props["state"].(string)
		}
	}
	if backState != "published" {
		t.Fatalf("List A cycle backward = %q, want published", backState)
	}
	// Set itemA to intermediate state "review" and render List A
	snap.items[0].Props["state"] = "review"
	scrA, _ := drawPage(p, snap, 110, 24)
	outA := renderText(scrA)
	if !strings.Contains(outA, "draft") || !strings.Contains(outA, "review") || !strings.Contains(outA, "published") {
		t.Errorf("List A screen missing its custom state pipeline:\n%s", outA)
	}
	if !strings.Contains(outA, "[review]") {
		t.Errorf("List A screen missing intermediate state pill [review]:\n%s", outA)
	}
	if strings.Contains(outA, "Oat milk") {
		t.Errorf("List A must not show List B items:\n%s", outA)
	}

	// Switch to List B via sidebar and verify List B uses ["open", "done"] independently!
	p.Do(page.Window{Step: -1}, snap)
	p.Do(page.Select{Index: 1}, snap)
	p.Do(page.Window{Step: 1}, snap)

	effects = p.Do(page.Command{Name: "cycle_state", N: 1}, snap)
	var gotB string
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == itemB.Ref() {
			gotB, _ = pe.Props["state"].(string)
		}
	}
	if gotB != "done" {
		t.Fatalf("List B cycle forward = %q, want done", gotB)
	}
	snap.items[1].Props["state"] = gotB

	// Edit List B's states inline via S: "todo, doing, blocked, done"
	p.Do(page.Command{Name: "edit_states"}, snap)
	if f := p.Facts(snap); !f.Editing || f.Extra["statesEditing"] != "true" {
		t.Fatalf("expected statesEditing=true after edit_states, got %+v", f.Extra)
	}
	p.Do(page.Edit{Op: "kill-start"}, snap)
	typeString(p, snap, "todo, doing, blocked, done")
	effects = p.Do(page.Command{Name: "commit_states"}, snap)
	var savedStates []string
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == listB.Ref() {
			savedStates, _ = pe.Props["states"].([]string)
		}
	}
	wantStates := []string{"todo", "doing", "blocked", "done"}
	if !slices.Equal(savedStates, wantStates) {
		t.Fatalf("saved custom states = %v, want %v", savedStates, wantStates)
	}
	snap.lists[1].Props["states"] = savedStates

	// Verify pick_state exposes all 4 custom states of List B
	effects = p.Do(page.Command{Name: "pick_state"}, snap)
	var pickEff page.Pick
	for _, e := range effects {
		if pe, ok := e.(page.Pick); ok {
			pickEff = pe
		}
	}
	if len(pickEff.Choices) != 4 || pickEff.Choices[2].ID != "blocked" {
		t.Fatalf("pick_state choices = %+v, want 4 custom states including blocked", pickEff.Choices)
	}
	// Verify choosing "blocked" via set_state patches itemB
	effects = p.Do(page.Command{Name: "set_state", Arg: "blocked"}, snap)
	var picked string
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == itemB.Ref() {
			picked, _ = pe.Props["state"].(string)
		}
	}
	if picked != "blocked" {
		t.Fatalf("set_state patched %q, want blocked", picked)
	}
}

func TestItemOutlinerEditingIndentOutdentAndDefaultFirstState(t *testing.T) {
	spec := Spec()
	p := spec.New()

	listRec := domain.Record{
		Kind: "checklist", ID: "cl-deploy",
		Props: map[string]any{
			"title":  "Deploy",
			"states": []string{"queued", "running", "verified"},
			"order":  10,
		},
	}
	item1 := domain.Record{
		Kind: "checklist_item", ID: "ci-1",
		Props: map[string]any{"title": "Build artifact", "checklistId": listRec.ID, "state": "running", "level": 1, "order": 10},
	}
	item2 := domain.Record{
		Kind: "checklist_item", ID: "ci-2",
		Props: map[string]any{"title": "Run smoke tests", "checklistId": listRec.ID, "state": "queued", "level": 1, "order": 20},
	}
	snap := stubSnap{
		lists: []domain.Record{listRec},
		items: []domain.Record{item1, item2},
	}

	p.Do(page.Settle{W: 100, H: 24}, snap)
	p.Do(page.Command{Name: "focus_items"}, snap)

	// 1. Insert new item below -> must inherit parent checklist's FIRST custom state ("queued")!
	effects := p.Do(page.Command{Name: "insert_item_below"}, snap)
	var createEff page.Create
	for _, e := range effects {
		if ce, ok := e.(page.Create); ok {
			createEff = ce
		}
	}
	if createEff.Kind != "checklist_item" {
		t.Fatalf("insert_item_below kind = %q, want checklist_item", createEff.Kind)
	}
	if got := createEff.Props["state"]; got != "queued" {
		t.Fatalf("new item initial state = %v, want checklist's first state 'queued'", got)
	}

	// 2. Simulate Created -> inline edit -> commit_item_and_new commits text & requests another item
	item3 := domain.Record{
		Kind: "checklist_item", ID: "ci-3",
		Props: map[string]any{"title": "", "checklistId": listRec.ID, "state": "queued", "level": 1, "order": 15},
	}
	snap.items = append(snap.items, item3)
	p.Do(page.Created{Record: item3}, snap)
	typeString(p, snap, "Sign binary")
	effects = p.Do(page.Command{Name: "commit_item_and_new"}, snap)
	var savedText string
	var createdNext bool
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == item3.Ref() {
			savedText, _ = pe.Props["title"].(string)
		}
		if ce, ok := e.(page.Create); ok && ce.Kind == "checklist_item" {
			createdNext = true
		}
	}
	if savedText != "Sign binary" || !createdNext {
		t.Fatalf("commit_item_and_new savedText=%q createdNext=%v, want Sign binary + true", savedText, createdNext)
	}

	// 3. Blank newly created item trimmed on esc
	item4 := domain.Record{
		Kind: "checklist_item", ID: "ci-4",
		Props: map[string]any{"title": "", "checklistId": listRec.ID, "state": "queued", "level": 1, "order": 16},
	}
	snap.items = append(snap.items, item4)
	p.Do(page.Created{Record: item4}, snap)
	effects = p.Do(page.Command{Name: "commit_item"}, snap)
	var deletedBlank bool
	for _, e := range effects {
		if de, ok := e.(page.Delete); ok && de.Ref == item4.Ref() {
			deletedBlank = true
		}
	}
	if !deletedBlank {
		t.Fatalf("expected blank newly created item to be deleted on esc")
	}
	snap.items = snap.items[:2] // back to item1, item2

	// 4. Indent item2 under item1, then outdent back to root
	p.Do(page.Select{Index: 1}, snap)
	effects = p.Do(page.Command{Name: "indent_item"}, snap)
	var indentParent string
	var indentLevel int
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == item2.Ref() {
			indentParent, _ = pe.Props["parentId"].(string)
			indentLevel, _ = pe.Props["level"].(int)
		}
	}
	if indentParent != item1.ID || indentLevel != 2 {
		t.Fatalf("indent patched parentId=%q level=%d, want %q level 2", indentParent, indentLevel, item1.ID)
	}
	snap.items[1].Props["parentId"] = indentParent
	snap.items[1].Props["level"] = indentLevel

	effects = p.Do(page.Command{Name: "outdent_item"}, snap)
	var outdentParent string
	var outdentLevel int
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref == item2.Ref() {
			outdentParent, _ = pe.Props["parentId"].(string)
			outdentLevel, _ = pe.Props["level"].(int)
		}
	}
	if outdentParent != "" || outdentLevel != 1 {
		t.Fatalf("outdent patched parentId=%q level=%d, want \"\" level 1", outdentParent, outdentLevel)
	}
}

func TestFocusExclusivityFinalStateStrikethroughAndNoRawJSONOrIDs(t *testing.T) {
	spec := Spec()
	p := spec.New()

	listRec := domain.Record{
		Kind: "checklist", ID: "cl-secret-id-77",
		Props: map[string]any{
			"title":  "QA Signoff",
			"states": []string{"open", "in_review", "blocked", "done"},
			"order":  10,
		},
	}
	itemDone := domain.Record{
		Kind: "checklist_item", ID: "ci-secret-item-1",
		Props: map[string]any{"title": "Unit tests pass", "checklistId": listRec.ID, "state": "done", "level": 1, "order": 10},
	}
	itemMid := domain.Record{
		Kind: "checklist_item", ID: "ci-secret-item-2",
		Props: map[string]any{"title": "Manual walkthrough", "checklistId": listRec.ID, "state": "in_review", "level": 1, "order": 20},
	}
	snap := stubSnap{
		lists: []domain.Record{listRec},
		items: []domain.Record{itemDone, itemMid},
	}

	// Focus items panel: with Done-bottom enabled (matching Tasks tree), itemMid is index 0
	// and itemDone sits in the bottom Done section at index 1 behind "─── Done (1) ───".
	p.Do(page.Settle{W: 110, H: 24}, snap)
	p.Do(page.Command{Name: "focus_items"}, snap)
	p.Do(page.Select{Index: 0}, snap)

	scr, pal := drawPage(p, snap, 110, 24)
	out := renderText(scr)
	if !strings.Contains(out, "Done (1)") {
		t.Errorf("expected Done (1) bottom section divider in rendered output:\n%s", out)
	}

	// Zero internal IDs and zero raw JSON brackets like ["open"
	for _, bad := range []string{"cl-secret-id-77", "ci-secret-item-1", "ci-secret-item-2", `["open"`} {
		if strings.Contains(out, bad) {
			t.Errorf("screen leaked raw internal data %q:\n%s", bad, out)
		}
	}

	// Check pal.Focus exclusivity: ONLY the focused row's '▌' cell may use pal.Focus!
	w, h := scr.Size()
	focusCells := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cell := scr.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus {
				focusCells++
				if cell.Rune != '▌' {
					t.Errorf("unexpected pal.Focus on rune %q at (%d,%d)", cell.Rune, x, y)
				}
			}
		}
	}
	if focusCells != 1 {
		t.Errorf("expected exactly 1 pal.Focus indicator cell, got %d", focusCells)
	}

	// Verify unfocused final-state item uses AttrItalic|AttrStrike, and focused final-state item reverts to plain pal.Text!
	var foundStruck bool
	for y := 0; y < h; y++ {
		var row strings.Builder
		for x := 0; x < w; x++ {
			row.WriteRune(scr.CellAt(x, y).Rune)
		}
		if idx := strings.Index(row.String(), "Unit tests pass"); idx >= 0 {
			cell := scr.CellAt(idx, y)
			if cell.Attrs&(vt.AttrItalic|vt.AttrStrike) == vt.AttrItalic|vt.AttrStrike {
				foundStruck = true
			}
		}
	}
	if !foundStruck {
		t.Errorf("expected unfocused final-state item to render with AttrItalic|AttrStrike")
	}

	// Now focus item 1 (itemDone): focused row must NOT be struck through!
	p.Do(page.Select{Index: 1}, snap)
	scr2, _ := drawPage(p, snap, 110, 24)
	for y := 0; y < h; y++ {
		var row strings.Builder
		for x := 0; x < w; x++ {
			row.WriteRune(scr2.CellAt(x, y).Rune)
		}
		if idx := strings.Index(row.String(), "Unit tests pass"); idx >= 0 {
			cell := scr2.CellAt(idx, y)
			if cell.Attrs&vt.AttrStrike != 0 {
				t.Errorf("focused final-state item must revert to plain text (no AttrStrike)")
			}
		}
	}

	// Verify narrow viewport and ui.checklists_split=false collapse cleanly without panic
	snapNoSplit := snap
	snapNoSplit.flags = map[string]bool{"ui.checklists_split": false}
	scrNarrow, _ := drawPage(p, snapNoSplit, 48, 16)
	if !strings.Contains(renderText(scrNarrow), "Unit tests pass") {
		t.Errorf("expected items panel visible when collapsed with items focused")
	}
	p.Do(page.Command{Name: "switch_panel"}, snapNoSplit)
	scrListsOnly, _ := drawPage(p, snapNoSplit, 48, 16)
	if !strings.Contains(renderText(scrListsOnly), "QA Signoff") {
		t.Errorf("expected lists panel visible after tab switch in single-pane mode")
	}
}

func TestChecklistsTasksTreeParityFoldMergeWrapIndentAndOutline(t *testing.T) {
	spec := Spec()
	p := spec.New()

	listRec := domain.Record{
		Kind: "checklist", ID: "cl-tree",
		Props: map[string]any{
			"title":  "Launch Tree",
			"states": []string{"open", "doing", "blocked", "done"},
			"order":  10,
		},
	}
	rootA := domain.Record{
		Kind: "checklist_item", ID: "ci-a",
		Props: map[string]any{"title": "Alpha Root", "checklistId": listRec.ID, "state": "doing", "level": 1, "order": 10},
	}
	childA1 := domain.Record{
		Kind: "checklist_item", ID: "ci-a1",
		Props: map[string]any{"title": "Alpha Child 1", "checklistId": listRec.ID, "parentId": "ci-a", "state": "blocked", "level": 2, "order": 10},
	}
	grandA1 := domain.Record{
		Kind: "checklist_item", ID: "ci-a1a",
		Props: map[string]any{"title": "Alpha Grandchild", "checklistId": listRec.ID, "parentId": "ci-a1", "state": "open", "level": 3, "order": 10},
	}
	rootB := domain.Record{
		Kind: "checklist_item", ID: "ci-b",
		Props: map[string]any{"title": "Beta Root", "checklistId": listRec.ID, "state": "open", "level": 1, "order": 20},
	}
	snap := stubSnap{
		lists: []domain.Record{listRec},
		items: []domain.Record{rootA, childA1, grandA1, rootB},
	}

	p.Do(page.Settle{W: 110, H: 26}, snap)
	p.Do(page.Command{Name: "focus_items"}, snap)

	// 1. Fold rootA -> hides childA1 + grandA1 and renders (+2) badge + ▸ chevron.
	p.Do(Fold("collapse", ""), snap)
	if f := p.Facts(snap); f.Cursor.Size != 2 || f.Focused.ID != "ci-a" {
		t.Fatalf("after collapse rootA: size=%d focused=%s, want 2 & ci-a", f.Cursor.Size, f.Focused.ID)
	}
	scrFold, _ := drawPage(p, snap, 110, 26)
	outFold := renderText(scrFold)
	if !strings.Contains(outFold, "▸") || !strings.Contains(outFold, "(+2)") {
		t.Errorf("collapsed root must show ▸ chevron and (+2) hidden badge:\n%s", outFold)
	}
	if strings.Contains(outFold, "Alpha Child 1") {
		t.Errorf("collapsed child must be hidden:\n%s", outFold)
	}

	// Expand all -> restores all 4 rows.
	p.Do(Fold("expand_all", ""), snap)
	if f := p.Facts(snap); f.Cursor.Size != 4 {
		t.Fatalf("after expand_all: size=%d, want 4", f.Cursor.Size)
	}

	// 2. JumpRoot jumps directly from ci-a (index 0) -> ci-b (index 3) and back!
	p.Do(page.JumpRoot{Delta: 1}, snap)
	if f := p.Facts(snap); f.Focused.ID != "ci-b" {
		t.Fatalf("JumpRoot(+1) focused = %q, want ci-b", f.Focused.ID)
	}
	p.Do(page.JumpRoot{Delta: -1}, snap)
	if f := p.Facts(snap); f.Focused.ID != "ci-a" {
		t.Fatalf("JumpRoot(-1) focused = %q, want ci-a", f.Focused.ID)
	}

	// 3. Outdent childA1 while editing saves typed text AND cascades descendant level updates!
	p.Do(page.Select{Index: 1}, snap) // childA1
	p.Do(page.Command{Name: "edit_item", Arg: "A"}, snap)
	typeString(p, snap, " edited")
	effects := p.Do(page.Command{Name: "outdent_item"}, snap)
	var savedEditedText bool
	var outdentedChild bool
	var cascadedGrand bool
	for _, e := range effects {
		pe, ok := e.(page.Patch)
		if !ok {
			continue
		}
		if pe.Ref == childA1.Ref() {
			if title, ok := pe.Props["title"].(string); ok && title == "Alpha Child 1 edited" {
				savedEditedText = true
			}
			if pid, ok := pe.Props["parentId"].(string); ok && pid == "" && pe.Props["level"] == 1 {
				outdentedChild = true
			}
		}
		if pe.Ref == grandA1.Ref() && pe.Props["level"] == 2 {
			cascadedGrand = true
		}
	}
	if !savedEditedText || !outdentedChild || !cascadedGrand {
		t.Fatalf("outdent while editing: savedText=%v outdented=%v cascadedGrand=%v", savedEditedText, outdentedChild, cascadedGrand)
	}
	p.Do(page.Command{Name: "commit_item"}, snap)

	// 4. Backspace on empty item merges back into editing previous item (Tasks board.mergeBlank parity).
	blankItem := domain.Record{
		Kind: "checklist_item", ID: "ci-blank",
		Props: map[string]any{"title": "", "body": "", "checklistId": listRec.ID, "state": "open", "level": 1, "order": 30},
	}
	snap.items = append(snap.items, blankItem)
	p.Do(page.Created{Record: blankItem}, snap)
	effects = p.Do(page.Edit{Op: "backspace"}, snap)
	var deletedBlank bool
	for _, e := range effects {
		if de, ok := e.(page.Delete); ok && de.Ref == blankItem.Ref() {
			deletedBlank = true
		}
	}
	if !deletedBlank || !p.Facts(snap).Editing || p.Facts(snap).Extra["editID"] != "ci-b" {
		t.Fatalf("backspace on empty item should delete blank and edit previous item ci-b: deleted=%v facts=%+v", deletedBlank, p.Facts(snap).Extra)
	}
	p.Do(page.Command{Name: "commit_item"}, snap)
	snap.items = snap.items[:4]

	// 5. Outline layout renders # H1 for roots and ## H2 for depth-1 parents, plus left-gutter bars on unfocused rows!
	snapOutline := snap
	snapOutline.settings = map[string]string{"ui.tasks_tree_layout": "outline"}
	p.Do(page.Select{Index: 3}, snapOutline) // focus ci-b so ci-a & ci-a1 are unfocused
	scrOut, pal := drawPage(p, snapOutline, 110, 26)
	textOut := renderText(scrOut)
	if !strings.Contains(textOut, "# Alpha Root") || !strings.Contains(textOut, "## Alpha Child 1") {
		t.Errorf("outline layout expected '# Alpha Root' and '## Alpha Child 1':\n%s", textOut)
	}
	// Verify left-gutter indicator bars exist and pal.Focus only appears on the focused row.
	w, h := scrOut.Size()
	focusCells := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			cell := scrOut.CellAt(x, y)
			if cell.FG == pal.Focus || cell.BG == pal.Focus {
				focusCells++
				if cell.Rune != '▌' {
					t.Errorf("pal.Focus leaked onto rune %q at (%d,%d)", cell.Rune, x, y)
				}
			}
		}
	}
	if focusCells != 1 {
		t.Errorf("expected exactly 1 pal.Focus cell in outline mode, got %d", focusCells)
	}
}

// chainSnap is a checklist with the chain A > B > C > D and a second list with one fold.
func chainSnap() stubSnap {
	item := func(id, title, list, parent string, level int) domain.Record {
		return domain.Record{Kind: "checklist_item", ID: id, Props: map[string]any{
			"title": title, "checklistId": list, "parentId": parent, "state": "open", "level": level, "order": 10,
		}}
	}
	list := func(id, title string, order int) domain.Record {
		return domain.Record{Kind: "checklist", ID: id, Props: map[string]any{"title": title, "states": []string{"open", "done"}, "order": order}}
	}
	return stubSnap{
		lists: []domain.Record{list("l1", "First", 10), list("l2", "Second", 20)},
		items: []domain.Record{
			item("a", "Alpha", "l1", "", 1), item("b", "Bravo", "l1", "a", 2),
			item("c", "Needle", "l1", "b", 3), item("d", "Delta", "l1", "c", 4),
			item("x", "Other", "l2", "", 1), item("y", "Under other", "l2", "x", 2),
		},
	}
}

func focusedItems(s stubSnap) page.Page {
	p := Spec().New()
	p.Do(page.Settle{W: 110, H: 26}, s)
	p.Do(page.Command{Name: "focus_items"}, s)
	return p
}

func patchOf(effects []page.Effect, id, prop string) any {
	for _, e := range effects {
		if pe, ok := e.(page.Patch); ok && pe.Ref.ID == id {
			if v, ok := pe.Props[prop]; ok {
				return v
			}
		}
	}
	return nil
}

func TestBackspaceKeepsAnEmptiedItemWithFoldedChildren(t *testing.T) {
	s := chainSnap()
	p := focusedItems(s)
	p.Do(page.Select{Index: 1}, s)
	p.Do(Fold("collapse", ""), s)
	p.Do(page.Command{Name: "edit_item", Arg: "A"}, s)
	p.Do(page.Edit{Op: "kill-start"}, s)
	for _, e := range p.Do(page.Edit{Op: "backspace"}, s) {
		if _, ok := e.(page.Delete); ok {
			t.Fatal("deleted an item that has nested items")
		}
	}
	if got := p.Facts(s).Extra["editID"]; got != "b" {
		t.Fatalf("editing %q, want the kept item b", got)
	}
}

func TestOutdentWhileSearchingUsesTheCompleteChecklist(t *testing.T) {
	s := chainSnap()
	s.search = "needle"
	effects := focusedItems(s).Do(page.Command{Name: "outdent_item"}, s)
	if got := patchOf(effects, "c", "parentId"); got != "a" {
		t.Errorf("c moved under %v, want a", got)
	}
	if c, d := patchOf(effects, "c", "level"), patchOf(effects, "d", "level"); c != 2 || d != 3 {
		t.Errorf("levels c=%v d=%v, want 2 and 3", c, d)
	}
}

func TestEditingWhileSearchingStaysOnTheEditedItem(t *testing.T) {
	s := chainSnap()
	s.search = "needle"
	p := focusedItems(s)
	p.Do(page.Command{Name: "edit_item", Arg: "A"}, s)
	p.Do(page.Settle{W: 110, H: 26}, s)
	if got := p.Facts(s).Focused.ID; got != "c" {
		t.Fatalf("focused %q while editing, want c", got)
	}
	var made page.Create
	for _, e := range p.Do(page.Command{Name: "commit_item_and_new"}, s) {
		if ce, ok := e.(page.Create); ok {
			made = ce
		}
	}
	if made.AnchorID != "c" || made.ParentID != "b" {
		t.Errorf("new item beside %q under %q, want beside c under b", made.AnchorID, made.ParentID)
	}
	if got := p.Facts(s).Focused.ID; got != "c" {
		t.Errorf("focused %q after the edit, want c", got)
	}
}

func TestDrawLeavesTheEditBufferAlone(t *testing.T) {
	s := chainSnap()
	p := focusedItems(s).(*Page)
	p.Do(page.Command{Name: "edit_item", Arg: "A"}, s)
	typeString(p, s, strings.Repeat(" word", 40))
	p.editBuf.SetWrapWidth(7)
	scr := render.NewScreen(110, 26)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 110, H: 26}, Palette: render.DefaultPalette(), Live: true}, s)
	if got := p.editBuf.WrapWidth(); got != 7 {
		t.Fatalf("Draw changed the wrap width to %d", got)
	}
	// A line operation uses the drawn width: it kills the last visible line, not all.
	before := p.editBuf.Len()
	p.Do(page.Edit{Op: "kill-start"}, s)
	if after := p.editBuf.Len(); after == 0 || after >= before {
		t.Errorf("kill-start left %d of %d characters, want the lines above to stay", after, before)
	}
	if got := p.editBuf.WrapWidth(); got <= 7 {
		t.Errorf("wrap width %d, want the width of the row", got)
	}
}

func TestExpandAllKeepsTheFoldsOfOtherChecklists(t *testing.T) {
	s := chainSnap()
	p := focusedItems(s).(*Page)
	p.setCollapsed("a", true)
	p.setCollapsed("x", true)
	effects := p.Do(Fold("expand_all", ""), s)
	if p.isCollapsed("a") || !p.isCollapsed("x") {
		t.Errorf("a collapsed=%v, x collapsed=%v, want only x", p.isCollapsed("a"), p.isCollapsed("x"))
	}
	if st, ok := effects[0].(page.Status); !ok || !strings.Contains(st.Text, "(1)") {
		t.Errorf("status %+v, want a count of 1", effects[0])
	}
}

func TestDoneDividerKeepsMultibyteLabels(t *testing.T) {
	for label, want := range map[string]string{"完了": "─── 完 了  (2) ─", "élu": "─── Élu (2) ─", "done": "─── Done (2) ─"} {
		s := stubSnap{lists: []domain.Record{{Kind: "checklist", ID: "c", Props: map[string]any{"title": "Trip", "states": []string{"open", label}}}}}
		for i, state := range []string{"open", label, label} {
			s.items = append(s.items, domain.Record{Kind: "checklist_item", ID: string(rune('a' + i)), Props: map[string]any{
				"checklistId": "c", "title": "Item", "state": state, "order": i,
			}})
		}
		scr, _ := drawPage(focusedItems(s), s, 60, 20)
		if out := renderText(scr); !strings.Contains(out, want) || strings.ContainsRune(out, '\uFFFD') {
			t.Errorf("label %q drawn as\n%s", label, out)
		}
	}
}

func TestChecklistHeaderProgressBarSlantedAndOptOut(t *testing.T) {
	makeSnap := func(done, total int, flags map[string]bool) stubSnap {
		s := stubSnap{
			lists: []domain.Record{{Kind: "checklist", ID: "cl-1", Props: map[string]any{"title": "Launch", "states": []string{"open", "done"}}}},
			flags: flags,
		}
		for i := range total {
			st := "open"
			if i < done {
				st = "done"
			}
			s.items = append(s.items, domain.Record{Kind: "checklist_item", ID: string(rune('a' + i)), Props: map[string]any{
				"checklistId": "cl-1", "title": "Task", "state": st, "order": i,
			}})
		}
		return s
	}

	// Partial completion (2/4): 4 filled cyan ▰ + 4 muted ▱ beside "2/4 done".
	sPartial := makeSnap(2, 4, nil)
	scr, pal := drawPage(focusedItems(sPartial), sPartial, 100, 20)
	out := renderText(scr)
	if !strings.Contains(out, "▰▰▰▰▱▱▱▱ 2/4 done") {
		t.Fatalf("expected 8-cell slanted bar beside 2/4 done:\n%s", out)
	}
	filledCyan, emptyMuted := 0, 0
	w, h := scr.Size()
	for y := range h {
		for x := range w {
			c := scr.CellAt(x, y)
			if c.Rune == '▰' && c.FG == pal.Cyan {
				filledCyan++
			}
			if c.Rune == '▱' && c.FG == pal.Muted {
				emptyMuted++
			}
		}
	}
	if filledCyan != 4 || emptyMuted != 4 {
		t.Errorf("partial bar colors: cyan ▰=%d muted ▱=%d, want 4 and 4", filledCyan, emptyMuted)
	}

	// All done (4/4): 8 filled emerald ▰ beside "4/4 done".
	sAll := makeSnap(4, 4, nil)
	scrAll, palAll := drawPage(focusedItems(sAll), sAll, 100, 20)
	if outAll := renderText(scrAll); !strings.Contains(outAll, "▰▰▰▰▰▰▰▰ 4/4 done") {
		t.Fatalf("expected full emerald slanted bar beside 4/4 done:\n%s", outAll)
	}
	filledEmerald := 0
	for y := range h {
		for x := range w {
			if c := scrAll.CellAt(x, y); c.Rune == '▰' && c.FG == palAll.Emerald {
				filledEmerald++
			}
		}
	}
	if filledEmerald != 8 {
		t.Errorf("complete bar emerald ▰=%d, want 8", filledEmerald)
	}

	// Empty list (0/0): count text only, no bar.
	sEmpty := makeSnap(0, 0, nil)
	scrEmpty, _ := drawPage(focusedItems(sEmpty), sEmpty, 100, 20)
	outEmpty := renderText(scrEmpty)
	if !strings.Contains(outEmpty, "0 items") || strings.ContainsAny(outEmpty, "▰▱") {
		t.Fatalf("empty checklist should show 0 items with no bar:\n%s", outEmpty)
	}

	// Opt-out (ui.slanted_progress_bars = false): count text only, no bar.
	sOff := makeSnap(2, 4, map[string]bool{domain.SlantedProgressBarsSetting: false})
	scrOff, _ := drawPage(focusedItems(sOff), sOff, 100, 20)
	outOff := renderText(scrOff)
	if !strings.Contains(outOff, "2/4 done") || strings.ContainsAny(outOff, "▰▱") {
		t.Fatalf("opted-out checklist should show 2/4 done with no bar:\n%s", outOff)
	}
}

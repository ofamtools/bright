package form

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/formnav"
)

func TestFormTraitFactsAndFocusRingCycle(t *testing.T) {
	spec := Spec(Ask{
		Record: domain.Record{Kind: "task", ID: "t-ring", Props: map[string]any{"title": "Alpha"}},
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Alpha"},
			{Name: "done", Label: "Done", Type: domain.PropBool, Value: false},
		},
	})
	for _, k := range spec.Keys {
		if k.Mode == "normal" && (k.Name == "tab" || k.Name == "backtab" || k.Name == "ctrl+s" || k.Name == "shift+enter") {
			t.Fatalf("key %q in normal mode must route via minor.trait.form, not Spec.Keys: %+v", k.Name, k)
		}
	}
	p := spec.New().(*Page)
	f := p.Facts(nil)
	if !slices.Contains(f.MinorModes, "minor.trait.form") || f.Guards["formActive"] != "true" {
		t.Fatalf("form Facts missing minor.trait.form / formActive: minor=%v guards=%v", f.MinorModes, f.Guards)
	}
	if p.FieldIndex() != 0 {
		t.Fatalf("FocusFirst must focus field 0 on open, got %d", p.FieldIndex())
	}
	if got := p.Actions(); !slices.Equal(got, []string{formnav.ActionUpdate, formnav.ActionCancel}) {
		t.Fatalf("initial edit actions = %v, want [update cancel]", got)
	}

	// Cycle forward: field 0 -> field 1 -> update -> cancel -> field 0
	p.Do(page.Command{Name: "form_next"}, nil)
	if p.FieldIndex() != 1 {
		t.Fatalf("after 1st form_next: fieldIdx=%d, want 1", p.FieldIndex())
	}
	p.Do(page.Command{Name: "form_next"}, nil)
	if act, ok := p.FocusedAction(); !ok || act != formnav.ActionUpdate {
		t.Fatalf("after 2nd form_next: action=%q ok=%v, want update", act, ok)
	}
	p.Do(page.Command{Name: "form_next"}, nil)
	if act, ok := p.FocusedAction(); !ok || act != formnav.ActionCancel {
		t.Fatalf("after 3rd form_next: action=%q ok=%v, want cancel", act, ok)
	}
	p.Do(page.Command{Name: "form_next"}, nil)
	if _, onAct := p.FocusedAction(); onAct || p.FieldIndex() != 0 {
		t.Fatalf("after wrap form_next: fieldIdx=%d onAct=%v, want 0 false", p.FieldIndex(), onAct)
	}
	// Cycle backward wraps from field 0 -> cancel
	p.Do(page.Command{Name: "form_prev"}, nil)
	if act, ok := p.FocusedAction(); !ok || act != formnav.ActionCancel {
		t.Fatalf("after wrap form_prev: action=%q ok=%v, want cancel", act, ok)
	}
}

func TestDynamicSaveAsNewAppearsAndDisappearsLiveWithTitle(t *testing.T) {
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-dyn", Props: map[string]any{"title": "Alpha"}},
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Alpha"},
			{Name: "status", Label: "Status", Type: domain.PropString, Value: "todo"},
		},
	})
	screen, _ := screenTextAt(p, flagSnap{}, 80, 18)
	if !strings.Contains(screen, "[ Update ]") || !strings.Contains(screen, "[ Cancel ]") {
		t.Fatalf("edit form must render [ Update ] and [ Cancel ]:\n%s", screen)
	}
	if strings.Contains(screen, "[ + Save as New ]") {
		t.Fatalf("edit form must not show [ + Save as New ] before title changes:\n%s", screen)
	}

	// Start editing title: on the very first keystroke that changes title, [ + Save as New ] appears!
	press("normal", "i")
	p.Do(page.Type{Rune: '2'}, nil)
	if !p.SaveState().TitleChanged {
		t.Fatal("TitleChanged must flip true immediately while typing in title")
	}
	screen, _ = screenTextAt(p, flagSnap{}, 80, 18)
	if !strings.Contains(screen, "[ + Save as New ]") {
		t.Fatalf("[ + Save as New ] must appear immediately when title changes:\n%s", screen)
	}

	// Backspace back to original title -> [ + Save as New ] disappears!
	p.Do(page.Edit{Op: "backspace"}, nil)
	if p.SaveState().TitleChanged {
		t.Fatal("TitleChanged must flip false when title reverts to original")
	}
	screen, _ = screenTextAt(p, flagSnap{}, 80, 18)
	if strings.Contains(screen, "[ + Save as New ]") {
		t.Fatalf("[ + Save as New ] must disappear when title reverts:\n%s", screen)
	}

	// Change title and step out with tab -> commits locally, exits insert mode, advances focus, keeps [ + Save as New ]!
	p.Do(page.Type{Rune: 'X'}, nil)
	press("insert", "tab")
	if p.EditingText() || p.FieldIndex() != 1 || !p.SaveState().TitleChanged {
		t.Fatalf("insert tab failed: editing=%v fieldIdx=%d titleChanged=%v", p.EditingText(), p.FieldIndex(), p.SaveState().TitleChanged)
	}
	if got := p.Actions(); !slices.Equal(got, []string{formnav.ActionUpdate, formnav.ActionSaveAsNew, formnav.ActionCancel}) {
		t.Fatalf("actions after title change = %v", got)
	}
}

func TestStrictVimEscAndExWriteAndOptOutGuard(t *testing.T) {
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-ex", Props: map[string]any{"title": "Alpha", "status": "todo"}},
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Alpha"},
			{Name: "status", Label: "Status", Type: domain.PropString, Value: "todo"},
		},
	})

	// Strict Vim esc: in insert mode, esc exits to normal mode without emitting page.Close.
	press("normal", "i")
	p.Do(page.Type{Rune: '!'}, nil)
	if eff := press("insert", "esc"); len(eff) != 0 || p.EditingText() {
		t.Fatalf("esc in insert mode must only exit insert mode: eff=%+v editing=%v", eff, p.EditingText())
	}
	// Second esc in normal mode emits page.Close.
	if eff := press("normal", "esc"); len(eff) != 1 || eff[0] != (page.Close{}) {
		t.Fatalf("esc in normal mode must close form: eff=%+v", eff)
	}

	// Change non-title field only:
	p.Do(SetField(1, "review"), nil)
	// :w with guard enabled -> rejects same title with exact status error!
	eff := p.Do(page.Command{Name: "form_write"}, flagSnap{})
	if len(eff) != 1 || eff[0] != (page.Status{Text: SameTitleWriteError, IsErr: true}) {
		t.Fatalf(":w same-title rejection gave %+v, want %q", eff, SameTitleWriteError)
	}
	// :w! -> force-overwrites with NeedsConfirm=false!
	eff = p.Do(page.Command{Name: "form_write_force"}, flagSnap{})
	res, ok := eff[1].(page.Result)
	if !ok {
		t.Fatalf(":w! gave %+v", eff)
	}
	upd, ok := res.Value.(UpdateRequested)
	if !ok || upd.NeedsConfirm || upd.Changed["status"] != "review" {
		t.Fatalf(":w! UpdateRequested = %+v", res.Value)
	}

	// Clicking [ Update ] with guard enabled -> NeedsConfirm=true; with guard disabled -> NeedsConfirm=false!
	eff = p.Do(page.Click{Kind: "action", ID: formnav.ActionUpdate}, flagSnap{})
	if upd2 := eff[1].(page.Result).Value.(UpdateRequested); !upd2.NeedsConfirm {
		t.Fatalf("[ Update ] with guard=true must request confirmation: %+v", upd2)
	}
	noGuard := flagSnap{flags: map[string]bool{domain.FormSaveAsNewGuardSetting: false}}
	eff = p.Do(page.Click{Kind: "action", ID: formnav.ActionUpdate}, noGuard)
	if upd3 := eff[1].(page.Result).Value.(UpdateRequested); upd3.NeedsConfirm {
		t.Fatalf("[ Update ] with guard=false must not request confirmation: %+v", upd3)
	}
	// :w with guard=false and unchanged title -> direct update without rejection!
	eff = p.Do(page.Command{Name: "form_write"}, noGuard)
	if upd4, ok := eff[1].(page.Result).Value.(UpdateRequested); !ok || upd4.NeedsConfirm {
		t.Fatalf(":w with guard=false gave %+v", eff)
	}

	// Change title -> :w saves as new!
	p.Do(SetField(0, "Alpha Copy"), nil)
	eff = p.Do(page.Command{Name: "form_write"}, flagSnap{})
	san, ok := eff[1].(page.Result).Value.(SaveAsNewRequested)
	if !ok || san.Kind != "task" || san.Values["title"] != "Alpha Copy" || san.Values["status"] != "review" {
		t.Fatalf(":w with title changed gave %+v", eff)
	}

	// Verify rendered hit zones include action buttons.
	_, sc := screenTextAt(p, flagSnap{}, 80, 18)
	hits := map[string]bool{}
	for y := range 18 {
		for x := range 80 {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "action" {
					hits[z.ID] = true
				}
			}
		}
	}
	for _, wantID := range []string{formnav.ActionUpdate, formnav.ActionSaveAsNew, formnav.ActionCancel} {
		if !hits[wantID] {
			t.Fatalf("missing clickable hit zone for action %q, got %v", wantID, hits)
		}
	}
}

func TestCreateFormShowsCreateAndCancelButtons(t *testing.T) {
	p, _ := openForm(Ask{
		Draft:  true,
		Record: domain.Record{Props: map[string]any{"title": "New task"}},
		Fields: []Field{{Name: "title", Label: "Title", Type: domain.PropString, Value: ""}},
	})
	screen, _ := screenTextAt(p, flagSnap{}, 80, 16)
	if !strings.Contains(screen, "[ Create ]") || !strings.Contains(screen, "[ Cancel ]") {
		t.Fatalf("create form must show [ Create ] and [ Cancel ]:\n%s", screen)
	}
	if strings.Contains(screen, "[ Update ]") || strings.Contains(screen, "[ + Save as New ]") {
		t.Fatalf("create form must not show edit buttons:\n%s", screen)
	}
	// Clicking [ Create ] submits draft!
	p.Do(SetField(0, "Ship it"), nil)
	eff := p.Do(page.Click{Kind: "action", ID: formnav.ActionCreate}, flagSnap{})
	if len(eff) != 2 {
		t.Fatalf("click [ Create ] gave %+v", eff)
	}
	if sub, ok := eff[1].(page.Result).Value.(Submitted); !ok || sub.Values["title"] != "Ship it" {
		t.Fatalf("click [ Create ] result = %+v", eff[1])
	}
}

func TestExCommandLineInFormFooter(t *testing.T) {
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-bar", Props: map[string]any{"title": "Alpha"}},
		Fields: []Field{{Name: "title", Label: "Title", Type: domain.PropString, Value: "Alpha"}},
	})
	press("normal", ":")
	if !p.ExMode() || !p.Facts(nil).Editing {
		t.Fatal(": must activate exMode with Editing=true")
	}
	p.Do(page.Type{Rune: 'w'}, nil)
	p.Do(page.Type{Rune: '!'}, nil)
	screen, _ := screenTextAt(p, flagSnap{}, 80, 16)
	if !strings.Contains(screen, ":w!") {
		t.Fatalf("footer should render :w! while typing ex command:\n%s", screen)
	}
	eff := press("insert", "enter")
	if p.ExMode() {
		t.Fatal("enter should exit exMode")
	}
	if len(eff) != 2 {
		t.Fatalf(":w! enter gave %+v", eff)
	}
	if _, ok := eff[1].(page.Result).Value.(UpdateRequested); !ok {
		t.Fatalf(":w! enter result = %+v", eff[1])
	}
}

// Verify palette usage: focused action button uses pal.Focus exclusively.
func TestFocusedActionButtonUsesFocusToken(t *testing.T) {
	pal := render.DefaultPalette()
	p, _ := openForm(Ask{
		Draft:  true,
		Fields: []Field{{Name: "title", Label: "Title", Type: domain.PropString, Value: "X"}},
	})
	p.Do(page.Command{Name: "form_next"}, nil) // focus [ Create ]
	if act, ok := p.FocusedAction(); !ok || act != formnav.ActionCreate {
		t.Fatalf("expected [ Create ] focused, got %q %v", act, ok)
	}
	_, sc := screenTextAt(p, flagSnap{}, 80, 16)
	foundFocus := false
	for y := range 16 {
		for x := range 80 {
			if sc.CellAt(x, y).BG == pal.Focus {
				foundFocus = true
				break
			}
		}
	}
	if !foundFocus {
		t.Fatal("focused action button must highlight with pal.Focus")
	}
}

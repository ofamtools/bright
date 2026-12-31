package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// Contract for task-758ed592 (AC-3, AC-4, AC-5 and display hygiene).
//
// Everything is driven by keystrokes and checked against the store or the rendered
// screen. `e` opens the typed record form (locked by TestUniversalTypedRecordFormAllWidgets);
// creation and action forms reuse that same overlayForm: `enter` edits or picks a field,
// `ctrl+s` submits, two `esc` presses unwind a child picker to its form.

type uiHarness struct {
	t    *testing.T
	st   *store.Store
	a    *App
	term *vt.Terminal
}

func (h *uiHarness) wantScreen(want ...string) {
	h.t.Helper()
	scr := h.screen()
	for _, w := range want {
		if !strings.Contains(scr, w) {
			h.t.Fatalf("screen lacks %q:\n%s", w, scr)
		}
	}
}

func (h *uiHarness) resize(w, ht int) {
	h.a.SetSize(w, ht)
	h.term = vt.New(w, ht)
}

const uiW, uiH = 200, 60

func newUI(t *testing.T) *uiHarness {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDemo(ctx, st); err != nil {
		t.Fatal(err)
	}
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: store.SettingPromptLaunchPicker}, "value", false)
	cat := catalog.NewDefault()
	m := mux.New(nil)
	t.Cleanup(m.StopAll)
	// The dispatcher and engine get no multiplexer: spawns are recorded, never executed.
	pipe := pipeline.NewEngine(st, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, nil, pipe)})
	a.SetSize(uiW, uiH)
	h := &uiHarness{t: t, st: st, a: a, term: vt.New(uiW, uiH)}
	h.screen()
	return h
}

func (h *uiHarness) screen() string {
	h.t.Helper()
	var out bytes.Buffer
	h.a.RenderFrame(&out)
	_, _ = h.term.Write(out.Bytes())
	return h.term.PlainText()
}

// line returns the first rendered line containing want.
func (h *uiHarness) line(want string) string {
	h.t.Helper()
	scr := h.screen()
	for _, l := range strings.Split(scr, "\n") {
		if strings.Contains(l, want) {
			return l
		}
	}
	h.t.Fatalf("no rendered line contains %q:\n%s", want, scr)
	return ""
}

func (h *uiHarness) press(names ...string) {
	for _, n := range names {
		k := keymap.Key{Name: n}
		if r := []rune(n); len(r) == 1 {
			k.Rune = r[0]
		} else if n == "space" {
			k.Rune = ' '
		}
		h.a.HandleKeyForTest(k)
	}
}

func (h *uiHarness) text(s string) {
	for _, r := range s {
		if r == ' ' {
			h.press("space")
		} else {
			h.press(string(r))
		}
	}
}

func (h *uiHarness) get(kind, id string) domain.Record {
	h.t.Helper()
	rec, err := h.st.Get(context.Background(), domain.Ref{Kind: kind, ID: id})
	if err != nil {
		h.t.Fatalf("get %s:%s: %v", kind, id, err)
	}
	return rec
}

func (h *uiHarness) list(kind string) []domain.Record {
	h.t.Helper()
	recs, err := h.st.List(context.Background(), domain.Query{Kind: kind})
	if err != nil {
		h.t.Fatal(err)
	}
	return recs
}

// find returns the one record of kind whose property has the given value.
func (h *uiHarness) find(kind, prop, value string) domain.Record {
	h.t.Helper()
	for _, r := range h.list(kind) {
		if r.StringProp(prop) == value {
			return r
		}
	}
	h.t.Fatalf("no %s with %s=%q was stored (status %q)", kind, prop, value, h.a.ui.statusMsg)
	return domain.Record{}
}

// focus puts the Data page cursor on one record.
func (h *uiHarness) focus(kind, id string) {
	h.t.Helper()
	h.a.openHostedPage(pageData, data.Table())
	for i, sc := range newPageSnapshot(h.a).Schemas() {
		if sc.Kind == kind {
			h.a.tellShown(data.Noun(i))
		}
	}
	h.a.refreshCacheIfNeeded()
	n := len(newPageSnapshot(h.a).Find(kind, ""))
	for i := range n {
		h.a.tellShown(page.Select{Index: i})
		if rec, ok := h.a.focusedRecord(); ok && rec.Kind == kind && rec.ID == id {
			return
		}
	}
	if rec, ok := h.a.focusedRecord(); !ok || rec.Kind != kind || rec.ID != id {
		h.t.Fatalf("could not focus %s:%s", kind, id)
	}
}

// palette runs one catalog action from the `:` command palette.
func (h *uiHarness) palette(actionID string) {
	h.t.Helper()
	h.press(":")
	h.text(actionID)
	items := h.a.overlayActionsList(h.a.currentFacts())
	for i, sp := range items {
		if sp.ID == actionID {
			for ; i > 0; i-- {
				h.press("ctrl+n")
			}
			pickFocused(h.a)
			return
		}
	}
	h.t.Fatalf("palette does not list %q", actionID)
}

func (h *uiHarness) wantForm() {
	h.t.Helper()
	if _, ok := formPage(h.a); h.a.ui.overlay != overlayForm || !ok {
		h.t.Fatalf("want a structured form, got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
}

// fieldIndex finds a form field by any of its accepted names or labels.
func (h *uiHarness) fieldIndex(names ...string) int {
	h.t.Helper()
	h.wantForm()
	fp, _ := formPage(h.a)
	fields := fp.Fields()
	var have []string
	for _, n := range names {
		for i, f := range fields {
			if strings.EqualFold(f.Name, n) || strings.EqualFold(f.Label, n) {
				return i
			}
		}
	}
	for _, f := range fields {
		have = append(have, f.Name)
	}
	h.t.Fatalf("form has no field %v, only %v", names, have)
	return -1
}

func (h *uiHarness) value(names ...string) string {
	h.t.Helper()
	fp, _ := formPage(h.a)
	return domain.FormatValue(fp.Fields()[h.fieldIndex(names...)].Value)
}

// toField moves to a field with ordinary motions.
func (h *uiHarness) toField(names ...string) {
	h.t.Helper()
	want := h.fieldIndex(names...)
	h.press("g", "g")
	for i := 0; i < want; i++ {
		h.press("j")
	}
	fp, _ := formPage(h.a)
	if got := fp.FieldIndex(); got != want {
		h.t.Fatalf("j moved to field %d, want %d (%v)", got, want, names)
	}
}

func (h *uiHarness) fill(text string, names ...string) {
	h.t.Helper()
	h.toField(names...)
	h.press("enter")
	if h.childOpen() || !h.a.ui.overlayInsert {
		h.t.Fatalf("enter on text field %v must start inline editing", names)
	}
	h.press("ctrl+u")
	h.text(text)
	h.press("enter")
	h.wantForm()
	if got := h.value(names...); got != text {
		h.t.Fatalf("field %v = %q, want %q", names, got, text)
	}
}

// childOpen reports whether a fuzzy picker is open, nested in a form or standalone.
func (h *uiHarness) childOpen() bool {
	if h.a.ui.overlay == overlayPicker {
		return true
	}
	_, ok := dropdownPage(h.a)
	return ok
}

func (h *uiHarness) choices() []picker.Item {
	h.t.Helper()
	if !h.childOpen() {
		h.t.Fatalf("want a fuzzy picker, got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if h.a.ui.overlay == overlayPicker {
		return h.a.filteredPickerItems()
	}
	dd, _ := dropdownPage(h.a)
	return dd.Filtered(newPageSnapshot(h.a))
}

func (h *uiHarness) wantChoice(label string) {
	h.t.Helper()
	var have []string
	for _, it := range h.choices() {
		if strings.Contains(it.Label, label) {
			return
		}
		have = append(have, it.Label)
	}
	h.t.Fatalf("picker does not offer %q, only %q", label, have)
}

// pickFocused takes the row under the cursor of a list, also while its filter is typed: enter
// leaves the filter, and in normal mode it picks.
func pickFocused(a *App) {
	if _, typing, on := a.typedFilter(); on && typing {
		a.HandleKeyForTest(keymap.Key{Name: "enter"})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
}

// choose filters the open picker by typing and accepts the match, which must contain want.
func (h *uiHarness) choose(filter, want string) {
	h.t.Helper()
	h.choices()
	if !h.a.ui.isOverlayInsert() && filter != "" {
		h.press("/")
	}
	h.text(filter)
	got := h.choices()
	if len(got) == 0 || !strings.Contains(got[0].Label, want) {
		h.t.Fatalf("typing %q must select %q, got %+v", filter, want, got)
	}
	pickFocused(h.a)
}

func (h *uiHarness) pick(filter, want string, names ...string) {
	h.t.Helper()
	h.toField(names...)
	h.press("enter")
	h.choose(filter, want)
	h.wantForm()
}

func (h *uiHarness) submit() {
	h.t.Helper()
	h.press("ctrl+s")
	if h.a.ui.overlay != overlayNone || h.a.ui.statusIsErr {
		h.t.Fatalf("ctrl+s did not submit: overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
}

// --- AC-3: editing any property ---

func TestEditPropertyNeverAsksForSyntax(t *testing.T) {
	h := newUI(t)
	for _, ref := range []domain.Ref{
		{Kind: "task", ID: "task-01"}, {Kind: "pipeline", ID: "pipe-verify"},
		{Kind: "binding", ID: "bind.rl.yank"}, {Kind: "setting", ID: "mux.layout"},
	} {
		h.focus(ref.Kind, ref.ID)
		h.press("e")
		h.wantForm()
		h.press("esc")
		if h.a.ui.overlay != overlayNone {
			t.Fatalf("esc must close the %s form", ref.Kind)
		}
	}

	h.focus("task", "task-01")
	h.press("e")
	h.pick("rev", "review", "status")
	h.pick("outliner", "outliner editing", "parentId")
	h.toField("starred")
	h.press("space")
	h.press(":", "w", "!", "enter")
	task := h.get("task", "task-01")
	if task.StringProp("status") != "review" || task.StringProp("parentId") != "task-08" || task.BoolProp("starred") {
		t.Errorf("status=%q parentId=%q starred=%v", task.StringProp("status"), task.StringProp("parentId"), task.BoolProp("starred"))
	}
}

func TestEditJSONObjectIsStructured(t *testing.T) {
	const id = "bind.motion.normal.down"
	h := newUI(t)
	h.a.ui.inspectorOpen = false // only the form is under test here
	h.focus("binding", id)
	h.press("e")
	h.toField("args")
	if scr := h.screen(); strings.Contains(scr, "map[") {
		t.Error("form renders a raw Go map for args")
	}
	h.press("enter")
	for _, want := range []string{"unit", "delta"} {
		h.wantChoice(want)
	}
	if scr := h.screen(); strings.Contains(scr, "+ Add entry") || strings.Contains(scr, "Remove entry") {
		t.Fatalf("JSON entry picker must not inject fake add/remove rows:\n%s", scr)
	}

	// One esc press unwinds to the same field.
	h.press("esc")
	h.wantForm()
	fp, _ := formPage(h.a)
	if h.childOpen() || fp.Fields()[fp.FieldIndex()].Name != "args" {
		t.Fatal("esc must return from the entry list to the args field")
	}

	// `n` adds an entry directly; `d` removes an entry directly.
	h.press("enter")
	h.press("n")
	h.fill("count", "key")
	h.fill("5", "value")
	h.press("ctrl+s")
	h.press("esc", ":", "w", "!", "enter")
	args, ok := h.get("binding", id).Props["args"].(map[string]any)
	if !ok {
		t.Fatalf("args is no longer an object: %#v", h.get("binding", id).Props["args"])
	}
	if args["unit"] != "row" || domain.FormatValue(args["delta"]) != "1" || args["count"] != float64(5) {
		t.Errorf("args = %#v, want unit and delta kept and count=5 as a number", args)
	}
	// Delete the focused entry directly with `d` and save.
	h.focus("binding", id)
	h.press("e")
	h.toField("args")
	h.press("enter", "d", "esc", ":", "w", "!", "enter")
	argsAfter, _ := h.get("binding", id).Props["args"].(map[string]any)
	if len(argsAfter) != len(args)-1 {
		t.Errorf("d should remove 1 entry directly, before=%d after=%d (%#v)", len(args), len(argsAfter), argsAfter)
	}
}

func TestEditJSONListIsStructured(t *testing.T) {
	h := newUI(t)
	h.focus("question", "qst-agent-01")
	h.press("e")
	h.toField("choices")
	h.press("enter")
	h.wantChoice("Run immediately via gh CLI")
	if scr := h.screen(); strings.Contains(scr, "+ Add entry") || strings.Contains(scr, "Remove entry") {
		t.Fatalf("JSON list picker must not inject fake add/remove rows:\n%s", scr)
	}
	h.press("n")
	h.fill("Defer to tomorrow", "value")
	h.press("ctrl+s")
	h.press("esc", ":", "w", "!", "enter")
	got, _ := h.get("question", "qst-agent-01").Props["choices"].([]any)
	if len(got) != 3 || got[0] != "Run immediately via gh CLI" || got[2] != "Defer to tomorrow" {
		t.Errorf("choices = %#v, want the new entry appended", got)
	}
	h.focus("question", "qst-agent-01")
	h.press("e")
	h.toField("choices")
	h.press("enter", "d", "esc", ":", "w", "!", "enter")
	afterDel, _ := h.get("question", "qst-agent-01").Props["choices"].([]any)
	if len(afterDel) != 2 {
		t.Errorf("d should delete focused list entry, got %#v", afterDel)
	}
}

func TestEditTagsOpensMultiSelectTagDropdownAndCommentAddAutoTargets(t *testing.T) {
	h := newUI(t)
	h.focus("task", "task-01")
	h.press("e")
	h.toField("tags")
	h.press("enter")
	if scr := h.screen(); strings.Contains(scr, "+ Add entry") || strings.Contains(scr, "Remove entry") {
		t.Fatalf("tags field must open multi-select Tag Dropdown, not raw JSON entries:\n%s", scr)
	}
	if _, ok := h.a.over.activeDropdownPage(); !ok {
		t.Fatalf("expected active dropdown modal for PropTags field")
	}
	h.press("esc", "esc")

	// Invoking comment.add while focused on task-01 must auto-fill targetKind + targetId.
	sp, ok := h.a.catalog.Get("comment.add")
	if !ok {
		t.Fatal("comment.add missing from catalog")
	}
	rec, okRec := h.a.focusedRecord()
	if !okRec {
		t.Fatal("expected focused record")
	}
	_, args := h.a.commandRecord(sp, rec, true)
	if args["targetKind"] != rec.Kind || args["targetId"] != rec.ID {
		t.Fatalf("comment.add commandRecord = %#v, want targetKind=%q targetId=%q", args, rec.Kind, rec.ID)
	}
}

func TestAddCustomPropertyForm(t *testing.T) {
	h := newUI(t)
	h.focus("task", "task-01")
	h.press("e")
	h.press("G")
	h.press("enter")
	h.fill("sprint", "Property Name")
	h.fill("Winter = 3", "Value")
	h.press("ctrl+s")
	if got := h.get("task", "task-01").StringProp("sprint"); got != "Winter = 3" {
		t.Errorf("sprint = %q, want the value stored verbatim", got)
	}
}

// --- AC-3: creation and element actions ---

func TestSpawnPaneForm(t *testing.T) {
	h := newUI(t)
	h.a.ui.page = pageAgents
	h.press("n")
	h.wantForm()
	h.fieldIndex("prompt")
	h.pick("codex", "OpenAI Codex", "harness")
	h.fill("Parser work", "title")
	h.pick("outliner", "outliner editing", "taskId", "task")
	h.submit()
	pane := h.find("pane", "title", "Parser work")
	if pane.StringProp("harness") != "codex" || pane.StringProp("taskId") != "task-08" {
		t.Errorf("pane harness=%q taskId=%q", pane.StringProp("harness"), pane.StringProp("taskId"))
	}
	if h.a.ui.page != pageAgents {
		t.Errorf("page = %s, want agents after a spawn", h.a.ui.page)
	}
}

func TestAddStepForm(t *testing.T) {
	h := newUI(t)
	h.a.ui.page = pagePipelines
	h.press("tab") // to the steps
	pipe, _ := h.a.selectedPipeline()
	h.press("o")
	h.wantForm()
	h.fieldIndex("harness")
	h.toField("stepKind")
	h.press("enter")
	for _, k := range []string{"agent", "shell", "gate", "record"} {
		h.wantChoice(k)
	}
	h.choose("shell", "shell")
	h.fill("Vet it", "name")
	h.fill("go vet ./...", "command", "prompt")
	h.submit()
	step := h.find("step", "name", "Vet it")
	rels, _ := h.st.Related(context.Background(), pipe.Ref(), "has_step")
	attached := false
	for _, r := range rels {
		if r.From == pipe.Ref() && r.To == step.Ref() {
			attached = true
			break
		}
	}
	if step.StringProp("stepKind") != "shell" || step.StringProp("command") != "go vet ./..." || !attached {
		t.Errorf("step = %v (attached=%v), want a shell step attached to %s via has_step", step.Props, attached, pipe.ID)
	}
}

func TestAnswerQuestionFromChoices(t *testing.T) {
	t.Run("listed choice", func(t *testing.T) {
		h := newUI(t)
		h.focus("question", "qst-agent-01")
		h.press("a")
		h.wantChoice("Prompt confirm dialog first")
		pickFocused(h.a)
		q := h.get("question", "qst-agent-01")
		if q.StringProp("answer") != "Run immediately via gh CLI" || q.StringProp("status") != "answered" {
			t.Errorf("answer=%q status=%q", q.StringProp("answer"), q.StringProp("status"))
		}
	})
	t.Run("custom answer", func(t *testing.T) {
		h := newUI(t)
		h.focus("question", "qst-agent-01")
		h.press("a")
		h.choose("custom", "Custom answer")
		if h.a.ui.overlay != overlayInput {
			t.Fatalf("overlay = %q, want plain text input", h.a.ui.overlay)
		}
		h.text("Neither")
		h.press("enter")
		if got := h.get("question", "qst-agent-01").StringProp("answer"); got != "Neither" {
			t.Errorf("answer = %q, want Neither", got)
		}
	})
}

func TestAttachLinkPicksTask(t *testing.T) {
	h := newUI(t)
	h.focus("link", "lnk-01")
	before := h.st.Epoch()
	h.press("t", "a")
	if h.st.Epoch() != before {
		t.Fatal("t attached the link before a task was chosen")
	}
	h.choose("outliner", "outliner editing")
	if got := h.get("link", "lnk-01").StringProp("taskId"); got != "task-08" {
		t.Errorf("taskId = %q, want task-08", got)
	}
}

func TestCreateRecordFormFollowsSchema(t *testing.T) {
	h := newUI(t)
	h.focus("pr", "pr-142")
	h.press("n")
	h.wantForm()
	if h.fieldIndex("title") != 0 {
		t.Error("the label field must lead the form")
	}
	h.fill("fix: cursor drift", "title")
	h.pick("draft", "draft", "status")
	h.pick("outliner", "outliner editing", "taskId")
	h.submit()
	pr := h.find("pr", "title", "fix: cursor drift")
	if pr.StringProp("status") != "draft" || pr.StringProp("taskId") != "task-08" {
		t.Errorf("pr status=%q taskId=%q", pr.StringProp("status"), pr.StringProp("taskId"))
	}
}

// --- AC-4: Command Palette ---

func TestPaletteRelationAddNeedsNoTypedIDs(t *testing.T) {
	h := newUI(t)
	h.palette("relation.add")
	h.pick("tasks", "Tasks", "fromKind")
	h.pick("outliner", "outliner editing", "fromId")
	h.fill("relates_to", "edge")
	h.pick("pull req", "Pull Requests", "toKind")
	h.pick("minor-mode", "minor-mode", "toId")
	h.submit()
	rels, err := h.st.Related(context.Background(), domain.Ref{Kind: "task", ID: "task-08"}, "relates_to")
	if err != nil || len(rels) != 1 || rels[0].To != (domain.Ref{Kind: "pr", ID: "pr-145"}) {
		t.Fatalf("relations = %+v (err=%v), want task-08 -> pr-145", rels, err)
	}
}

func TestChangingKindClearsDependentReference(t *testing.T) {
	h := newUI(t)
	h.palette("relation.add")
	h.pick("tasks", "Tasks", "fromKind")
	h.pick("outliner", "outliner editing", "fromId")
	h.pick("pull req", "Pull Requests", "fromKind")
	if got := h.value("fromId"); got != "" {
		t.Errorf("fromId = %q, a task cannot stay selected under pull requests", got)
	}
}

func TestPaletteCreateRecordPicksNounFirst(t *testing.T) {
	h := newUI(t)
	h.palette("record.create")
	h.choose("pull req", "Pull Requests")
	h.fill("From palette", "title")
	h.submit()
	h.find("pr", "title", "From palette")
}

// Every action that lacks a required argument must open a picker or form, never fail.
func TestPalettePromptsForEveryMissingArgument(t *testing.T) {
	h := newUI(t)
	focused, err := h.st.Get(context.Background(), domain.Ref{Kind: "harness", ID: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range h.a.catalog.All() {
		autoArgs := h.a.ui.commandArgsFor(spec, focused, true)
		missing := false
		for _, p := range spec.Params {
			_, supplied := autoArgs[p.Name]
			missing = missing || (p.Required && !supplied)
		}
		// Motions and Readline operations are key-driven and have no prompt.
		if !missing || spec.ID == "ui.motion" || spec.ID == "ui.readline" {
			continue
		}
		t.Run(spec.ID, func(t *testing.T) {
			h.t = t
			h.a.ui.overlay, h.a.ui.overlayInsert = overlayNone, false
			h.a.setStatus("", false)
			h.focus("harness", "claude") // matches no action's own target noun
			before := h.st.Epoch()
			h.palette(spec.ID)
			if o := h.a.ui.overlay; o != overlayForm && o != overlayPicker {
				t.Errorf("overlay = %q status = %q, want a form or picker", o, h.a.ui.statusMsg)
			}
			if h.a.ui.statusIsErr {
				t.Errorf("opening the prompt reported an error: %q", h.a.ui.statusMsg)
			}
			if h.st.Epoch() != before {
				t.Error("opening the prompt changed the store")
			}
		})
	}
}

func TestMissingRequiredFieldKeepsFormOpen(t *testing.T) {
	h := newUI(t)
	before := h.st.Epoch()
	h.press("g", "N")
	h.fill("Deploys", "plural")
	h.press("ctrl+s")
	h.wantForm()
	if !strings.Contains(h.screen(), "is required") || !h.a.ui.statusIsErr {
		t.Error("the form must show which field is required")
	}
	if got := h.value("plural"); got != "Deploys" {
		t.Errorf("plural = %q, the entered value was lost", got)
	}
	fp, _ := formPage(h.a)
	if got := fp.FieldIndex(); got != h.fieldIndex("kind") {
		t.Errorf("focus is on field %d, want the missing one", got)
	}
	if h.st.Epoch() != before {
		t.Error("a rejected submit changed the store")
	}

	h.fill("deployment", "kind")
	h.submit()
	if got := h.get("noun", "deployment").StringProp("plural"); got != "Deploys" {
		t.Errorf("plural = %q, want Deploys", got)
	}
}

func TestInvalidIntegerKeepsFormOpen(t *testing.T) {
	h := newUI(t)
	h.palette("schedule.create")
	h.fill("Nightly", "title")
	h.toField("everySeconds")
	h.press("enter", "ctrl+u")
	h.text("soon")
	h.press("enter", "ctrl+s")
	h.wantForm()
	if !strings.Contains(h.screen(), "must be an integer") {
		t.Error("the form must explain the invalid integer")
	}
	for _, s := range h.list("schedule") {
		if s.StringProp("title") == "Nightly" {
			t.Error("a schedule was created from an invalid form")
		}
	}
}

// --- AC-5: unwinding and isolation ---

func TestEscUnwindsChildPickerThenForm(t *testing.T) {
	h := newUI(t)
	h.a.ui.page = pageAgents
	h.press("n")
	h.fill("Keep me", "title")
	before := h.st.Epoch()

	h.toField("taskId", "task")
	h.press("enter")
	h.text("outl")
	h.press("esc")
	if !h.childOpen() || h.a.ui.overlayInsert {
		t.Fatal("first esc must leave INSERT and keep the picker open")
	}
	h.press("3", "esc")
	if !h.childOpen() || h.a.ui.vimCount != 0 {
		t.Fatal("esc must cancel a pending count before it closes the picker")
	}
	h.press("esc")
	h.wantForm()
	if h.childOpen() {
		t.Fatal("next esc must close the child picker")
	}
	fp, _ := formPage(h.a)
	if got := fp.FieldIndex(); got != h.fieldIndex("taskId", "task") {
		t.Errorf("returned to field %d, want the task field", got)
	}
	if h.value("title") != "Keep me" || h.value("taskId", "task") != "" {
		t.Errorf("title=%q task=%q after a cancelled pick", h.value("title"), h.value("taskId", "task"))
	}
	h.press("esc")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("esc must close the form, got %q", h.a.ui.overlay)
	}
	if h.st.Epoch() != before {
		t.Error("a cancelled form changed the store")
	}
}

func TestBracketsNeverSwitchPageInsideForm(t *testing.T) {
	h := newUI(t)
	h.a.ui.page = pageAgents
	h.press("n")
	h.wantForm()
	h.press("[", "]", "]")
	h.toField("harness")
	h.press("enter", "]", "esc", "[", "[")
	if h.a.ui.page != pageAgents {
		t.Errorf("page = %s, want agents", h.a.ui.page)
	}
}

func TestPickerWithoutMatchesIsSafe(t *testing.T) {
	h := newUI(t)
	h.focus("link", "lnk-01")
	h.press("t", "a")
	h.choices()
	before := h.st.Epoch()
	h.press("/")
	h.text("zzqqxx")
	if got := h.choices(); len(got) != 0 {
		t.Fatalf("nonsense filter matched %+v", got)
	}
	h.press("enter")
	h.choices() // still open
	if !strings.Contains(h.screen(), "No matching") || h.st.Epoch() != before {
		t.Error("an empty picker must say so and submit nothing")
	}
}

// --- Display hygiene: the human label leads, IDs stay inspectable ---

func TestTaskPickerBadgeIsNotAnID(t *testing.T) {
	h := newUI(t)
	for _, it := range h.a.taskPickerItems(false) {
		if it.Badge == it.ID {
			t.Fatalf("task %q leads with its raw ID", it.Label)
		}
	}
}

func TestPagesLeadWithHumanLabels(t *testing.T) {
	h := newUI(t)
	u := h.a.ui
	u.inspectorOpen = false

	u.page = pageTasks
	if l := h.line("Tasks drawer outliner"); strings.Contains(l, "task-08") {
		t.Errorf("Tasks row shows a raw ID: %q", l)
	}

	h.focus("turn", "turn-01")
	row, header := h.line("turn-01"), h.line("HARNESS")
	_, table, _ := strings.Cut(header, "│") // skip the noun sidebar
	if cols := strings.Fields(table); len(cols) < 2 || cols[0] != "TITLE" || cols[len(cols)-1] != "ID" {
		t.Errorf("Data columns must run from TITLE to a trailing ID, got %v", cols)
	}
	if !strings.Contains(row, "Ship Mabuchii") {
		t.Errorf("Data row must show the referenced task's label: %q", row)
	}

	h.a.openHostedPage(pageConfig, config.Tab(3))
	if l := h.line("Active Theme"); strings.Contains(l, "ui.theme") && strings.Index(l, "ui.theme") < strings.Index(l, "Active Theme") {
		t.Errorf("Config row leads with a raw ID: %q", l)
	}

	u.page = pagePipelines
	for _, p := range u.cache.pipelines {
		if p.ID == "pipe-tdd-7step" {
			h.a.tell(pagePipelines, page.Show{Record: p})
		}
	}
	if scr := h.screen(); !strings.Contains(scr, "TASKS IN PIPELINE") || strings.Contains(scr, "run-tdd-") {
		t.Error("Pipelines page must name runs by label, not by raw run ID")
	}
}

func TestInspectorResolvesReferences(t *testing.T) {
	h := newUI(t)
	h.focus("task", "task-08")
	if l := h.line("parentId"); !strings.Contains(l, "7-Step") {
		t.Errorf("Inspector must show the parent's label: %q", l)
	}
	h.line("task-08") // the record's own ID stays inspectable
}

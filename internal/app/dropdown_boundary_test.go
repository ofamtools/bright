package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

// Contract for task-3225cf4e (AC-5). Locked in step 2: do not edit.
//
// Moving dropdown state behind formDropdown methods must not change what any key does.
// Everything is driven by keystrokes and checked against the store, the rendered
// screen or the projected Facts, so these tests pass before and after the refactor. The
// matching red test is archtest.TestRepositoryKeepsPrivateFieldsPrivate.

// openParent opens task-01's form and the single-select picker of its parentId field.
func openParent(t *testing.T) *uiHarness {
	t.Helper()
	h := newUI(t)
	h.focus("task", "task-01")
	h.press("e")
	h.toField("parentId")
	h.press("enter")
	h.wantDropdown(true)
	return h
}

// openTags opens the standalone multi-select tag picker on task-01.
func openTags(t *testing.T, tags ...string) *uiHarness {
	t.Helper()
	h := newUI(t)
	ref := domain.Ref{Kind: "task", ID: "task-01"}
	if _, err := h.st.SetProperty(context.Background(), ref, "tags", tags); err != nil {
		t.Fatal(err)
	}
	h.focus(ref.Kind, ref.ID)
	h.press("#")
	if _, typing, _ := h.a.typedFilter(); !typing { // a short list starts in normal mode
		h.press("/")
	}
	h.wantDropdown(true)
	return h
}

func (h *uiHarness) wantDropdown(filter bool) {
	h.t.Helper()
	if _, ok := dropdownPage(h.a); h.a.ui.overlay != overlayForm || !ok {
		h.t.Fatalf("want an open dropdown, got overlay=%q status=%q", h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if h.a.ui.overlayInsert != filter {
		h.t.Fatalf("typing goes to the filter = %v, want %v", h.a.ui.overlayInsert, filter)
	}
	want, other := "FILTER  >", "NORMAL  >"
	if !filter {
		want, other = other, want
	}
	if scr := h.screen(); !strings.Contains(scr, want) || strings.Contains(scr, other) {
		h.t.Fatalf("screen must show %q:\n%s", want, scr)
	}
}

func (h *uiHarness) closed() bool { _, ok := dropdownPage(h.a); return !ok }

func (h *uiHarness) wantFacts(empty, top, bottom bool) {
	h.t.Helper()
	f := h.a.currentFacts()
	if f.Empty != empty || f.AtTop != top || f.AtBottom != bottom {
		h.t.Errorf("facts empty=%v top=%v bottom=%v, want %v %v %v", f.Empty, f.AtTop, f.AtBottom, empty, top, bottom)
	}
}

func (h *uiHarness) tags() []string {
	h.t.Helper()
	return h.get("task", "task-01").Tags()
}

func labels(items []picker.Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Label
	}
	return out
}

// --- empty ---

func TestDropdownWithoutMatchesIsInert(t *testing.T) {
	h := openParent(t)
	before := h.st.Epoch()
	parent := h.get("task", "task-01").StringProp("parentId")
	h.text("zzqqxx")
	if !strings.Contains(h.screen(), "No matching options.") {
		t.Error("an empty dropdown must say so")
	}
	h.press("tab", "down", "up", "ctrl+n", "ctrl+p")
	h.wantDropdown(true)
	h.press("enter") // leaves the filter, as esc does
	h.wantDropdown(false)
	h.wantFacts(true, true, true)
	for _, keys := range [][]string{{"j"}, {"k"}, {"3", "j"}, {"G"}, {"g", "g"}, {"ctrl+d"}, {"ctrl+u"}, {"M"}, {"space"}, {"tab"}, {"enter"}} {
		h.press(keys...)
		h.wantDropdown(false)
		h.wantFacts(true, true, true)
	}
	if h.st.Epoch() != before || h.get("task", "task-01").StringProp("parentId") != parent {
		t.Error("keys in an empty dropdown changed the store")
	}
	// Clearing the filter brings every option back.
	h.press("i", "ctrl+u")
	h.wantDropdown(true)
	if len(h.choices()) < 2 {
		t.Error("clearing the filter must restore the options")
	}
}

func TestTagFilterWithoutMatchesOffersCreation(t *testing.T) {
	h := openTags(t)
	h.text("zzqqxx")
	if got := labels(h.choices()); !slices.Equal(got, []string{"+ Create #zzqqxx"}) {
		t.Errorf("choices = %q", got)
	}
	if !strings.Contains(h.screen(), "+ Create #zzqqxx") {
		t.Error("the create row is not rendered")
	}
	h.press("ctrl+u")
	h.text("urgent") // an existing tag is never offered for creation
	for _, l := range labels(h.choices()) {
		if strings.HasPrefix(l, "+ Create") {
			t.Errorf("offered %q for an existing tag", l)
		}
	}
}

// --- loading ---

func TestDropdownOpensReady(t *testing.T) {
	h := newUI(t)
	h.focus("task", "task-01")
	h.press("e")
	h.pick("outliner", "outliner editing", "parentId")
	h.toField("parentId")
	h.press("enter")
	h.wantDropdown(true)
	if len(h.choices()) != len(h.list("task"))+1 { // every task and "(none)"
		t.Errorf("%d choices for %d tasks", len(h.choices()), len(h.list("task")))
	}
	// The cursor starts on the current value, so picking at once keeps it.
	if !strings.Contains(h.line("● "+h.get("task", "task-08").Title()[:20]), "▌") {
		t.Error("the current value must be marked and focused")
	}
	pickFocused(h.a)
	h.press(":", "w", "!", "enter")
	if got := h.get("task", "task-01").StringProp("parentId"); got != "task-08" {
		t.Errorf("parentId = %q after confirming the current value", got)
	}

	h = openTags(t, "adhoc")
	if scr := h.screen(); !strings.Contains(scr, "(multi-select)") {
		t.Error("the tag picker must be titled as a multi-select")
	}
	if len(h.choices()) != len(h.list("tag"))+1 {
		t.Errorf("%d choices for %d tags and one ad-hoc tag", len(h.choices()), len(h.list("tag")))
	}
	h.line("[✓] #adhoc")
}

// A reference to a noun labelled by something other than title lists that label.
func TestDropdownUsesTheTargetLabel(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()
	for _, noun := range []struct {
		id    string
		props map[string]any
	}{
		{"gadget", map[string]any{"labelProp": "serial", "properties": []domain.PropertySpec{{Name: "serial", Type: domain.PropString}}}},
		{"holder", map[string]any{"labelProp": "title", "properties": []domain.PropertySpec{
			{Name: "title", Type: domain.PropString}, {Name: "gadget", Type: domain.PropRef, TargetKind: "gadget"},
		}}},
	} {
		if _, err := h.st.Create(ctx, "noun", noun.id, noun.props); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.st.Create(ctx, "gadget", "gadget-1", map[string]any{"serial": "SN-ALPHA", "title": "Wrong label"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Create(ctx, "holder", "holder-1", map[string]any{"title": "Holder"}); err != nil {
		t.Fatal(err)
	}
	h.a.refreshCacheIfNeeded()
	h.focus("holder", "holder-1")
	h.press("e")
	h.toField("gadget")
	h.press("enter")
	h.wantChoice("SN-ALPHA")
	h.choose("sn-al", "SN-ALPHA")
	h.press(":", "w", "!", "enter")
	if got := h.get("holder", "holder-1").StringProp("gadget"); got != "gadget-1" {
		t.Errorf("gadget = %q", got)
	}
}

// --- populated ---

// Each key sequence must land on one option: enter commits it, and Facts agree.
// Every sequence first moves to a known row, so the cases can share one app.
func TestDropdownCursorKeys(t *testing.T) {
	h := openParent(t)
	h.press("esc", "esc")
	n := len(h.list("task")) + 1
	if n < 6 {
		t.Fatalf("demo data offers only %d parents", n)
	}
	last := n - 1
	for _, tc := range []struct {
		keys []string
		want int
	}{
		{[]string{"esc", "g", "g"}, 0},
		{[]string{"esc", "g", "g", "j"}, 1},
		{[]string{"esc", "g", "g", "2", "j"}, 2},
		{[]string{"esc", "g", "g", "down", "down", "up"}, 1},
		{[]string{"esc", "G"}, last},
		{[]string{"esc", "G", "3", "k"}, last - 3},
		{[]string{"esc", "3", "G"}, 2},
		{[]string{"esc", "G", "2", "g", "g"}, 1},
		{[]string{"esc", "g", "g", "9", "9", "j"}, last},
		{[]string{"esc", "G", "9", "9", "k"}, 0},
		{[]string{"esc", "G", "H"}, 0},
		{[]string{"esc", "g", "g", "M"}, n / 2},
		{[]string{"esc", "g", "g", "L"}, last},
		{[]string{"esc", "G", "j"}, last},
		{[]string{"ctrl+u", "x", "ctrl+u", "ctrl+n", "ctrl+n"}, 2},
		{[]string{"ctrl+u", "x", "ctrl+u", "ctrl+n", "ctrl+n", "ctrl+p"}, 1},
		{[]string{"ctrl+u", "x", "ctrl+u", "down", "down", "up"}, 1},
	} {
		t.Run(strings.Join(tc.keys, " "), func(t *testing.T) {
			h.t = t
			h.press("enter")
			h.wantDropdown(true)
			items := slices.Clone(h.choices())
			h.press(tc.keys...)
			if !h.a.ui.overlayInsert {
				h.wantFacts(false, tc.want == 0, tc.want == last)
			}
			if l := h.focusedOption(); !strings.Contains(l, items[tc.want].Label[:min(20, len(items[tc.want].Label))]) {
				t.Errorf("focused row %q, want %q", l, items[tc.want].Label)
			}
			pickFocused(h.a)
			if !h.closed() {
				t.Fatal("enter must close a single-select dropdown")
			}
			h.wantForm()
			if got := h.value("parentId"); got != items[tc.want].ID {
				t.Errorf("committed %q, want %q", got, items[tc.want].ID)
			}
		})
	}
	h.press(":", "w", "!", "enter")
	if got := h.get("task", "task-01").StringProp("parentId"); got != "task-01" {
		t.Errorf("persisted parentId = %q, want task-01", got)
	}
}

// focusedOption returns the option row that carries the focus bar.
func (h *uiHarness) focusedOption() string {
	h.t.Helper()
	for _, l := range strings.Split(h.screen(), "\n") {
		for _, mark := range []string{"▌ ○ ", "▌ ● ", "▌ [ ] ", "▌ [✓] "} {
			if _, row, ok := strings.Cut(l, mark); ok {
				return row
			}
		}
	}
	h.t.Fatalf("no focused option:\n%s", h.screen())
	return ""
}

func TestDropdownFilterEditing(t *testing.T) {
	h := openParent(t)
	all := len(h.choices())
	h.press("down", "down")
	h.text("e") // still matches several options
	if got := h.choices(); len(got) < 3 || !strings.Contains(h.focusedOption(), got[0].Label[:min(20, len(got[0].Label))]) {
		t.Errorf("typing must focus the first of %q, got %q", labels(got), h.focusedOption())
	}
	h.press("ctrl+u")
	h.text("outliner zz")
	if len(h.choices()) != 0 {
		t.Fatalf("filter matched %q", labels(h.choices()))
	}
	h.press("ctrl+w") // drops "zz"
	if got := h.choices(); len(got) == 0 || got[0].ID != "task-08" {
		t.Fatalf("after ctrl+w: %q", labels(got))
	}
	if !strings.Contains(h.focusedOption(), "outliner") {
		t.Errorf("focused %q", h.focusedOption())
	}
	h.press("ctrl+a", "ctrl+k")
	if len(h.choices()) != all {
		t.Error("ctrl+a ctrl+k must empty the filter")
	}
	h.text("jk G")
	if !strings.Contains(h.screen(), "> jk G") {
		t.Error("motion letters must be literal in FILTER")
	}
	h.press("esc")
	h.wantDropdown(false)
	for _, key := range []string{"i", "a", "/"} {
		h.press(key)
		h.wantDropdown(true)
		h.press("esc")
	}
	if !strings.Contains(h.screen(), "> jk G") {
		t.Error("changing mode must keep the filter text")
	}
}

func TestTagDropdownTogglesAndCreates(t *testing.T) {
	h := openTags(t, "urgent")
	h.line("[✓] #urgent")
	h.text("blocked")
	h.press("tab")
	h.line("[✓] #blocked")
	h.press("tab")
	h.line("[ ] #blocked")
	h.press("tab", "ctrl+u")

	// tab, and enter in normal mode, turn the create row into a checked option and clear the filter.
	for _, key := range []string{"tab", "enter"} {
		name := "made-by-" + key
		h.text(name)
		h.press("ctrl+n", "ctrl+n", "ctrl+n") // the create row is always last
		if key == "enter" {
			pickFocused(h.a)
			h.wantDropdown(false)
			h.press("i")
		} else {
			h.press(key)
		}
		h.wantDropdown(true)
		if strings.Contains(h.screen(), "> "+name) {
			t.Errorf("%s left the filter text behind", key)
		}
		h.wantChoice("#" + name)
		h.text(name)
		h.line("[✓] #" + name)
		h.press("ctrl+u")
	}

	// NORMAL: space toggles the focused row; the original tag goes away.
	h.text("urgent")
	h.press("esc", "space")
	h.line("[ ] #urgent")
	if !slices.Equal(h.tags(), []string{"urgent"}) {
		t.Errorf("tags changed before confirming: %q", h.tags())
	}
	h.press("enter")
	if h.a.ui.overlay != overlayNone || dialogHeld(h.a, overlayForm) || h.a.ui.overlayInsert {
		t.Fatalf("enter must close the tag picker, overlay=%q", h.a.ui.overlay)
	}
	if got, want := h.tags(), []string{"blocked", "made-by-enter", "made-by-tab"}; !slices.Equal(got, want) {
		t.Errorf("tags = %q, want %q", got, want)
	}
}

// Space is a literal in FILTER, so tag names and queries may contain it.
func TestSpaceTypesInFilterMode(t *testing.T) {
	h := openTags(t)
	h.text("two words")
	h.wantChoice("+ Create #two words")
	h.press("esc", "space")
	h.wantChoice("#two words")
	h.press("enter")
	if got := h.tags(); !slices.Equal(got, []string{"two words"}) {
		t.Errorf("tags = %q", got)
	}
}

// Multi-select inside a creation form commits to the draft, in option order.
func TestDraftMultiSelectCommitsToTheForm(t *testing.T) {
	h := newUI(t)
	_, err := h.st.Create(context.Background(), "noun", "gizmo", map[string]any{
		"plural": "Gizmos", "labelProp": "title",
		"properties": []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "parts", Type: domain.PropMultiEnum, Options: []string{"wheel", "lever", "spring"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.palette("record.create")
	h.choose("gizmo", "Gizmo")
	h.fill("My gizmo", "title")
	h.toField("parts")
	h.press("enter")
	h.wantDropdown(false)
	h.press("/")
	h.wantDropdown(true)
	h.text("spring")
	h.press("tab", "ctrl+u")
	h.text("wheel")
	h.press("tab")
	pickFocused(h.a)
	h.wantForm()
	if !h.closed() || h.a.ui.overlayInsert {
		t.Fatal("enter must return to the creation form")
	}
	h.submit()
	if got := h.find("gizmo", "title", "My gizmo").Props["parts"]; fmt.Sprint(got) != "[wheel spring]" {
		t.Errorf("parts = %v", got)
	}
}

// --- error ---

func TestDropdownReportsAFailedCommit(t *testing.T) {
	h := openParent(t)
	if err := h.st.Delete(context.Background(), domain.Ref{Kind: "task", ID: "task-01"}); err != nil {
		t.Fatal(err)
	}
	h.press("esc", "G", "enter")
	if !h.closed() {
		t.Error("the dropdown must close after picking")
	}
	h.press(":", "w", "!", "enter")
	h.screen()
	if !h.a.ui.statusIsErr || h.a.ui.statusMsg == "" {
		t.Errorf("a failed commit must show an error, status=%q", h.a.ui.statusMsg)
	}
}

func TestConfirmingNoTagsClearsThem(t *testing.T) {
	h := openTags(t, "urgent")
	h.text("urgent")
	h.press("tab")
	pickFocused(h.a)
	if h.a.ui.statusIsErr || len(h.tags()) != 0 {
		t.Errorf("tags = %q, status = %q", h.tags(), h.a.ui.statusMsg)
	}
}

// --- esc ---

func TestEscLeavesFilterThenDropdownThenForm(t *testing.T) {
	h := openParent(t)
	fp, _ := formPage(h.a)
	field := fp.FieldIndex()
	title := h.value("title")
	before := h.st.Epoch()
	h.text("out")
	h.press("esc")
	h.wantDropdown(false)
	for _, prefix := range []string{"3", "g"} {
		h.press(prefix, "esc")
		h.wantDropdown(false)
		if h.a.ui.vimCount != 0 || h.a.keymap.Pending() != "" {
			t.Errorf("esc must cancel the pending %q", prefix)
		}
	}
	h.press("esc")
	h.wantForm()
	if !h.closed() || h.a.ui.overlayInsert {
		t.Fatal("esc in NORMAL must return to the record form")
	}
	if fp.FieldIndex() != field || h.value("title") != title {
		t.Error("cancelling must leave the parent form as it was")
	}
	h.press("enter")
	h.wantDropdown(true) // reopened with an empty filter
	if strings.Contains(h.screen(), "> out") {
		t.Error("a cancelled filter must not come back")
	}
	h.press("esc", "q")
	h.wantForm()
	if !h.closed() {
		t.Fatal("q in NORMAL must close the dropdown")
	}
	h.press("esc")
	if h.a.ui.overlay != overlayNone || h.st.Epoch() != before {
		t.Errorf("overlay=%q, store changed=%v", h.a.ui.overlay, h.st.Epoch() != before)
	}
}

func TestCancellingTheTagPickerDiscardsChecks(t *testing.T) {
	for _, last := range []string{"esc", "q"} {
		t.Run(last, func(t *testing.T) {
			h := openTags(t, "urgent")
			h.text("blocked")
			h.press("tab", "esc", last)
			if h.a.ui.overlay != overlayNone || dialogHeld(h.a, overlayForm) || h.a.ui.overlayInsert {
				t.Fatalf("%s must close the tag picker, overlay=%q", last, h.a.ui.overlay)
			}
			if !slices.Equal(h.tags(), []string{"urgent"}) {
				t.Errorf("tags = %q after cancelling", h.tags())
			}
		})
	}
}

func TestBracketsStayInsideTheDropdown(t *testing.T) {
	for name, open := range map[string]func(*testing.T) *uiHarness{
		"single": openParent,
		"multi":  func(t *testing.T) *uiHarness { return openTags(t) },
	} {
		t.Run(name, func(t *testing.T) {
			h := open(t)
			h.press("[", "]", "]")
			h.wantDropdown(true)
			if !strings.Contains(h.screen(), "> []]") {
				t.Error("brackets must be literal in FILTER")
			}
			h.press("ctrl+u", "esc", "[", "]", "]")
			h.wantDropdown(false)
			if h.a.ui.page != pageData {
				t.Errorf("page = %s, want data", h.a.ui.page)
			}
		})
	}
}

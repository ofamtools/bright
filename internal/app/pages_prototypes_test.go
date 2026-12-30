package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/gallery"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

// typingProto is a text field that shows its text, tick count and focus.
type typingProto struct {
	name  string
	kind  proto.Kind
	buf   *textedit.Buffer
	ticks int
}

func (c *typingProto) Title() string       { return c.name }
func (c *typingProto) Blurb() string       { return "Type into " + c.name + "." }
func (c *typingProto) Kind() proto.Kind    { return c.kind }
func (c *typingProto) Hints() []proto.Hint { return []proto.Hint{{Key: "type", Label: "edit text"}} }
func (c *typingProto) Tick(time.Time) bool { c.ticks++; return true }

func (c *typingProto) Handle(k keymap.Key) bool {
	switch {
	case k.Name == "ctrl+x":
		panic("boom")
	case k.Name == "enter":
		c.buf.InsertText("<enter>")
		return true
	}
	return c.buf.HandleReadline(k)
}

func (c *typingProto) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	s.DrawText(r.X, r.Y, r.W, fmt.Sprintf("text=%s; ticks=%d live=%v", c.buf.String(), c.ticks, live), pal.Text, pal.Bg, 0)
}

func fakePrototypes() []proto.Set {
	component := func(name string, kind proto.Kind) func() proto.Component {
		return func() proto.Component { return &typingProto{name: name, kind: kind, buf: textedit.New("")} }
	}
	set := func(model, skill int, title string, build ...func() proto.Component) proto.Set {
		m, s := proto.Models()[model], proto.Skills()[skill]
		return proto.Set{ModelID: m.ID, ModelLabel: m.Label, SkillID: s.ID, SkillLabel: s.Label, Title: title, Thesis: "Thesis of " + title, New: build}
	}
	return []proto.Set{
		// Deliberately out of kind order.
		set(0, 0, "Alpha", component("Alpha Form", proto.KindForm), component("Alpha Page", proto.KindPage)),
		set(0, 1, "Beta", component("Beta List", proto.KindList)),
		set(1, 1, "Gamma", component("Gamma List", proto.KindList)),
	}
}

func newPrototypesUI(t *testing.T) *uiHarness {
	h := newUI(t)
	h.a = New(Options{Store: h.st, Catalog: h.a.catalog, Mux: h.a.mux, Pipeline: h.a.pipeline, Dispatcher: h.a.dispatcher, Prototypes: fakePrototypes})
	h.a.SetSize(uiW, uiH)
	h.press("g", "m")
	return h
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

func TestPrototypesPageIsReachedLikeTheOthers(t *testing.T) {
	for _, keys := range [][]string{{"g", "9"}, {"alt+9"}, {"g", "m"}, {"g", "8", "]"}} {
		h := newUI(t)
		h.press(keys...)
		if h.a.ui.page != pagePrototypes {
			t.Errorf("%v opened %s", keys, h.a.ui.page)
		}
	}
}

func TestPrototypeTabsAndPicking(t *testing.T) {
	h := newPrototypesUI(t)
	tabsAtTop(t, h.a)
	h.wantScreen("Prototypes", "Alpha", "Thesis of Alpha", "FORM", "Alpha Form", "Type into Alpha Page.", "BROWSE")
	h.press("j")
	h.wantScreen("Type into Alpha Form.")
	h.press("l")
	h.wantScreen("Type into Beta List.")
	h.press("L")
	h.wantScreen("Type into Gamma List.")
	h.press("h")
	h.wantScreen("Not built yet")
	h.press("enter")
	if h.a.prototypeLive() {
		t.Error("an empty tab went live")
	}
	h.press("H")
	h.wantScreen("Type into Alpha Form.")
	h.press("/")
	h.text("page")
	h.press("enter")
	h.wantScreen("Type into Alpha Page.")
}

func TestPrototypeLiveModeOwnsTheKeyboard(t *testing.T) {
	h := newPrototypesUI(t)
	h.press("2", "g") // A pending count and chord must not leak into live mode.
	h.press("esc", "enter")
	h.wantScreen("● LIVE", "LIVE (ctrl+g)", "live=true")
	h.text("qj[]9 0:?HL/")
	h.wantScreen("text=qj[]9 0:?HL/;")
	h.press("esc")
	h.wantScreen("BROWSE", "live=false", "text=qj[]9 0:?HL/;")

	h.press("enter", "!", "ctrl+g")
	h.wantScreen("BROWSE", "text=qj[]9 0:?HL/!;")

	h.press("l", "h")
	h.wantScreen("text=qj[]9 0:?HL/!;")
	h.press("r")
	h.wantScreen("text=;")
}

func TestPrototypePasteDoesNotSubmit(t *testing.T) {
	h := newPrototypesUI(t)
	h.press("enter", "paste_start", "a", "enter", "b", "paste_end", "enter")
	h.wantScreen("text=a b<enter>;")
}

func TestPrototypeCrashIsContained(t *testing.T) {
	h := newPrototypesUI(t)
	h.press("enter", "ctrl+x")
	h.wantScreen("This component crashed", "boom", "BROWSE")
	h.press("r", "enter", "a")
	h.wantScreen("text=a;")
}

func TestPrototypeFullStageHidesTheSides(t *testing.T) {
	h := newPrototypesUI(t)
	h.wantScreen("INSPECTOR", "FORM")
	h.press("f")
	scr := h.screen()
	if strings.Contains(scr, "INSPECTOR") || strings.Contains(scr, "FORM") {
		t.Errorf("full stage still shows the sides:\n%s", scr)
	}
	h.wantScreen("Type into Alpha Page.")
}

func TestPrototypesTickOnlyWhileShown(t *testing.T) {
	h := newPrototypesUI(t)
	now := time.Now()
	if !h.a.tickPrototypes(now) || h.a.tickPrototypes(now.Add(time.Millisecond)) {
		t.Error("want one tick, then none until the next interval")
	}
	h.wantScreen("ticks=1")
	h.press("g", "1")
	if h.a.tickPrototypes(now.Add(time.Second)) {
		t.Error("ticked on another page")
	}
}

func TestPrototypeActionsWorkWithoutKeys(t *testing.T) {
	h := newPrototypesUI(t)
	run := func(id string, args map[string]any) error {
		_, err := h.a.dispatcher.Execute(context.Background(), id, args)
		return err
	}
	h.press("g", "1")
	if run("ui.prototype.live", nil) == nil {
		t.Error("live must be refused off the page")
	}
	if err := run("ui.prototype.show", map[string]any{"model": "astra", "skill": "tui-design-gfargo", "component": "list"}); err != nil {
		t.Fatal(err)
	}
	if err := run("ui.prototype.live", nil); err != nil {
		t.Fatal(err)
	}
	h.wantScreen("Type into Gamma List.", "● LIVE")
	if run("ui.prototype.show", map[string]any{"component": "form"}) == nil {
		t.Error("a missing component must be an error")
	}

	spec, _ := catalog.NewDefault().Get("ui.prototype.show")
	var models, skills, kinds []string
	for _, m := range proto.Models() {
		models = append(models, m.ID)
	}
	for _, s := range proto.Skills() {
		skills = append(skills, s.ID)
	}
	for _, k := range proto.Kinds() {
		kinds = append(kinds, string(k))
	}
	for i, want := range [][]string{models, skills, kinds} {
		if !slices.Equal(spec.Params[i].Enum, want) {
			t.Errorf("%s enum = %v, want %v", spec.Params[i].Name, spec.Params[i].Enum, want)
		}
	}
}

func TestPrototypeKeysYieldToTheTasksDrawer(t *testing.T) {
	h := newPrototypesUI(t)
	h.press("T", "j", "l")
	if !h.a.ui.tasksModalOpen() {
		t.Fatalf("expected Tasks modal to remain open and trap focus on l")
	}
	h.press("esc")
	h.wantScreen("Type into Alpha Page.")
	h.press("j")
	h.wantScreen("Type into Alpha Form.")
}

func TestPrototypesPageAtEverySize(t *testing.T) {
	h := newPrototypesUI(t)
	tabsAtTop(t, h.a)
	h.a.prototypes = newPrototypesPage(append(fakePrototypes(), gallery.All()...))
	for _, sz := range [][2]int{{200, 60}, {120, 36}, {80, 24}, {60, 20}, {50, 16}, {30, 10}, {20, 6}, {8, 4}} {
		h.resize(sz[0], sz[1])
		for _, keys := range [][]string{{}, {"enter"}, {"ctrl+g", "f"}, {"f", "h"}, {"l"}} {
			h.press(keys...)
			h.screen()
		}
	}
	h.resize(80, 24)
	h.wantScreen("Alpha Page", "text=", "Prototypes")
	h.resize(50, 16)
	h.wantScreen("Alpha Page", "text=", "1/2")
}

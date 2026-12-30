package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// sizedMux keeps the size that each program was given last.
type sizedMux struct {
	*hubMux
	cols map[string]int
}

func (m *sizedMux) Resize(id string, cols, _ int) error {
	m.cols[id] = cols
	return nil
}

type zoomUI struct {
	*pageTabsUI
	sized *sizedMux
}

func newZoomUI(t *testing.T, w int) *zoomUI {
	u := newSideTabsUI(t, w, 40)
	u.set("setting", domain.NestedPaneNavSetting, "value", false)
	u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	sized := &sizedMux{hubMux: u.mux, cols: map[string]int{}}
	u.a.mux = sized
	u.task("t-1", "Tidy", "doing")
	for _, id := range []string{"p-1", "p-2"} {
		u.mux.add(id, id, "t-1", "running")
		u.add("pane", id, map[string]any{"title": id, "harness": "shell", "runStatus": "running"})
	}
	u.a.ui.inspectorOpen = false
	return &zoomUI{pageTabsUI: u, sized: sized}
}

// wantPane checks where the terminal is, and that its program has that width.
func (u *zoomUI) wantPane(left int) {
	u.t.Helper()
	u.screen()
	r := findHitZone(u.t, u.a, "term", "term", "p-1", -1).Rect
	if r.X < left || r.X > left+3 || r.X+r.W < u.w-4 || r.X+r.W > u.w {
		u.t.Fatalf("the pane is at %+v, want it from %d to %d:\n%s", r, left, u.w, u.screen())
	}
	if got := u.sized.cols["p-1"]; got != r.W {
		u.t.Fatalf("the program has %d columns and is drawn with %d", got, r.W)
	}
}

func TestZoomKeepsTheListOfPages(t *testing.T) {
	for _, tc := range []struct{ w, list int }{{180, 22}, {132, foldedTabs}, {90, 0}} {
		u := newZoomUI(t, tc.w)
		u.press("g", "4", "z")
		if !u.a.agentsZoomed() {
			t.Fatalf("z does not zoom:\n%s", u.screen())
		}
		u.wantWidth(tc.list)
		u.wantPane(tc.list)

		// Attached it stays so, and the keys go to the program.
		u.press("i")
		u.a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g', Raw: []byte("g")})
		if u.a.ui.majorMode != "terminal" || len(u.mux.written) == 0 {
			t.Fatalf("not attached: %q", u.a.ui.majorMode)
		}
		u.wantPane(tc.list)
		u.press("ctrl+a", "d")

		// The old way, and the tabs at the top.
		u.set("setting", domain.ZoomCoversSetting, "value", domain.ZoomCoversWindow)
		u.wantWidth(0)
		u.wantPane(0)
		u.set("setting", domain.ZoomCoversSetting, "value", domain.ZoomCoversPage)
		tabsAtTop(t, u.a)
		u.wantPane(0)
		u.want("[4] Agents")
	}
}

func TestListOfPagesWorksWhileZoomed(t *testing.T) {
	u := newZoomUI(t, 180)
	u.press("g", "4", "z", "g", "|")
	u.wantWidth(foldedTabs)
	u.wantPane(foldedTabs)
	u.press("g", "|")
	u.wantPane(22)

	u.press("g", "\\", "j")
	if !u.a.sideTabsFocused() {
		t.Fatal("the list has no keys")
	}
	u.press("esc")
	u.screen()
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "tab", string(pageFocus), -1))
	if !u.a.ui.onPage(pageFocus) {
		t.Fatalf("a click in the list opened %q", u.a.ui.currentPage())
	}
}

func TestZoomedCardAndPrototypeKeepTheListOfPages(t *testing.T) {
	u := newZoomUI(t, 180)
	rec, err := u.st.Get(context.Background(), domain.Ref{Kind: "pane", ID: "p-1"})
	if err != nil {
		t.Fatal(err)
	}
	all := render.Rect{Y: 1, W: 180, H: 38}
	u.press("g", "3")
	u.a.openModal(overlayCard, page.Show{Record: rec})
	u.press("z")
	if !u.a.cardModalZoomed() {
		t.Fatal("z does not zoom the card")
	}
	u.wantSide(22, "1 Focus", "2 Panes", "5 Tasks", "9 Decisions")
	if got, want := u.a.cardModalBox(all), (render.Rect{X: 23, Y: 1, W: 156, H: 38}); got != want {
		t.Fatalf("the card is at %+v, want %+v", got, want)
	}
	if got := u.a.copyCardModalBox(all); got != u.a.cardModalBox(all) {
		t.Fatalf("copying moves the card to %+v", got)
	}
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "tab", string(pageTasks), -1))
	if !u.a.ui.onPage(pageTasks) || u.a.ui.overlay != overlayNone {
		t.Fatalf("a click in the list: %q, %q", u.a.ui.currentPage(), u.a.ui.overlay)
	}

	u.press("g", "m", "f")
	if !u.a.prototypeFullStage() {
		t.Fatalf("f does not fill the page:\n%s", u.screen())
	}
	u.wantWidth(22)
	u.set("setting", domain.ZoomCoversSetting, "value", domain.ZoomCoversWindow)
	u.wantWidth(0)
	if strings.Contains(u.side(22), "5 Tasks") {
		t.Fatalf("the list is still there:\n%s", u.screen())
	}
}

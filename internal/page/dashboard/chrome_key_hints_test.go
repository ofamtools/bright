package dashboard

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/render"
)

type keyViewSnap struct {
	page.Snapshot
	flags    map[string]bool
	keys     map[string]string
	modeKeys map[string]string
}

func (keyViewSnap) Now() time.Time { return time.Unix(1000, 0) }
func (s keyViewSnap) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return fallback
}
func (keyViewSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }
func (s keyViewSnap) KeyFor(action string) string      { return s.keys[action] }
func (s keyViewSnap) KeyForMode(action, mode string) string {
	return s.modeKeys[mode+":"+action]
}
func (keyViewSnap) PageKey(string) string { return "" }
func (keyViewSnap) MuxLeader() string     { return "ctrl+a" }

func pagedTwoCardBoard() *board.Board {
	return &board.Board{
		Sections: []board.Section{
			{
				ID: board.Agents, Title: "Agent tasks", Tone: "teal", Filter: board.All, Add: "+ New agent",
				Page: 0, Pages: 3, Total: 12,
				Filters: []board.Filter{{ID: board.All, Label: "All", Count: 12}},
				Rows: []board.Row{
					{Record: domain.Record{Kind: "turn", ID: "trn-1"}, Title: "Alpha agent row", Status: "running", Tone: "amber", Glyph: "●", Share: -1},
					{Record: domain.Record{Kind: "turn", ID: "trn-2"}, Title: "Beta agent row", Status: "idle", Tone: "slate", Glyph: "○", Share: -1},
				},
			},
			{
				ID: board.Tasks, Title: "Tasks", Tone: "emerald", Filter: board.All, Add: "+ Add a task",
				Page: 0, Pages: 2, Total: 8,
				Filters: []board.Filter{{ID: board.All, Label: "All", Count: 8}},
				Rows: []board.Row{
					{Record: domain.Record{Kind: "task", ID: "tsk-1"}, Title: "First checklist task", Status: "todo", Tone: "emerald", Glyph: "○", Share: -1},
					{Record: domain.Record{Kind: "task", ID: "tsk-2"}, Title: "Second checklist task", Status: "todo", Tone: "emerald", Glyph: "○", Share: -1},
				},
			},
		},
	}
}

func cellRegionText(scr *render.Screen, x0, x1, y int) string {
	var b strings.Builder
	for x := x0; x < x1; x++ {
		b.WriteRune(max(' ', scr.CellAt(x, y).Rune))
	}
	return b.String()
}

func TestDashboardContainerAndHeaderKeyHints(t *testing.T) {
	const w, h = 160, 40

	drawWith := func(snap keyViewSnap) (*Page, *render.Screen, render.Palette) {
		p := newPage()
		p.view.W, p.view.H, p.view.Hidden = w, h, true
		p.view.Section = board.Agents
		p.view.Board = pagedTwoCardBoard()
		p.view = p.view.Arranged()
		scr, pal := render.NewScreen(w, h), render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, snap)
		return p, scr, pal
	}

	snap := keyViewSnap{
		flags: map[string]bool{domain.ChromeKeyHintsSetting: true},
		keys:  map[string]string{"ui.search.open": "/"},
		modeKeys: map[string]string{
			sheet.Mode + ":ui.dashboard.quick_add":        "+",
			sheet.Mode + ":ui.dashboard.prev_page":        "-",
			sheet.Mode + ":ui.dashboard.next_page":        "=",
			sheet.Mode + ":ui.dashboard.toggle_noise":     "~",
			sheet.Mode + ":ui.dashboard.toggle_inspector": "|",
		},
	}

	p, scr, pal := drawWith(snap)

	// 1. Dashboard top header chrome shows live keycaps on noise, inspector, and search pills.
	header := cellRegionText(scr, 0, w, 0)
	for _, want := range []string{" ~ ", " | ", " Search ", " / "} {
		if !strings.Contains(header, want) {
			t.Errorf("dashboard header missing live keycap %q:\n%s", want, header)
		}
	}
	if !findHits(scr, w, h, sheet.ZoneDo)["search"] {
		t.Errorf("expected clickable search pill hit zone in dashboard header")
	}
	if effs := p.Do(page.Click{Kind: sheet.ZoneDo, ID: "search"}, snap); len(effs) != 1 {
		t.Fatalf("clicking search pill returned %+v, want 1 Bound effect", effs)
	} else if b, ok := effs[0].(page.Bound); !ok || b.Action != "ui.search.open" {
		t.Fatalf("clicking search pill returned %#v, want page.Bound{Action: ui.search.open}", effs[0])
	}

	// 2. Focused card (Agents) header & pager show live keycaps; unfocused card (Tasks) stays calm.
	focusedCard := p.view.Cards[0]
	unfocusedCard := p.view.Cards[1]
	focHeaderY := sheet.HeaderRows + focusedCard.Y + 1
	focPagerY := sheet.HeaderRows + focusedCard.Y + focusedCard.H - 2
	unfocHeaderY := sheet.HeaderRows + unfocusedCard.Y + 1
	unfocPagerY := sheet.HeaderRows + unfocusedCard.Y + unfocusedCard.H - 2

	focHeader := cellRegionText(scr, focusedCard.X, focusedCard.X+focusedCard.W, focHeaderY)
	if !strings.Contains(focHeader, "+ New agent  + ") {
		t.Errorf("focused card header missing live add keycap:\n%q", focHeader)
	}
	focPager := cellRegionText(scr, focusedCard.X, focusedCard.X+focusedCard.W, focPagerY)
	if !strings.Contains(focPager, "‹ Prev  - ") || !strings.Contains(focPager, "Next ›  = ") {
		t.Errorf("focused card pager missing live prev/next keycaps:\n%q", focPager)
	}

	// Verify keycap cells on focused card header & pager never use pal.Focus.
	addCapX := focusedCard.X + strings.Index(focHeader, "+ New agent  + ") + len("+ New agent  ")
	if c := scr.CellAt(addCapX, focHeaderY); c.FG == pal.Focus || c.BG == pal.Focus {
		t.Errorf("focused card add keycap used pal.Focus: %+v", c)
	}
	nextCapX := focusedCard.X + strings.Index(focPager, "Next ›  = ") + len("Next › ")
	if c := scr.CellAt(nextCapX, focPagerY); c.FG == pal.Focus || c.BG == pal.Focus {
		t.Errorf("focused card pager keycap used pal.Focus: %+v", c)
	}

	unfocHeader := cellRegionText(scr, unfocusedCard.X, unfocusedCard.X+unfocusedCard.W, unfocHeaderY)
	if strings.Contains(unfocHeader, "+ Add a task  + ") {
		t.Errorf("unfocused card header must NOT show add keycap:\n%q", unfocHeader)
	}
	unfocPager := cellRegionText(scr, unfocusedCard.X, unfocusedCard.X+unfocusedCard.W, unfocPagerY)
	if strings.Contains(unfocPager, "‹ Prev  - ") || strings.Contains(unfocPager, "Next ›  = ") {
		t.Errorf("unfocused card pager must NOT show prev/next keycaps:\n%q", unfocPager)
	}

	// 3. Individual list rows NEVER show container keycap pills.
	for i, span := range focusedCard.Rows {
		rowLine := cellRegionText(scr, focusedCard.X, focusedCard.X+focusedCard.W, sheet.HeaderRows+focusedCard.Y+span.Y)
		for _, forbidden := range []string{" + ", " - ", " = "} {
			if strings.Contains(rowLine, forbidden) {
				t.Errorf("focused card row %d must NOT contain keycap %q:\n%q", i, forbidden, rowLine)
			}
		}
	}

	// 4. Custom rebinds update every keycap dynamically (zero hardcoded keys).
	rebound := keyViewSnap{
		flags: map[string]bool{domain.ChromeKeyHintsSetting: true},
		keys:  map[string]string{"ui.search.open": "ctrl+f"},
		modeKeys: map[string]string{
			sheet.Mode + ":ui.dashboard.quick_add":        "A",
			sheet.Mode + ":ui.dashboard.prev_page":        "[",
			sheet.Mode + ":ui.dashboard.next_page":        "]",
			sheet.Mode + ":ui.dashboard.toggle_noise":     "N",
			sheet.Mode + ":ui.dashboard.toggle_inspector": "I",
		},
	}
	pReb, scrReb, _ := drawWith(rebound)
	rebHeader := cellRegionText(scrReb, 0, w, 0)
	for _, want := range []string{" N ", " I ", " ^f "} {
		if !strings.Contains(rebHeader, want) {
			t.Errorf("rebound dashboard header missing %q:\n%s", want, rebHeader)
		}
	}
	rebCard := pReb.view.Cards[0]
	rebCardHeader := cellRegionText(scrReb, rebCard.X, rebCard.X+rebCard.W, sheet.HeaderRows+rebCard.Y+1)
	if !strings.Contains(rebCardHeader, "+ New agent  A ") {
		t.Errorf("rebound card header missing live keycap 'A':\n%q", rebCardHeader)
	}
	rebCardPager := cellRegionText(scrReb, rebCard.X, rebCard.X+rebCard.W, sheet.HeaderRows+rebCard.Y+rebCard.H-2)
	if !strings.Contains(rebCardPager, "‹ Prev  [ ") || !strings.Contains(rebCardPager, "Next ›  ] ") {
		t.Errorf("rebound card pager missing live keycaps '[' and ']':\n%q", rebCardPager)
	}

	// 5. Opt-out ui.chrome_key_hints=false hides header and container keycap hints cleanly.
	off := snap
	off.flags = map[string]bool{domain.ChromeKeyHintsSetting: false}
	pOff, scrOff, _ := drawWith(off)
	offHeader := cellRegionText(scrOff, 0, w, 0)
	for _, hidden := range []string{" ~ ", " | ", " Search ", " / "} {
		if strings.Contains(offHeader, hidden) {
			t.Errorf("ui.chrome_key_hints=false must hide %q from dashboard header:\n%s", hidden, offHeader)
		}
	}
	offCard := pOff.view.Cards[0]
	offCardHeader := cellRegionText(scrOff, offCard.X, offCard.X+offCard.W, sheet.HeaderRows+offCard.Y+1)
	if strings.Contains(offCardHeader, "+ New agent  + ") {
		t.Errorf("ui.chrome_key_hints=false must hide card add keycap:\n%q", offCardHeader)
	}
	offCardPager := cellRegionText(scrOff, offCard.X, offCard.X+offCard.W, sheet.HeaderRows+offCard.Y+offCard.H-2)
	if strings.Contains(offCardPager, "‹ Prev  - ") || strings.Contains(offCardPager, "Next ›  = ") {
		t.Errorf("ui.chrome_key_hints=false must hide card pager keycaps:\n%q", offCardPager)
	}
}

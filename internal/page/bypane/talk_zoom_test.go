package bypane

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func drawWithScreen(p *Page, d *data, w, h int) (string, *render.Screen) {
	p.Do(page.Settle{W: w, H: h}, d)
	scr := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, d)
	var b strings.Builder
	for y := range h {
		for x := range w {
			if c := scr.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String(), scr
}

func findHitKind(scr *render.Screen, w, h int, kind string) (render.HitZone, bool) {
	for y := range h {
		for x := range w {
			if hit, ok := scr.HitAt(x, y); ok && hit.Kind == kind {
				return hit, true
			}
		}
	}
	return render.HitZone{}, false
}

func TestConvoZoomShortPhoneViewportNestedMode(t *testing.T) {
	d := talkShop()
	p := open(d, 54, 18)

	// On a 54x18 phone viewport with Work + Badges + Docs + Topics, Conversation cannot fit.
	scr, screen := drawWithScreen(p, d, 54, 18)
	f := p.Facts(d)
	if f.Extra["talkHidden"] != "true" || f.Guards["talkHidden"] != "true" {
		t.Fatalf("expected talkHidden=true on 54x18 phone viewport, got extra=%v guards=%v\n%s", f.Extra, f.Guards, scr)
	}
	if f.Extra["talkZoom"] != "" {
		t.Fatalf("expected talkZoom inactive initially, got %v", f.Extra)
	}
	if !strings.Contains(scr, "⤢ Convo (4)") {
		t.Fatalf("expected clickable hidden-conversation pill on phone viewport:\n%s", scr)
	}
	hit, ok := findHitKind(screen, 54, 18, "talk_zoom")
	if !ok {
		t.Fatalf("expected talk_zoom hit zone on phone viewport:\n%s", scr)
	}

	// Clicking the talk_zoom pill zooms straight into the Conversation.
	p.Do(page.Click{Kind: hit.Kind, ID: hit.ID}, d)
	scrZoom, screenZoom := drawWithScreen(p, d, 54, 18)
	f = p.Facts(d)
	if f.Extra["talkZoom"] != "true" || f.Guards["talkZoom"] != "true" || f.Extra["talkHidden"] != "" {
		t.Fatalf("expected talkZoom=true and talkHidden cleared after click, got extra=%v guards=%v", f.Extra, f.Guards)
	}
	if f.Extra["side"] != sideContent || f.Extra["stop"] != stopTalk {
		t.Fatalf("expected focus on content/talk when zoomed, got extra=%v", f.Extra)
	}
	if !strings.Contains(scrZoom, "CONVERSATION") || !strings.Contains(scrZoom, "← Zoom out") {
		t.Fatalf("expected CONVERSATION heading and Zoom out pill when zoomed:\n%s", scrZoom)
	}
	if !strings.Contains(scrZoom, "The button is bigger.") {
		t.Fatalf("expected conversation body lines visible when zoomed:\n%s", scrZoom)
	}
	if strings.Contains(scrZoom, "WORKING ON") {
		t.Fatalf("expected WORKING ON hidden while zoomed in:\n%s", scrZoom)
	}
	outHit, ok := findHitKind(screenZoom, 54, 18, "talk_zoom")
	if !ok {
		t.Fatalf("expected clickable talk_zoom hit zone on Zoom out pill:\n%s", scrZoom)
	}

	// Step to older turn while zoomed in, then zoom back out via clicking Zoom out pill.
	press(p, d, "h")
	scrOlder, _ := drawWithScreen(p, d, 54, 18)
	if !strings.Contains(scrOlder, "May guests pay?") {
		t.Fatalf("expected h to step to older turn while zoomed in:\n%s", scrOlder)
	}
	// Step back to the long turn-1 and scroll inside zoomed view without leaving talkZoom.
	press(p, d, "h", "h")
	beforeScroll := p.read.Scroll()
	p.Do(page.Command{Name: "scroll", N: 1}, d)
	p.Do(page.Settle{W: 54, H: 18}, d)
	if p.read.Scroll() <= beforeScroll || p.Facts(d).Extra["talkZoom"] != "true" {
		t.Fatalf("expected scroll inside zoomed conversation, before=%d after=%d extra=%v", beforeScroll, p.read.Scroll(), p.Facts(d).Extra)
	}
	// Pressing k at scroll=0 stays in talkZoom (does not escape to hidden sections or tabbar).
	p.read.ScrollBy(-p.read.Scroll())
	press(p, d, "k")
	if f := p.Facts(d); f.Extra["talkZoom"] != "true" || f.Extra["side"] != sideContent || f.Extra["stop"] != stopTalk {
		t.Fatalf("k at top of zoomed conversation should keep focus in zoomed talk, got %v", f.Extra)
	}

	p.Do(page.Click{Kind: outHit.Kind, ID: outHit.ID}, d)
	scrOut, _ := drawWithScreen(p, d, 54, 18)
	f = p.Facts(d)
	if f.Extra["talkZoom"] != "" || f.Extra["talkHidden"] != "true" {
		t.Fatalf("expected zoom out to restore Overview and talkHidden, got extra=%v", f.Extra)
	}
	if !strings.Contains(scrOut, "WORKING ON") || !strings.Contains(scrOut, "⤢ Convo (4)") {
		t.Fatalf("expected Overview and hidden-convo pill restored after zoom out:\n%s", scrOut)
	}

	// Zoom in via TalkZoom() command, then esc zooms out first (staying on Overview stage).
	p.Do(TalkZoom(), d)
	p.Do(page.Settle{W: 54, H: 18}, d)
	if p.Facts(d).Extra["talkZoom"] != "true" {
		t.Fatalf("TalkZoom() should enable talkZoom, got %v", p.Facts(d).Extra)
	}
	p.Do(page.Command{Name: "esc"}, d)
	p.Do(page.Settle{W: 54, H: 18}, d)
	f = p.Facts(d)
	if f.Extra["talkZoom"] != "" || f.Extra["side"] != sideContent {
		t.Fatalf("esc should zoom out first and keep focus on Overview stage, got extra=%v", f.Extra)
	}
}

func TestConvoZoomClassicModeTallViewportAndOptOut(t *testing.T) {
	d := talkShop()
	d.disable(domain.NestedPaneNavSetting)

	// Classic mode short two-column viewport (80x18): conversation hidden, pill visible at top of Work.
	p := open(d, 80, 18)
	scrShort, screenShort := drawWithScreen(p, d, 80, 18)
	if p.Facts(d).Extra["talkHidden"] != "true" {
		t.Fatalf("classic 80x18 should report talkHidden=true, got %v\n%s", p.Facts(d).Extra, scrShort)
	}
	hit, ok := findHitKind(screenShort, 80, 18, "talk_zoom")
	if !ok {
		t.Fatalf("classic 80x18 should expose talk_zoom hit zone:\n%s", scrShort)
	}
	p.Do(page.Click{Kind: hit.Kind, ID: hit.ID}, d)
	scrZoom, _ := drawWithScreen(p, d, 80, 18)
	if p.Facts(d).Extra["talkZoom"] != "true" || !strings.Contains(scrZoom, "← Zoom out") || !strings.Contains(scrZoom, "The button is bigger.") {
		t.Fatalf("classic mode zoom in failed:\n%s", scrZoom)
	}
	// esc in classic mode zooms out first and leaves focus on content.
	p.Do(page.Command{Name: "esc"}, d)
	p.Do(page.Settle{W: 80, H: 18}, d)
	if f := p.Facts(d); f.Extra["talkZoom"] != "" || f.Extra["side"] != sideContent {
		t.Fatalf("classic mode esc should zoom out and stay on content, got %v", f.Extra)
	}

	// Tall desktop viewport (132x40): conversation IS visible, subtle "⤢ Zoom" pill appears on CONVERSATION heading.
	scrTall, screenTall := drawWithScreen(p, d, 132, 40)
	if p.Facts(d).Extra["talkHidden"] != "" {
		t.Fatalf("tall 132x40 should not report talkHidden, got %v", p.Facts(d).Extra)
	}
	if !strings.Contains(scrTall, "⤢ Zoom") {
		t.Fatalf("tall 132x40 should render subtle Zoom pill on CONVERSATION heading:\n%s", scrTall)
	}
	tallHit, ok := findHitKind(screenTall, 132, 40, "talk_zoom")
	if !ok {
		t.Fatalf("tall 132x40 should expose talk_zoom hit zone:\n%s", scrTall)
	}
	p.Do(page.Click{Kind: tallHit.Kind, ID: tallHit.ID}, d)
	scrTallZoom, _ := drawWithScreen(p, d, 132, 40)
	if p.Facts(d).Extra["talkZoom"] != "true" || !strings.Contains(scrTallZoom, "← Zoom out") || strings.Contains(scrTallZoom, "WORKING ON") {
		t.Fatalf("clicking Zoom pill on tall viewport should zoom conversation:\n%s", scrTallZoom)
	}

	// Keep/Resume preserves talkZoom.
	raw, err := json.Marshal(p.Keep(d))
	if err != nil {
		t.Fatal(err)
	}
	p2 := Spec().New().(*Page)
	p2.Resume(raw, d)
	p2.Do(page.Settle{W: 132, H: 40}, d)
	if p2.Facts(d).Extra["talkZoom"] != "true" {
		t.Fatalf("Resume should preserve talkZoom, got %v", p2.Facts(d).Extra)
	}

	// Opt-out setting disables talkZoom, clears active zoom, and hides pills.
	d.disable(domain.ByPaneConvoZoomSetting)
	scrOff, screenOff := drawWithScreen(p, d, 80, 18)
	if f := p.Facts(d); f.Extra["talkZoom"] != "" || f.Extra["talkHidden"] != "" {
		t.Fatalf("opt-out should clear talkZoom and talkHidden, got %v", f.Extra)
	}
	if _, ok := findHitKind(screenOff, 80, 18, "talk_zoom"); ok {
		t.Fatalf("opt-out should hide talk_zoom pill:\n%s", scrOff)
	}
	if effs := p.Do(TalkZoom(), d); len(effs) == 0 || p.Facts(d).Extra["talkZoom"] != "" {
		t.Fatalf("TalkZoom() should remain disabled when setting is off, effs=%+v", effs)
	}
}

func TestConvoZoomClearsDrawerZoomAndClearsOnTurnlessPane(t *testing.T) {
	d := talkShop()
	d.add("pane", "pane-shell", time.Minute, map[string]any{"title": "zsh", "harness": "zsh", "runStatus": "idle"})
	d.live = append(d.live, domain.Record{Kind: "pane", ID: "pane-shell", UpdatedAt: noon, Props: map[string]any{"title": "zsh", "harness": "zsh", "runStatus": "idle"}})
	d.epoch++

	p := open(d, 100, 26)
	p.Do(ToggleDrawer(), d)
	p.Do(Zoom(), d)
	if p.Facts(d).Extra["drawerZoom"] != "true" {
		t.Fatalf("expected drawerZoom active before TalkZoom")
	}
	// Zooming conversation clears drawerZoom so conversation is visible.
	p.Do(TalkZoom(), d)
	scr, _ := drawWithScreen(p, d, 100, 26)
	if f := p.Facts(d); f.Extra["talkZoom"] != "true" || f.Extra["drawerZoom"] != "" {
		t.Fatalf("TalkZoom should clear drawerZoom and activate talkZoom, got %v", f.Extra)
	}
	if !strings.Contains(scr, "CONVERSATION") || !strings.Contains(scr, "← Zoom out") {
		t.Fatalf("expected zoomed conversation visible after clearing drawerZoom:\n%s", scr)
	}

	// Switching to a pane with no turns / pure shell Live tab clears talkZoom.
	nav := p.navList(d)
	shellIdx := nav.RowOfPane("pane-shell")
	if shellIdx < 0 {
		t.Fatalf("expected pane-shell in navList")
	}
	p.selectNavIndex(shellIdx, nav, d)
	p.Do(page.Settle{W: 100, H: 26}, d)
	if p.Facts(d).Extra["talkZoom"] != "" {
		t.Fatalf("switching to turnless shell pane should clear talkZoom, got %v", p.Facts(d).Extra)
	}
}

package app

import (
	"fmt"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/indicators"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

const (
	overlayIndicators overlayKind = "indicators"

	indicatorsNoRows = "esc / q close"
)

func indicatorsLitHint() string {
	return page.JoinHints(page.Hint("clear", "c"), page.Hint("keep lit & browse", "esc"))
}

func indicatorsFooter(s page.Snapshot) string {
	return page.JoinHints(
		page.Hint("move", page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")),
		page.Hint("highlight owners", "space", "h", "enter"),
		page.Hint("clear", "c"),
		page.Hint("close", "esc"),
	)
}

// indicatorsHighlight is what to highlight on the screen below. Without a key it is nothing.
type indicatorsHighlight struct {
	Key, Label string
	Count      int
}

// indicatorsModalPage keeps the signs of the captured frame. The host has the cursor and draws.
type indicatorsModalPage struct {
	host   *declarative.Host
	screen *render.Screen
	groups []render.IndicatorGroup
}

func indicatorsModalSpec(scr *render.Screen) page.Spec {
	var keys []page.Key
	for _, k := range [][2]string{{"space", "toggle"}, {"enter", "toggle"}, {"h", "toggle"}, {"c", "clear"}, {"esc", "close"}, {"q", "close"}} {
		keys = append(keys, page.Key{Name: k[0], Mode: "normal", Intent: page.Command{Name: k[1]}})
	}
	return page.Spec{New: func() page.Page { return newIndicatorsModalPage(scr) }, Keys: keys}
}

func newIndicatorsModalPage(scr *render.Screen) *indicatorsModalPage {
	p := &indicatorsModalPage{screen: scr}
	p.host = declarative.New(declarative.Spec{
		View: indicators.View(), Arrange: presenter.NewList, MinW: 16, MinH: 8, Chrome: 6,
		Margin: true, Stays: true, Scope: "modal", Read: p.read, Do: p.do,
	})
	return p
}

func (p *indicatorsModalPage) read(s page.Snapshot) declarative.Reading {
	if live := p.screen.AggregateCapturedIndicators(); len(live) > 0 {
		p.groups = live
	}
	return declarative.Reading{Lines: indicators.Lines(p.groups, p.screen.HighlightIndicatorKey()), Values: func() []value.Field { return p.values(s) }}
}

func (p *indicatorsModalPage) values(s page.Snapshot) []value.Field {
	at, ok := p.host.Current()
	footer := indicatorsFooter(s)
	if !ok {
		at, footer = -1, indicatorsNoRows
	}
	w, h := p.host.Size()
	return indicators.Values(indicators.Shown{
		Groups: p.groups, Lit: p.screen.HighlightIndicatorKey(), At: at, W: w, H: h, LitHint: indicatorsLitHint(), Footer: footer,
	})
}

func (p *indicatorsModalPage) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Cursor.HasViewport, f.Cursor.InHistory = f.Cursor.Size > 0, false
	return f
}

func (p *indicatorsModalPage) Do(in page.Intent, s page.Snapshot) []page.Effect {
	return p.host.Do(in, s)
}

// Draw pauses the capture, so that the signs in the help itself do not count.
func (p *indicatorsModalPage) Draw(c page.Canvas, s page.Snapshot) {
	c.Screen.SetIndicatorRecording(false)
	defer c.Screen.SetIndicatorRecording(true)
	p.host.Draw(c, s)
}

func (p *indicatorsModalPage) do(in page.Intent, _ page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Wheel: // the shell moves the cursor, and only what is past the last row is left to scroll
		return nil, in.Delta < 0 || p.host.At() < len(p.groups)-1
	case page.Column: // h comes as a step to the left
		if in.Step < 0 {
			return p.toggle(), true
		}
	case page.Command:
		switch in.Name {
		case "toggle", "open": // a double click opens
			return p.toggle(), true
		case "clear":
			return []page.Effect{page.Result{Value: indicatorsHighlight{}}}, true
		case "close":
			return []page.Effect{page.Close{}}, true
		}
	}
	return nil, false
}

func (p *indicatorsModalPage) toggle() []page.Effect {
	at, ok := p.host.Current()
	if !ok {
		return nil
	}
	g, to := p.groups[at], indicatorsHighlight{}
	if p.screen.HighlightIndicatorKey() != g.Spec.Key {
		to = indicatorsHighlight{Key: g.Spec.Key, Label: g.Spec.Label, Count: g.Count}
	}
	return []page.Effect{page.Result{Value: to}}
}

// indicatorsHelpEnabled checks the opt-out setting `ui.indicators_help` (default true).
func (u *uiState) indicatorsHelpEnabled() bool {
	return u.settingBool("ui.indicators_help", true)
}

// captureRenderedIndicators snapshots every indicator drawn on the current frame BEFORE
// overlays/modals draw so covered indicators are still counted and inspectable.
func (a *App) captureRenderedIndicators() {
	if a == nil || a.screen == nil {
		return
	}
	if !a.ui.indicatorsHelpEnabled() && a.screen.HighlightIndicatorKey() == "" {
		return
	}
	a.screen.CaptureIndicatorsInPlace()
}

// applyIndicatorHighlight paints the active non-Focus indicator highlight over every
// matching OwnerRect on screen before overlays draw.
func (a *App) applyIndicatorHighlight(pal render.Palette) {
	if a == nil || a.screen == nil {
		return
	}
	if key := a.screen.HighlightIndicatorKey(); key != "" {
		a.screen.HighlightIndicator(key, pal)
	}
}

// openIndicatorsModal opens the Rendered Indicators Help modal over the current screen.
func (a *App) openIndicatorsModal() (string, error) {
	if !a.ui.indicatorsHelpEnabled() {
		msg := "Indicators help disabled (setting ui.indicators_help=false)"
		a.ui.setStatus(msg, false)
		return msg, nil
	}
	if len(a.screen.CapturedIndicators()) == 0 {
		a.screen.CaptureIndicatorsInPlace()
	}
	a.openDialog(overlayIndicators, indicatorsModalSpec(a.screen), func(answer any) {
		to, _ := answer.(indicatorsHighlight)
		a.screen.SetHighlightIndicator(to.Key)
		if to.Key == "" {
			a.ui.setStatus("Cleared indicator highlight", false)
			return
		}
		a.ui.setStatus(page.JoinHints(
			fmt.Sprintf("Highlighting %s (×%d on screen)", to.Label, to.Count),
			page.Hint("clear", "c"),
			page.Hint("browse", "esc"),
		), false)
	})
	return "Opened rendered indicators help", nil
}

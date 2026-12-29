package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type pagetonFeedback struct {
	stateIdx      int // 0=syncing (progress), 1=loading (spinner), 2=empty, 3=error
	progress      int // 0..24 docs
	tick          int
	reducedMotion bool
	toastText     string
	toastWarn     bool
	toastTTL      int
	lastTick      time.Time
}

func newPagetonFeedback() proto.Component {
	return &pagetonFeedback{
		stateIdx:  0,
		progress:  16,
		toastText: "✓ Saved terminal-bidi-spec.md",
		toastTTL:  12,
	}
}

func (f *pagetonFeedback) Title() string { return "States, Progress & Auto Toasts" }
func (f *pagetonFeedback) Blurb() string {
	return "Designed Loading, Syncing, Empty, and Error views paired with auto-dismissing and persistent toasts."
}
func (f *pagetonFeedback) Kind() proto.Kind { return proto.KindFeedback }

func (f *pagetonFeedback) stateLabel() string {
	switch f.stateIdx {
	case 0:
		return "syncing"
	case 1:
		return "loading"
	case 2:
		return "empty"
	default:
		return "error"
	}
}

func (f *pagetonFeedback) Hints() []proto.Hint {
	return []proto.Hint{
		{Key: "1-4/s", Label: "state:" + f.stateLabel()},
		{Key: "t", Label: "success toast"},
		{Key: "w", Label: "warn toast"},
		{Key: "m", Label: "reduced motion"},
	}
}

func (f *pagetonFeedback) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if f.toastText != "" {
			f.toastText = ""
			f.toastTTL = 0
			return true
		}
		if f.stateIdx != 0 {
			f.stateIdx = 0
			return true
		}
		return false
	case "1":
		f.stateIdx = 0
		return true
	case "2":
		f.stateIdx = 1
		return true
	case "3":
		f.stateIdx = 2
		return true
	case "4":
		f.stateIdx = 3
		return true
	case "s", "enter":
		f.stateIdx = (f.stateIdx + 1) % 4
		return true
	case "t":
		f.toastText = "✓ Synced 24 workspace documents (auto-dismisses)"
		f.toastWarn = false
		f.toastTTL = 12
		return true
	case "w":
		f.toastText = "⚠ Connection lost — retrying in 5s  [r] retry now"
		f.toastWarn = true
		f.toastTTL = -1 // persistent until dismissed/retried
		return true
	case "r":
		f.stateIdx = 0
		f.progress = 1
		f.toastText = "✓ Reconnected to bright daemon"
		f.toastWarn = false
		f.toastTTL = 10
		return true
	case "m":
		f.reducedMotion = !f.reducedMotion
		return true
	}
	return false
}

func (f *pagetonFeedback) Tick(now time.Time) bool {
	if f.stateIdx >= 2 && f.toastTTL <= 0 {
		return false
	}
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 250*time.Millisecond {
		return false
	}
	f.lastTick = now
	changed := false
	if f.stateIdx == 0 || f.stateIdx == 1 {
		f.tick++
		changed = true
		if f.stateIdx == 0 && f.tick%2 == 0 {
			f.progress++
			if f.progress > 24 {
				f.progress = 2
			}
		}
	}
	if f.toastTTL > 0 {
		f.toastTTL--
		changed = true
		if f.toastTTL == 0 {
			f.toastText = ""
		}
	}
	return changed
}

func (f *pagetonFeedback) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Feedback", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Top state selector tabs
	states := []string{"1 Syncing", "2 Loading", "3 Empty", "4 Error"}
	tx := 2
	for i, lbl := range states {
		if tx >= c.w()-2 {
			break
		}
		if i == f.stateIdx {
			bg := c.focusBG()
			tx = c.badge(tx, 0, c.w()-tx-2, lbl, pal.Text, bg, true)
		} else {
			tx = c.text(tx, 0, c.w()-tx-2, " "+lbl+" ", pal.Muted, pal.Bg, 0)
		}
		tx++
	}
	c.hline(2, 1, max(1, c.w()-4), '─', pal.Border, pal.Bg)

	// Centered calm state card (Pageton generous spacing!)
	cardW := min(c.w()-6, 60)
	cardH := min(c.h()-6, 9)
	if cardW >= 20 && cardH >= 5 {
		cx := (c.w() - cardW) / 2
		cy := max(3, (c.h()-3-cardH)/2)
		card := c.sub(cx, cy, cardW, cardH)
		border := pal.Border
		if f.stateIdx == 3 {
			border = pal.Rose
		}
		card.box(0, 0, card.w(), card.h(), border, pal.Bg, true)

		switch f.stateIdx {
		case 0: // Determinate syncing
			ratio := float64(f.progress) / 24.0
			card.trunc(3, 2, card.w()-6, "Syncing workspace documents…", pal.Text, pal.Bg, vt.AttrBold)
			barW := max(8, card.w()-16)
			card.drawBar(3, 4, barW, ratio, pal.Cyan, pal.Border, pal.Bg)
			card.trunc(4+barW, 4, 10, fmt.Sprintf("%3.0f%%", ratio*100), pal.Cyan, pal.Bg, vt.AttrBold)
			if card.h() >= 8 {
				card.trunc(3, 6, card.w()-6, fmt.Sprintf("%d of 24 documents verified", f.progress), pal.TextDim, pal.Bg, 0)
			}
		case 1: // Indeterminate loading
			spin := "…"
			if !f.reducedMotion {
				frames := []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}
				spin = string(frames[f.tick%len(frames)])
			}
			card.trunc(3, 2, card.w()-6, "Loading pull request checks  "+spin, pal.Text, pal.Bg, vt.AttrBold)
			card.trunc(3, 4, card.w()-6, fmt.Sprintf("Elapsed: %ds  ·  Press Esc to cancel", 1+f.tick/4), pal.TextDim, pal.Bg, 0)
		case 2: // Designed Empty state
			card.trunc(3, 2, card.w()-6, "No open questions found", pal.Text, pal.Bg, vt.AttrBold)
			card.trunc(3, 4, card.w()-6, "Press 1 to view active sync or t to trigger a toast.", pal.TextDim, pal.Bg, 0)
		default: // Designed Error recovery state
			card.trunc(3, 2, card.w()-6, "✗ Failed to load daemon metrics", pal.Rose, pal.Bg, vt.AttrBold)
			card.trunc(3, 4, card.w()-6, "Socket timed out after 3s. Press [r] to retry.", pal.TextDim, pal.Bg, 0)
		}
	}

	// Non-blocking toast strip right above footer
	if f.toastText != "" && c.h() >= 5 {
		tCol := pal.Emerald
		if f.toastWarn {
			tCol = pal.Amber
		}
		c.fillRect(2, c.h()-2, max(1, c.w()-4), 1, ' ', tCol, pal.SurfaceHi, 0)
		c.trunc(3, c.h()-2, max(1, c.w()-6), f.toastText, tCol, pal.SurfaceHi, vt.AttrBold)
	}

	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}

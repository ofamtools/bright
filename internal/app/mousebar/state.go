package mousebar

import (
	"io"
	"time"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/actionbar"
)

const (
	mouseEnableSeq       = "\x1b[?1000h\x1b[?1006h"
	mouseHoverEnableSeq  = "\x1b[?1003h\x1b[?1006h"
	mouseHoverDisableSeq = "\x1b[?1003l\x1b[?1000h\x1b[?1006h"
	DisableSeq           = "\x1b[?1003l\x1b[?1002l\x1b[?1006l\x1b[?1000l"
	mouseFollowSeq       = "\x1b[?1002h"
	mouseUnfollowSeq     = "\x1b[?1002l\x1b[?1000h"
	doubleClickMax       = 400 * time.Millisecond
)

// State tracks terminal mouse mode flags, pointer hover state, and double-click detection.
type State struct {
	terminalEnabled bool
	hoverEnabled    bool
	followed        bool
	hoverX          int
	hoverY          int
	hasHover        bool
	hoverZone       render.HitZone
	lastAt          time.Time
	lastScope       string
	lastKind        string
	lastID          string
	lastIndex       int
}

func NewState() *State { return &State{} }

func (m *State) IsEnabled() bool      { return m != nil && m.terminalEnabled }
func (m *State) IsHoverEnabled() bool { return m != nil && m.hoverEnabled }

func (m *State) Hovered() (render.HitZone, bool) {
	if m == nil || !m.hasHover {
		return render.HitZone{}, false
	}
	return m.hoverZone, true
}

func (m *State) ClearHover() bool {
	if m == nil || !m.hasHover {
		return false
	}
	m.hasHover = false
	m.hoverZone = render.HitZone{}
	return true
}

func (m *State) SetHover(x, y int, z render.HitZone, has bool) bool {
	if m == nil {
		return false
	}
	m.hoverX, m.hoverY = x, y
	if !has {
		return m.ClearHover()
	}
	changed := !m.hasHover ||
		m.hoverZone.Scope != z.Scope ||
		m.hoverZone.Kind != z.Kind ||
		m.hoverZone.ID != z.ID ||
		m.hoverZone.Index != z.Index ||
		m.hoverZone.Sub != z.Sub
	m.hasHover = true
	m.hoverZone = z
	return changed
}

// PickHoverZone selects the topmost shell/actionbar hit when over the bottom bar,
// otherwise the topmost hit, and updates hover state.
func (m *State) PickHoverZone(x, y int, hits []render.HitZone) bool {
	if len(hits) == 0 {
		return m.SetHover(x, y, render.HitZone{}, false)
	}
	chosen := hits[0]
	for _, z := range hits {
		if z.Scope == "shell" && (z.Kind == actionbar.HitKindAction || z.Kind == actionbar.HitKindMenu || z.Kind == actionbar.HitKindModeToggle || z.Kind == actionbar.HitKindContext) {
			chosen = z
			break
		}
	}
	return m.SetHover(x, y, chosen, true)
}

func (m *State) ResetClickTracking() {
	if m != nil {
		m.lastAt = time.Time{}
	}
}

func (m *State) RecordClick(z render.HitZone, now time.Time) bool {
	dbl := !m.lastAt.IsZero() &&
		now.Sub(m.lastAt) <= doubleClickMax &&
		m.lastScope == z.Scope &&
		m.lastKind == z.Kind &&
		m.lastID == z.ID &&
		m.lastIndex == z.Index
	if dbl {
		m.lastAt = time.Time{}
		return true
	}
	m.lastAt = now
	m.lastScope = z.Scope
	m.lastKind = z.Kind
	m.lastID = z.ID
	m.lastIndex = z.Index
	return false
}

// SyncTerminal writes any needed SGR mouse tracking escape sequences to w.
func (m *State) SyncTerminal(w io.Writer, want, wantHover, dragging bool) {
	if w == nil || m == nil {
		return
	}
	defer m.FollowDrag(w, dragging)

	if !want {
		if m.terminalEnabled || m.hoverEnabled {
			_, _ = io.WriteString(w, DisableSeq)
			m.terminalEnabled = false
			m.hoverEnabled = false
			m.followed = false
			m.ClearHover()
		}
		return
	}
	if wantHover {
		if !m.terminalEnabled || !m.hoverEnabled {
			_, _ = io.WriteString(w, mouseHoverEnableSeq)
			m.terminalEnabled = true
			m.hoverEnabled = true
		}
		return
	}
	if !m.terminalEnabled {
		_, _ = io.WriteString(w, mouseEnableSeq)
		m.terminalEnabled = true
		m.hoverEnabled = false
	} else if m.hoverEnabled {
		_, _ = io.WriteString(w, mouseHoverDisableSeq)
		m.hoverEnabled = false
		m.ClearHover()
	}
}

// FollowDrag toggles SGR 1002h button-drag tracking while dragging a side tab,
// leaving 1003h hover tracking intact when already active.
func (m *State) FollowDrag(w io.Writer, dragging bool) {
	if w == nil || m == nil {
		return
	}
	if m.hoverEnabled {
		m.followed = false
		return
	}
	want := m.terminalEnabled && dragging
	switch {
	case want == m.followed:
	case want:
		_, _ = io.WriteString(w, mouseFollowSeq)
		m.followed = true
	default:
		_, _ = io.WriteString(w, mouseUnfollowSeq)
		m.followed = false
	}
}

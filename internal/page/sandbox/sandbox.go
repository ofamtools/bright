// Package sandbox implements the Binding Sandbox & Interactive Config page (g ;):
// a live keypress inspector, Key Boxes, Action View, Base Bindings by Modifier (zero minor
// modes), and Minor Modes & Composed Overlaps, with 1-key bind/unbind/reset actions.
package sandbox

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/page/sandbox/basekeys"
	"ofam.dev/mabuchii/internal/page/sandbox/keyboxes"
	"ofam.dev/mabuchii/internal/page/sandbox/keyfmt"
	"ofam.dev/mabuchii/internal/page/sandbox/minormodes"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	// BindAction is the shell action emitted to launch the Mode -> Action picker.
	BindAction = "ui.sandbox.bind"

	settingBaseAndOverlaps    = "ui.sandbox_base_and_overlaps"
	settingKeyboxGrid         = "ui.sandbox_keybox_grid"
	settingColorLegend        = "ui.sandbox_color_legend"
	settingConfirmDestructive = "ui.sandbox_confirm_destructive"
	defaultCaptureExitKey     = "ctrl+g"
	maxHistory                = 100
)

// KeyEvent is an immutable captured terminal key or mouse event delivered to the Sandbox page.
type KeyEvent struct {
	Name       string `json:"name"`
	Rune       rune   `json:"rune,omitempty"`
	Raw        []byte `json:"raw,omitempty"`
	IsMouse    bool   `json:"isMouse,omitempty"`
	MouseKind  string `json:"mouseKind,omitempty"`
	MouseBtn   int    `json:"mouseBtn,omitempty"`
	MouseX     int    `json:"mouseX,omitempty"`
	MouseY     int    `json:"mouseY,omitempty"`
	MouseShift bool   `json:"mouseShift,omitempty"`
	MouseAlt   bool   `json:"mouseAlt,omitempty"`
	MouseCtrl  bool   `json:"mouseCtrl,omitempty"`
}

type historyEntry struct {
	seq int
	ev  KeyEvent
	at  time.Time
}

// Page holds all private state for the Binding Sandbox & Interactive Config page.
type Page struct {
	host          *declarative.Host
	capturing     bool
	escPending    bool
	history       []historyEntry
	nextSeq       int
	view          int // 0=Capture, 1=Key Boxes, 2=Actions, 3=Base (0 Minor), 4=Minor & Overlaps
	groupIdx      int
	baseBucketIdx int
	minorSecIdx   int
	filter        int // 0=All, 1=Free/Safe, 2=Used/Bound, 3=Issues/Clashes
	gridFilter    keyboxes.Filter
	gridMods      keyboxes.Mods
	gridPillIdx   int
	gridScrollY   int
	simPageIdx    int
	simNounIdx    int
	simModeIdx    int
}

// New constructs a Binding Sandbox page starting in browse mode on the Key Boxes view.
func New() *Page {
	p := &Page{capturing: false, view: 1}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 32, MinH: 12, Chrome: 17, Margin: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"tabs": p.paintTabs, "filters": p.paintFilters, "legend": p.paintLegend, "keyboxGrid": p.paintKeyboxGrid,
		},
	})
	return p
}

// Keep persists only whether Capture mode is active.
func (p *Page) Keep(page.Snapshot) any                      { return p.capturing }
func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) { page.ReadKept(raw, &p.capturing) }

// Spec registers the Binding Sandbox page with the app shell; browse keys live in
// minor.page.sandbox and Level 1/2 cycling runs via minor.trait.tabs & minor.trait.views.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return New() },
		Cycles: cycles.All(
			cycles.Pair(cycles.Subtab, "sandboxMode==browse", "view_next", "view_prev"),
			cycles.Pair(cycles.View, "sandboxMode==browse", "filter_cycle", "filter_prev"),
		),
	}
}

// RecordKey creates an intent that feeds a decoded terminal KeyEvent into the Sandbox page.
func RecordKey(ev KeyEvent) page.Intent {
	raw, _ := json.Marshal(ev)
	return page.Command{Name: "record_key", Arg: string(raw)}
}

func StartCapture() page.Intent     { return page.Command{Name: "capture_start"} }
func StopCapture() page.Intent      { return page.Command{Name: "capture_stop"} }
func ClearHistory() page.Intent     { return page.Command{Name: "clear"} }
func OpenView(v string) page.Intent { return page.Command{Name: "open_view", Arg: v} }

// FormatHex, FormatEscaped, FormatRune, and FormatMouse format captured event details.
func FormatHex(raw []byte) string     { return keyfmt.Hex(raw) }
func FormatEscaped(raw []byte) string { return keyfmt.Escaped(raw) }
func FormatRune(r rune) string        { return keyfmt.Rune(r) }
func FormatMouse(ev KeyEvent) string {
	if !ev.IsMouse {
		return ""
	}
	return keyfmt.Mouse(ev.MouseKind, ev.MouseBtn, ev.MouseX, ev.MouseY, ev.MouseCtrl, ev.MouseAlt, ev.MouseShift)
}

func inspectorHeight(h int) int {
	if h >= 24 {
		return 10
	}
	if h >= 18 {
		return 8
	}
	return 7
}

func chromeHeight(h int) int                                     { return inspectorHeight(h) + 7 }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) viewCount(s page.Snapshot) int {
	if s != nil && !s.Flag(settingBaseAndOverlaps, true) {
		return 3
	}
	return 5
}

func (p *Page) activeView(s page.Snapshot) int {
	if n := p.viewCount(s); p.view >= n {
		return 0
	}
	return p.view
}

func termkeyWarningsEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.BindingsTermkeyWarningsSetting, true)
}

func reservedTermKeys(s page.Snapshot) map[string]keymap.TermReservation {
	if !termkeyWarningsEnabled(s) {
		return nil
	}
	return keymap.ReservedTermKeys()
}

func queryOf(s page.Snapshot) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(s.Search())
}

// Facts describes the page's current state, mode guards, and cursor.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	hf := p.host.Facts(s)
	badge := page.Badge{Text: "⌨ Sandbox · BROWSE", Color: "cyan"}
	mode, modeFor := "browse", "binding"
	extra := map[string]string{"historyCount": strconv.Itoa(len(p.history))}
	if p.capturing {
		badge, mode, modeFor = page.Badge{Text: "⌨ Sandbox · CAPTURE", Color: "emerald"}, "capture", ""
		extra["capturing"] = "true"
	}
	if p.escPending {
		extra["escPending"] = "true"
	}
	extra["mode"] = mode
	guards := map[string]string{"sandboxMode": mode}
	if p.inKeyboxGrid(s) {
		extra["keyboxGrid"], extra["wheel"] = "true", "text"
		guards["keyboxGrid"] = "true"
		lay := p.gridLayout(s)
		_, vh := p.gridViewportSize()
		at, top := lay.ClampFocus(p.gridPillIdx), lay.ClampScroll(p.gridScrollY, vh)
		if pp, ok := lay.FocusedPill(at); ok {
			extra["selectedKey"] = pp.Pill.Key
		}
		f := page.Facts{
			Badge: badge, ModeFor: modeFor, NewKind: modeFor, Extra: extra, Guards: guards,
			Cursor: page.Cursor{At: at, Size: len(lay.Pills), Chrome: 11, RowHeight: 1, ViewTop: top, ViewBottom: min(max(0, lay.TotalH-1), top+vh-1), HasViewport: true},
		}
		f.SetAcross(at)
		p.attachGridInspector(s, &f, lay, at)
		return f
	}
	if ev, ok := p.selectedEvent(); ok {
		extra["selectedKey"] = ev.Name
	}
	_, h := p.host.Size()
	hf.Cursor.Chrome = chromeHeight(h)
	hf.Cursor.InHistory = false
	f := page.Facts{Badge: badge, Cursor: hf.Cursor, ModeFor: modeFor, NewKind: modeFor, Extra: extra, Guards: guards}
	p.attachListInspector(s, &f)
	return f
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Command:
		return p.handleCommand(in, s), true
	case page.Click:
		return p.handleClick(in, s)
	case page.Wheel:
		if p.inKeyboxGrid(s) {
			lay := p.gridLayout(s)
			_, vh := p.gridViewportSize()
			p.gridScrollY = lay.ClampScroll(p.gridScrollY+in.Delta, vh)
			return nil, true
		}
		return nil, p.noRows(s)
	case page.Select:
		if p.inKeyboxGrid(s) {
			lay := p.gridLayout(s)
			_, vh := p.gridViewportSize()
			p.gridPillIdx = lay.ClampFocus(in.Index)
			p.gridScrollY = lay.EnsureVisible(p.gridScrollY, vh, p.gridPillIdx)
			return nil, true
		}
		return nil, false
	case page.Column:
		if p.inKeyboxGrid(s) {
			return p.moveGridPill(s, in.Step, 0), true
		}
		return nil, false
	case page.JumpRoot:
		if p.inKeyboxGrid(s) {
			return p.jumpGridCard(s, in.Delta), true
		}
		return nil, true
	}
	return nil, false
}

func (p *Page) noRows(s page.Snapshot) bool {
	return (p.capturing || p.activeView(s) == 0) && len(p.history) == 0
}

func (p *Page) handleCommand(cmd page.Command, s page.Snapshot) []page.Effect {
	view := p.activeView(s)
	switch cmd.Name {
	case "capture_start":
		p.capturing, p.escPending, p.view = true, false, 0
		return []page.Effect{page.Status{Text: page.JoinHints("Capture mode", "press ANY key to inspect", "esc esc (or "+defaultCaptureExitKey+") to browse")}}
	case "open_view":
		names := []string{"Capture / History", "Key Boxes", "Action View", "Base Bindings (0 Minor)", "Minor Modes & Overlaps"}
		target := 1
		switch strings.ToLower(strings.TrimSpace(cmd.Arg)) {
		case "capture":
			p.host.Reset()
			return p.handleCommand(page.Command{Name: "capture_start"}, s)
		case "actions":
			target = 2
		case "base":
			target = 3
		case "minor":
			target = 4
		}
		if target >= p.viewCount(s) {
			target = 1
		}
		p.capturing, p.escPending, p.view, p.gridPillIdx, p.gridScrollY = false, false, target, 0, 0
		p.host.Reset()
		return []page.Effect{page.Status{Text: "Sandbox view -> " + names[target]}}
	case "capture_stop":
		p.capturing, p.escPending = false, false
		sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
		return []page.Effect{page.Status{Text: page.JoinHints(
			"Browse mode",
			page.Hint("switch view", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
			page.Hint("bind", sk("bind", "enter"), sk("rebind", "b")),
			page.Hint("unbind", sk("clear", "x")),
			page.Hint("reset", sk("reset", "R")),
			page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		)}}
	case "clear":
		if view == 0 {
			p.history, p.escPending = nil, false
			p.host.Reset()
			return []page.Effect{page.Status{Text: "Cleared keypress history"}}
		}
		return p.confirmOrApply(s, false)
	case "bind", "open":
		if !p.capturing {
			return p.bindSelected(s, true)
		}
	case "rebind":
		if !p.capturing {
			return p.bindSelected(s, false)
		}
	case "reset":
		return p.confirmOrApply(s, true)
	case "confirm_unbind":
		b, ok := keyfmt.FindBindingByID(s, cmd.Arg)
		return keyfmt.UnbindEffects(b, ok)
	case "confirm_reset":
		b, ok := keyfmt.FindBindingByID(s, cmd.Arg)
		return keyfmt.ResetEffects(s, b, ok)
	case "view_next", "view_prev":
		n := p.viewCount(s)
		p.view = (view + stepDelta(cmd.Name, "view_prev") + n) % n
		p.gridPillIdx, p.gridScrollY = 0, 0
		p.host.Reset()
		names := []string{"Capture / History", "Key Boxes", "Action View", "Base Bindings (0 Minor)", "Minor Modes & Overlaps"}
		return []page.Effect{page.Status{Text: "Sandbox view -> " + names[p.view]}}
	case "group_next", "group_prev":
		if p.inKeyboxGrid(s) {
			return p.moveGridPill(s, stepDelta(cmd.Name, "group_prev"), 0)
		}
		return p.stepSection(s, stepDelta(cmd.Name, "group_prev"))
	case "grid_left":
		if p.inKeyboxGrid(s) {
			return p.moveGridPill(s, -1, 0)
		}
	case "grid_right":
		if p.inKeyboxGrid(s) {
			return p.moveGridPill(s, 1, 0)
		}
	case "grid_down":
		if p.inKeyboxGrid(s) {
			return p.moveGridPill(s, 0, 1)
		}
	case "grid_up":
		if p.inKeyboxGrid(s) {
			return p.moveGridPill(s, 0, -1)
		}
	case "filter_cycle", "filter_prev":
		delta := stepDelta(cmd.Name, "filter_prev")
		if p.inKeyboxGrid(s) {
			n := int(keyboxes.FilterCount)
			p.gridFilter = keyboxes.Filter((int(p.gridFilter) + delta + n) % n)
			p.gridPillIdx, p.gridScrollY = 0, 0
			return []page.Effect{page.Status{Text: "Key Boxes filter -> " + keyboxes.FilterLabel(p.gridFilter)}}
		}
		p.filter = (p.filter + delta + 4) % 4
		p.host.Reset()
		return []page.Effect{page.Status{Text: "Filter -> " + []string{"All", "Free / Safe", "Claimed / Bound", "Custom / Clashes"}[p.filter]}}
	case "sim_page":
		p.simPageIdx = (p.simPageIdx + 1) % len(audit.SimPages)
		return []page.Effect{page.Status{Text: "Simulate page -> " + cmp.Or(audit.SimPages[p.simPageIdx], "all")}}
	case "sim_noun":
		p.simNounIdx = (p.simNounIdx + 1) % len(audit.SimNouns)
		return []page.Effect{page.Status{Text: "Simulate noun -> " + cmp.Or(audit.SimNouns[p.simNounIdx], "any")}}
	case "sim_mode":
		p.simModeIdx = (p.simModeIdx + 1) % len(audit.SimModes)
		return []page.Effect{page.Status{Text: "Simulate mode -> " + cmp.Or(audit.SimModes[p.simModeIdx], "all")}}
	case "unset_toggle":
		b, ok := p.focusedBinding(s)
		return keyfmt.ToggleEffects(b, ok)
	case "record_key":
		var ev KeyEvent
		if err := json.Unmarshal([]byte(cmd.Arg), &ev); err != nil {
			return nil
		}
		return p.recordEvent(ev, s)
	}
	return nil
}

func (p *Page) stepSection(s page.Snapshot, delta int) []page.Effect {
	switch p.activeView(s) {
	case 1:
		groups := audit.BuildGroups(audit.LoadBindings(s), p.simContext())
		if len(groups) == 0 {
			return nil
		}
		p.groupIdx = (p.groupIdx + delta + len(groups)) % len(groups)
		p.host.Reset()
		g := groups[p.groupIdx]
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s · %d available / %d used", g.Label, g.Free, g.Used)}}
	case 3:
		bks := basekeys.BuildBuckets(audit.LoadBindings(s))
		if len(bks) == 0 {
			return nil
		}
		p.baseBucketIdx = (p.baseBucketIdx + delta + len(bks)) % len(bks)
		p.host.Reset()
		bk := bks[p.baseBucketIdx]
		return []page.Effect{page.Status{Text: fmt.Sprintf("Base -> %s (%d used / %d free)", bk.Label, bk.Claimed, bk.Free)}}
	case 4:
		secs := minormodes.BuildSections(s, audit.LoadBindings(s))
		if len(secs) == 0 {
			return nil
		}
		p.minorSecIdx = (p.minorSecIdx + delta + len(secs)) % len(secs)
		p.host.Reset()
		sec := secs[p.minorSecIdx]
		return []page.Effect{page.Status{Text: fmt.Sprintf("Minor -> %s (%d safe / %d clash)", sec.Label, sec.Safe, sec.Clashes)}}
	}
	return nil
}

func (p *Page) recordEvent(ev KeyEvent, s page.Snapshot) []page.Effect {
	ev.Name = normalizeEventName(ev)
	if ev.Name == "" {
		return nil
	}
	if len(ev.Raw) > 0 {
		ev.Raw = append([]byte(nil), ev.Raw...)
	}
	if p.capturing && (ev.Name == defaultCaptureExitKey || (ev.Name == "esc" && p.escPending)) {
		p.capturing, p.escPending = false, false
		sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
		capKey, capAlt := sk("capture_start", "i"), page.OtherCommandKey(s, "sandbox", "capture_start", 0, "c")
		if capAlt == capKey {
			capAlt = ""
		}
		return []page.Effect{page.Status{Text: page.JoinHints(
			"Browse mode",
			page.Hint("navigate", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k"), page.MotionKey(s, "first", 1, "gg"), page.MotionKey(s, "last", 1, "G")),
			page.Hint("bind", sk("bind", "enter"), sk("rebind", "b")),
			page.Hint("views", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
			page.Hint("capture", capKey, capAlt),
		)}}
	}
	now := time.Now()
	if s != nil {
		if ts := s.Now(); !ts.IsZero() {
			now = ts
		}
	}
	p.nextSeq++
	p.history = append([]historyEntry{{seq: p.nextSeq, ev: ev, at: now}}, p.history...)
	if len(p.history) > maxHistory {
		p.history = p.history[:maxHistory]
	}
	p.host.Reset()
	if p.capturing && ev.Name == "esc" {
		p.escPending = true
		return []page.Effect{page.Status{Text: page.JoinHints("Captured esc", "press esc again (or "+defaultCaptureExitKey+") to exit Capture mode")}}
	}
	p.escPending = false
	browseHint := page.HintWith(" or ", "to browse", "esc esc", defaultCaptureExitKey)
	if hexStr := FormatHex(ev.Raw); hexStr != "" {
		return []page.Effect{page.Status{Text: page.JoinHints(fmt.Sprintf("Captured %s (%s)", ev.Name, hexStr), browseHint)}}
	}
	return []page.Effect{page.Status{Text: page.JoinHints(fmt.Sprintf("Captured %s", ev.Name), browseHint)}}
}

func stepDelta(name, back string) int {
	if name == back {
		return -1
	}
	return 1
}

func (p *Page) simContext() audit.SimContext {
	return audit.SimContext{
		Page: audit.SimPages[p.simPageIdx%len(audit.SimPages)],
		Noun: audit.SimNouns[p.simNounIdx%len(audit.SimNouns)],
		Mode: audit.SimModes[p.simModeIdx%len(audit.SimModes)],
	}
}

func (p *Page) simLabel() string { return p.simContext().Label() }

func (p *Page) bindSelected(s page.Snapshot, allowDrill bool) []page.Effect {
	if p.inKeyboxGrid(s) {
		if pp, ok := p.gridLayout(s).FocusedPill(p.gridPillIdx); ok {
			return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"key": pp.Pill.Key}}}
		}
		return []page.Effect{page.Status{Text: "No key pill selected", IsErr: true}}
	}
	switch p.activeView(s) {
	case 1:
		if sl, ok := p.selectedSlot(s); ok {
			return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"key": sl.Key}}}
		}
		return []page.Effect{page.Status{Text: "No slot selected", IsErr: true}}
	case 2:
		if act, ok := p.selectedAction(s); ok {
			return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"action": act.ID, "mode": act.Mode}}}
		}
		return []page.Effect{page.Status{Text: "No action selected", IsErr: true}}
	case 3:
		if r, ok := p.selectedBase(s); ok {
			return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"key": r.Key}}}
		}
		return []page.Effect{page.Status{Text: "No base key selected", IsErr: true}}
	case 4:
		r, ok := p.selectedMinor(s)
		if !ok {
			return []page.Effect{page.Status{Text: "No minor mode row selected", IsErr: true}}
		}
		if r.Kind == "mode" {
			if allowDrill {
				for i, sec := range minormodes.BuildSections(s, audit.LoadBindings(s)) {
					if sec.Mode == r.Mode {
						p.minorSecIdx = i
						p.host.Reset()
						sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
						return []page.Effect{page.Status{Text: page.JoinHints(
							"Inspecting "+r.Mode,
							page.Hint("bind", sk("bind", "enter"), sk("rebind", "b")),
							page.Hint("unbind", sk("clear", "x")),
							page.Hint("reset", sk("reset", "R")),
							page.Hint("back", sk("group_prev", "h")),
						)}}
					}
				}
			}
			if len(r.Bindings) > 0 {
				return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"key": r.Bindings[0].Key, "mode": r.Mode}}}
			}
			return []page.Effect{page.Status{Text: "No bound keys in " + r.Mode + " · press i to capture a key"}}
		}
		args := map[string]any{"key": r.Key}
		if r.Kind == "binding" && r.Mode != "" {
			args["mode"] = r.Mode
		}
		return []page.Effect{page.Bound{Action: BindAction, Args: args}}
	default:
		ev, ok := p.selectedEvent()
		if !ok {
			return []page.Effect{page.Status{Text: "No captured key selected · press i or c to capture", IsErr: true}}
		}
		return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"key": ev.Name}}}
	}
}

func (p *Page) confirmOrApply(s page.Snapshot, reset bool) []page.Effect {
	b, ok := p.focusedBinding(s)
	eff := keyfmt.UnbindEffects(b, ok)
	if reset {
		eff = keyfmt.ResetEffects(s, b, ok)
	}
	if !keyfmt.HasMutation(eff) || (s != nil && !s.Flag(settingConfirmDestructive, true)) {
		return eff
	}
	return []page.Effect{keyfmt.ConfirmBindingEffect(s, b, reset)}
}

func (p *Page) focusedBinding(s page.Snapshot) (audit.Binding, bool) {
	all := audit.LoadBindings(s)
	if p.inKeyboxGrid(s) {
		if pp, ok := p.gridLayout(s).FocusedPill(p.gridPillIdx); ok {
			if len(pp.Pill.Matches) > 0 {
				return pp.Pill.Matches[0], true
			}
			for _, b := range all {
				if b.Key == pp.Pill.Key {
					return b, true
				}
			}
		}
		return audit.Binding{}, false
	}
	switch p.activeView(s) {
	case 1:
		if sl, ok := p.selectedSlot(s); ok {
			if len(sl.Matches) > 0 {
				return sl.Matches[0], true
			}
			for _, b := range all {
				if b.Key == sl.Key {
					return b, true
				}
			}
		}
	case 2:
		if act, ok := p.selectedAction(s); ok {
			for _, b := range all {
				if b.Action == act.ID {
					return b, true
				}
			}
		}
	case 3:
		if r, ok := p.selectedBase(s); ok && len(r.AllMatches) > 0 {
			return r.AllMatches[0], true
		}
	case 4:
		if r, ok := p.selectedMinor(s); ok && len(r.Bindings) > 0 {
			return r.Bindings[0], true
		}
	default:
		if ev, ok := p.selectedEvent(); ok {
			if ms := keyfmt.MatchBindings(s, ev.Name); len(ms) > 0 {
				return ms[0].Binding, true
			}
		}
	}
	return audit.Binding{}, false
}

func (p *Page) selectedIndex(n int) int {
	if i, ok := p.host.Current(); ok && i >= 0 && i < n {
		return i
	}
	return 0
}

func (p *Page) selectedSlot(s page.Snapshot) (audit.Slot, bool) {
	_, slots := audit.FilterSlots(s, p.simContext(), p.groupIdx, p.filter, queryOf(s))
	if len(slots) == 0 {
		return audit.Slot{}, false
	}
	return slots[p.selectedIndex(len(slots))], true
}

func (p *Page) selectedAction(s page.Snapshot) (audit.ActionRow, bool) {
	rows := audit.FilterActions(s, p.filter, queryOf(s))
	if len(rows) == 0 {
		return audit.ActionRow{}, false
	}
	return rows[p.selectedIndex(len(rows))], true
}

func (p *Page) selectedBase(s page.Snapshot) (basekeys.Row, bool) {
	_, rows := basekeys.Filter(s, audit.LoadBindings(s), p.baseBucketIdx, p.filter, queryOf(s))
	if len(rows) == 0 {
		return basekeys.Row{}, false
	}
	return rows[p.selectedIndex(len(rows))], true
}

func (p *Page) selectedMinor(s page.Snapshot) (minormodes.Row, bool) {
	_, rows := minormodes.Filter(s, audit.LoadBindings(s), p.minorSecIdx, p.filter, queryOf(s))
	if len(rows) == 0 {
		return minormodes.Row{}, false
	}
	return rows[p.selectedIndex(len(rows))], true
}

func (p *Page) selectedEntry() (historyEntry, bool) {
	if len(p.history) == 0 {
		return historyEntry{}, false
	}
	return p.history[p.selectedIndex(len(p.history))], true
}

func (p *Page) selectedEvent() (KeyEvent, bool) {
	ent, ok := p.selectedEntry()
	return ent.ev, ok
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	if !p.capturing {
		switch p.activeView(s) {
		case 1:
			if p.inKeyboxGrid(s) {
				return p.readKeyboxGrid(s)
			}
			return p.readBoxes(s)
		case 2:
			return p.readActions(s)
		case 3:
			return p.readBase(s)
		case 4:
			return p.readMinor(s)
		}
	}
	bindCache := map[string][]keyfmt.Match{}
	getMatches := func(name string) []keyfmt.Match {
		if m, ok := bindCache[name]; ok {
			return m
		}
		m := keyfmt.MatchBindings(s, name)
		bindCache[name] = m
		return m
	}
	lines := make([]declarative.Line, len(p.history))
	for i, ent := range p.history {
		ev, latest := ent.ev, i == 0
		lines[i] = declarative.Line{
			Key: strconv.Itoa(ent.seq),
			Values: func() []value.Field {
				badgeText, badgeTone := keyfmt.SummarizeBadge(getMatches(ev.Name))
				return []value.Field{
					declarative.Flag("latest", latest),
					declarative.Toned("time", ent.at.Format("15:04:05"), "muted"),
					declarative.Toned("key", ev.Name, "cyan"),
					declarative.Toned("hex", cmp.Or(FormatHex(ev.Raw), "—"), "dim"),
					declarative.Toned("binding", badgeText, badgeTone),
				}
			},
		}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.values(s, getMatches) }}
}

func (p *Page) readBoxes(s page.Snapshot) declarative.Reading {
	g, slots := audit.FilterSlots(s, p.simContext(), p.groupIdx, p.filter, queryOf(s))
	lines := make([]declarative.Line, len(slots))
	for i, sl := range slots {
		lines[i] = declarative.Line{Key: "slot:" + sl.Key, Values: func() []value.Field { return audit.SlotLineValues(sl) }}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			out := append([]value.Field{declarative.Flag("keyboxGrid", false)}, audit.BoxHeaderValues(s, g, p.simLabel())...)
			sl, ok := p.selectedSlot(s)
			if !ok {
				return out
			}
			ev := audit.Simulate(audit.LoadBindings(s), sl.Key, p.simContext())
			sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
			out = append(out,
				declarative.Text("inspKey", sl.Key), declarative.Flag("hasTs", false),
				declarative.Toned("inspRaw", ev.StatusText, audit.EvalTone(ev)),
				declarative.Toned("inspDetails", page.JoinHints(
					"Context "+cmp.Or(p.simLabel(), "all"),
					page.Hint("bind", sk("bind", "enter"), sk("rebind", "b")),
					page.Hint("unbind", sk("clear", "x")),
					page.Hint("reset", sk("reset", "R")),
				), "dim"),
			)
			res, hasTermRes := keymap.CheckTermKey(sl.Key, reservedTermKeys(s))
			slotIdx := 0
			for i := 0; i < len(sl.Matches) && slotIdx < 5; i++ {
				out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", slotIdx), true),
					keyfmt.BindingLineWords(fmt.Sprintf("bind%d", slotIdx), keyfmt.Match{Binding: sl.Matches[i], Exact: true}))
				slotIdx++
			}
			if len(sl.Matches) == 0 {
				out = append(out, declarative.Flag("hasB0", true), declarative.Toned("bind0", "✦ AVAILABLE slot — press Enter or b to bind", "emerald"))
				slotIdx = 1
			}
			if hasTermRes && slotIdx < 5 {
				out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", slotIdx), true),
					declarative.Toned(fmt.Sprintf("bind%d", slotIdx), "⚠ "+keymap.TermKeyWarningFor(sl.Key, res), "amber"))
			}
			return out
		},
	}
}

func (p *Page) readActions(s page.Snapshot) declarative.Reading {
	rows := audit.FilterActions(s, p.filter, queryOf(s))
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		lines[i] = declarative.Line{Key: "act:" + r.ID, Values: func() []value.Field { return audit.ActionLineValues(r) }}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			act, ok := p.selectedAction(s)
			return append([]value.Field{declarative.Flag("keyboxGrid", false)}, audit.ActionHeaderValues(s, len(rows), act, ok)...)
		},
	}
}

func (p *Page) readBase(s page.Snapshot) declarative.Reading {
	q := queryOf(s)
	bk, rows := basekeys.Filter(s, audit.LoadBindings(s), p.baseBucketIdx, p.filter, q)
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		lines[i] = declarative.Line{Key: "base:" + r.Bucket + ":" + r.Key, Values: func() []value.Field { return basekeys.LineValues(r) }}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			row, ok := p.selectedBase(s)
			return append([]value.Field{declarative.Flag("keyboxGrid", false)}, basekeys.HeaderValues(bk, row, ok, q)...)
		},
	}
}

func (p *Page) readMinor(s page.Snapshot) declarative.Reading {
	q := queryOf(s)
	sec, rows := minormodes.Filter(s, audit.LoadBindings(s), p.minorSecIdx, p.filter, q)
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		lines[i] = declarative.Line{Key: fmt.Sprintf("minor:%s:%s:%d", r.Kind, r.Key, i), Values: func() []value.Field { return minormodes.LineValues(r) }}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			row, ok := p.selectedMinor(s)
			return append([]value.Field{declarative.Flag("keyboxGrid", false)}, minormodes.HeaderValues(s, sec, row, ok, q)...)
		},
	}
}

func (p *Page) values(s page.Snapshot, getMatches func(string) []keyfmt.Match) []value.Field {
	w, h := p.host.Size()
	contentW := max(20, w-6)
	inspTitle := " Live Key Inspector "
	if !p.capturing && len(p.history) > 0 {
		inspTitle = " Live Key Inspector (selected history entry) "
	}
	bindColX := 52
	if contentW < 64 {
		bindColX = 42
	}
	out := []value.Field{
		declarative.Flag("keyboxGrid", false),
		declarative.Flag("capturing", p.capturing), declarative.Flag("escPending", p.escPending),
		declarative.Text("inspTitle", inspTitle),
		declarative.Text("col0", "TIME"), declarative.Text("col1", "KEY"),
		declarative.Text("col2", "RAW HEX"), declarative.Text("col3", "CURRENT BINDING"),
		declarative.Text("inspLbl0", "Key"), declarative.Text("inspLbl1", "Raw Bytes"),
		declarative.Text("inspLbl2", "Details"), declarative.Text("inspLbl3", "Bindings"),
		declarative.Flag("showBindCol", contentW-bindColX > 6),
	}
	ent, ok := p.selectedEntry()
	if !ok {
		return out
	}
	ev := ent.ev
	ts := ent.at.Format("15:04:05.000")
	hasTs := max(8, max(8, contentW-4)-10) > len(ts)+4
	out = append(out,
		declarative.Text("inspKey", ev.Name), declarative.Text("inspTs", ts),
		declarative.Flag("hasTs", hasTs), keyfmt.RawWords(ev.Raw), p.inspDetailWithSim(ev, s),
	)
	matches := getMatches(ev.Name)
	termRes, hasTermRes := keymap.CheckTermKey(ev.Name, reservedTermKeys(s))
	availRows := max(0, inspectorHeight(h)-5)
	if len(matches) == 0 {
		out = append(out, declarative.Flag("hasB0", true),
			declarative.Toned("bind0", page.JoinHints(fmt.Sprintf("None match %q", ev.Name), "press esc esc (or "+defaultCaptureExitKey+") then Enter to bind"), "muted"))
		if hasTermRes && availRows > 1 {
			out = append(out, declarative.Flag("hasB1", true),
				declarative.Toned("bind1", "⚠ "+keymap.TermKeyWarningFor(ev.Name, termRes), "amber"))
		}
		return out
	}
	if availRows <= 0 {
		return out
	}
	showCount, overflow := len(matches), 0
	if showCount > availRows {
		if availRows == 1 {
			showCount, overflow = 1, len(matches)-1
		} else {
			showCount, overflow = availRows-1, len(matches)-(availRows-1)
		}
	}
	slot := 0
	for i := 0; i < showCount && slot < 5; i++ {
		out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", slot), true), keyfmt.BindingLineWords(fmt.Sprintf("bind%d", slot), matches[i]))
		slot++
	}
	if overflow > 0 && slot < 5 {
		out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", slot), true),
			declarative.Toned(fmt.Sprintf("bind%d", slot), fmt.Sprintf("+%d more matching binding(s)", overflow), "muted"))
		slot++
	}
	if hasTermRes && slot < 5 {
		out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", slot), true),
			declarative.Toned(fmt.Sprintf("bind%d", slot), "⚠ "+keymap.TermKeyWarningFor(ev.Name, termRes), "amber"))
	}
	return out
}

func (p *Page) inspDetailWithSim(ev KeyEvent, s page.Snapshot) value.Field {
	if sim := p.simLabel(); sim != "" {
		res := audit.Simulate(audit.LoadBindings(s), ev.Name, p.simContext())
		return declarative.Words("inspDetails",
			declarative.Word{Text: sim + " would run: ", Tone: "muted", Cut: true},
			declarative.Word{Text: res.StatusText, Tone: audit.EvalTone(res), Bold: true},
		)
	}
	return keyfmt.DetailWords(ev.Rune, FormatMouse(ev))
}

func normalizeEventName(ev KeyEvent) string {
	if name := audit.NormalizeKey(ev.Name); name != "" {
		return name
	}
	if ev.Rune == ' ' {
		return "space"
	}
	if ev.Rune != 0 {
		return string(ev.Rune)
	}
	if len(ev.Raw) > 0 {
		return "raw:" + FormatHex(ev.Raw)
	}
	return ""
}

// Package sandbox implements the Binding Sandbox page: a live keypress inspector
// and reverse-chronological keypress/chord history that lets users inspect raw
// terminal bytes, decoded key names, and active bindings, then attach any
// captured key to a mode and catalog action via pickers.
package sandbox

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"bright/internal/page"
	"bright/internal/page/list"
)

const (
	// BindAction is the shell action emitted when the user presses Enter on a
	// captured keypress in history to launch the 2-step Mode -> Action picker.
	BindAction = "ui.sandbox.bind"

	maxHistory = 100
)

// KeyEvent is an immutable captured terminal key or mouse event delivered to the Sandbox page.
type KeyEvent struct {
	Name       string `json:"name"`
	Rune       rune   `json:"rune,omitempty"`
	Raw        []byte `json:"raw,omitempty"`
	IsMouse    bool   `json:"isMouse,omitempty"`
	MouseKind  string `json:"mouseKind,omitempty"` // press, release, wheel_up, wheel_down
	MouseBtn   int    `json:"mouseBtn,omitempty"`
	MouseX     int    `json:"mouseX,omitempty"`
	MouseY     int    `json:"mouseY,omitempty"`
	MouseShift bool   `json:"mouseShift,omitempty"`
	MouseAlt   bool   `json:"mouseAlt,omitempty"`
	MouseCtrl  bool   `json:"mouseCtrl,omitempty"`
}

// historyEntry stores one captured key event and its capture timestamp.
type historyEntry struct {
	ev KeyEvent
	at time.Time
}

func newHistoryEntry(ev KeyEvent, at time.Time) historyEntry {
	return historyEntry{ev: ev, at: at}
}

func (e historyEntry) event() KeyEvent   { return e.ev }
func (e historyEntry) atTime() time.Time { return e.at }

// bindingMatch is an immutable summary of a store `binding` record matching a captured key.
type bindingMatch struct {
	ID       string
	Key      string
	Mode     string
	Action   string
	When     string
	Label    string
	Enabled  bool
	Priority int
	Exact    bool
}

// Page holds all private state for the Binding Sandbox page.
type Page struct {
	capturing  bool
	escPending bool
	history    []historyEntry
	rows       list.List
	lastW      int
	lastH      int
	scrolloff  int
}

// New constructs a Binding Sandbox page starting in live Capture mode.
func New() *Page {
	return &Page{capturing: true}
}

// Keep is only whether it takes keys: the keys that were tried are gone after an update.
func (p *Page) Keep(page.Snapshot) any { return p.capturing }

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) { page.ReadKept(raw, &p.capturing) }

// Spec registers the Binding Sandbox page with the app shell.
// KeysFirst lets Browse-mode local keys (`i`, `c`, `enter`, `x`, `C`) win over
// shell shortcuts while Capture mode receives every raw key via RecordKey.
func Spec() page.Spec {
	return page.Spec{
		New:       func() page.Page { return New() },
		Keys:      keys(),
		KeysFirst: true,
	}
}

func keys() []page.Key {
	return []page.Key{
		{Name: "i", Mode: "normal", When: "!capturing", EndsCount: true, Intent: page.Command{Name: "capture_start"}},
		{Name: "c", Mode: "normal", When: "!capturing", EndsCount: true, Intent: page.Command{Name: "capture_start"}},
		{Name: "enter", Mode: "normal", When: "!capturing", EndsCount: true, Intent: page.Command{Name: "bind"}},
		{Name: "x", Mode: "normal", When: "!capturing", EndsCount: true, Intent: page.Command{Name: "clear"}},
		{Name: "C", Mode: "normal", When: "!capturing", EndsCount: true, Intent: page.Command{Name: "clear"}},
	}
}

// RecordKey creates an intent that feeds a decoded terminal KeyEvent (including
// exact raw bytes and mouse metadata) into the Sandbox page.
func RecordKey(ev KeyEvent) page.Intent {
	raw, _ := json.Marshal(ev)
	return page.Command{Name: "record_key", Arg: string(raw)}
}

// StartCapture returns an intent that enters live Capture mode.
func StartCapture() page.Intent { return page.Command{Name: "capture_start"} }

// StopCapture returns an intent that exits Capture mode into Browse mode.
func StopCapture() page.Intent { return page.Command{Name: "capture_stop"} }

// ClearHistory returns an intent that clears the recorded keypress history.
func ClearHistory() page.Intent { return page.Command{Name: "clear"} }

// Facts describes the page's current state, mode guards, and history cursor.
func (p *Page) Facts(_ page.Snapshot) page.Facts {
	badge := page.Badge{Text: "⌨ Sandbox · BROWSE", Color: "cyan"}
	mode := "browse"
	extra := map[string]string{
		"historyCount": strconv.Itoa(len(p.history)),
	}
	if p.capturing {
		badge = page.Badge{Text: "⌨ Sandbox · CAPTURE", Color: "emerald"}
		mode = "capture"
		extra["capturing"] = "true"
	}
	if p.escPending {
		extra["escPending"] = "true"
	}
	extra["mode"] = mode

	at := p.rows.At(len(p.history))
	vt, vb := p.rows.ViewRange(len(p.history))
	if len(p.history) > 0 {
		extra["selectedKey"] = p.history[at].event().Name
	}

	return page.Facts{
		Badge: badge,
		Cursor: page.Cursor{
			At:          at,
			Size:        len(p.history),
			Chrome:      chromeHeight(p.lastH),
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
		},
		Extra: extra,
	}
}

// Do handles page intents and returns requested shell effects.
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.handleCommand(in, s)
	case page.Select:
		p.rows.Select(in.Index, len(p.history))
		p.settleList()
	case page.Click:
		if in.Kind == "row" && len(p.history) > 0 {
			p.rows.Select(in.Index, len(p.history))
			p.settleList()
			if in.Double && !p.capturing {
				return p.bindSelected()
			}
		}
	case page.Wheel:
		if len(p.history) > 0 {
			p.rows.Move(in.Delta, len(p.history))
			p.settleList()
		}
	case page.Settle:
		p.lastW, p.lastH, p.scrolloff = in.W, in.H, in.Scrolloff
		p.settleList()
	}
	return nil
}

func (p *Page) handleCommand(cmd page.Command, s page.Snapshot) []page.Effect {
	switch cmd.Name {
	case "capture_start":
		p.capturing = true
		p.escPending = false
		return []page.Effect{page.Status{Text: "Capture mode · press ANY key to inspect · esc esc (or ctrl+g) to browse"}}
	case "capture_stop":
		p.capturing = false
		p.escPending = false
		return []page.Effect{page.Status{Text: "Browse mode · j/k/gg/G navigate · enter bind · i/c capture"}}
	case "clear":
		p.history = nil
		p.rows.Reset()
		p.escPending = false
		return []page.Effect{page.Status{Text: "Cleared keypress history"}}
	case "bind":
		return p.bindSelected()
	case "record_key":
		var ev KeyEvent
		if err := json.Unmarshal([]byte(cmd.Arg), &ev); err != nil {
			return nil
		}
		return p.recordEvent(ev, s)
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

	if p.capturing {
		if ev.Name == "ctrl+g" {
			p.capturing = false
			p.escPending = false
			return []page.Effect{page.Status{Text: "Browse mode · j/k/gg/G navigate · enter bind · i/c capture"}}
		}
		if ev.Name == "esc" && p.escPending {
			p.capturing = false
			p.escPending = false
			return []page.Effect{page.Status{Text: "Browse mode · j/k/gg/G navigate · enter bind · i/c capture"}}
		}
	}

	now := time.Now()
	if s != nil {
		if ts := s.Now(); !ts.IsZero() {
			now = ts
		}
	}

	entry := newHistoryEntry(ev, now)
	p.history = append([]historyEntry{entry}, p.history...)
	if len(p.history) > maxHistory {
		p.history = p.history[:maxHistory]
	}
	p.rows.Reset()
	p.settleList()

	if p.capturing && ev.Name == "esc" {
		p.escPending = true
		return []page.Effect{page.Status{Text: "Captured esc · press esc again (or ctrl+g) to exit Capture mode"}}
	}
	p.escPending = false

	hexStr := FormatHex(ev.Raw)
	if hexStr != "" {
		return []page.Effect{page.Status{Text: fmt.Sprintf("Captured %s (%s) · esc esc or ctrl+g to browse", ev.Name, hexStr)}}
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Captured %s · esc esc or ctrl+g to browse", ev.Name)}}
}

func (p *Page) bindSelected() []page.Effect {
	ev, ok := p.selectedEvent()
	if !ok {
		return []page.Effect{page.Status{Text: "No captured key selected · press i or c to capture", IsErr: true}}
	}
	return []page.Effect{
		page.Bound{
			Action: BindAction,
			Args:   map[string]any{"key": ev.Name},
		},
	}
}

func (p *Page) selectedEntry() (historyEntry, bool) {
	if len(p.history) == 0 {
		return historyEntry{}, false
	}
	return p.history[p.rows.At(len(p.history))], true
}

func (p *Page) selectedEvent() (KeyEvent, bool) {
	ent, ok := p.selectedEntry()
	if !ok {
		return KeyEvent{}, false
	}
	return ent.event(), true
}

func (p *Page) settleList() {
	if !fits(p.lastW, p.lastH) {
		return
	}
	vis := max(1, p.lastH-chromeHeight(p.lastH))
	p.rows.SettleWithScrolloff(len(p.history), vis, p.scrolloff)
}

func normalizeEventName(ev KeyEvent) string {
	name := normalizeKeySeq(ev.Name)
	if name != "" {
		return name
	}
	if ev.Rune != 0 {
		if ev.Rune == ' ' {
			return "space"
		}
		return string(ev.Rune)
	}
	if len(ev.Raw) > 0 {
		return "raw:" + FormatHex(ev.Raw)
	}
	return ""
}

func normalizeKeySeq(seq string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(seq)), " ")
}

// FormatHex formats raw terminal bytes as lowercase space-separated hex (e.g. "1b 5b 32 36 7e").
func FormatHex(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw)*3 - 1)
	for i, by := range raw {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%02x", by)
	}
	return b.String()
}

// FormatEscaped formats raw terminal bytes as a readable escaped sequence (e.g. "\x1b[26~").
func FormatEscaped(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var b strings.Builder
	for _, by := range raw {
		switch {
		case by == 0x1b:
			b.WriteString(`\x1b`)
		case by == '\r':
			b.WriteString(`\r`)
		case by == '\n':
			b.WriteString(`\n`)
		case by == '\t':
			b.WriteString(`\t`)
		case by == '\\':
			b.WriteString(`\\`)
		case by >= 0x20 && by <= 0x7e:
			b.WriteByte(by)
		default:
			fmt.Fprintf(&b, `\x%02x`, by)
		}
	}
	return b.String()
}

// FormatRune describes a printable rune (e.g. `'a' (U+0061)`). Returns "" when non-printable or zero.
func FormatRune(r rune) string {
	if r == 0 || !unicode.IsPrint(r) {
		return ""
	}
	return fmt.Sprintf("%q (%U)", r, r)
}

// FormatMouse describes mouse event metadata when ev.IsMouse is true.
func FormatMouse(ev KeyEvent) string {
	if !ev.IsMouse {
		return ""
	}
	kind := cmp.Or(ev.MouseKind, "event")
	var parts []string
	parts = append(parts, kind)
	if kind == "press" || kind == "release" {
		parts = append(parts, fmt.Sprintf("btn=%s(%d)", mouseBtnLabel(ev.MouseBtn), ev.MouseBtn))
	}
	parts = append(parts, fmt.Sprintf("pos=(%d,%d)", ev.MouseX, ev.MouseY))
	var mods []string
	if ev.MouseCtrl {
		mods = append(mods, "ctrl")
	}
	if ev.MouseAlt {
		mods = append(mods, "alt")
	}
	if ev.MouseShift {
		mods = append(mods, "shift")
	}
	if len(mods) > 0 {
		parts = append(parts, "mods="+strings.Join(mods, "+"))
	}
	return strings.Join(parts, " · ")
}

func mouseBtnLabel(btn int) string {
	switch btn {
	case 0:
		return "left"
	case 1:
		return "middle"
	case 2:
		return "right"
	default:
		return "other"
	}
}

// matchingBindings queries s.Records("binding") for bindings matching keyName
// (exact matches first, then chord prefix matches).
func matchingBindings(s page.Snapshot, keyName string) []bindingMatch {
	norm := normalizeKeySeq(keyName)
	if s == nil || norm == "" {
		return nil
	}
	prefix := norm + " "
	var out []bindingMatch
	for rec := range s.Records("binding") {
		if rec.BoolProp("archived") {
			continue
		}
		bKey := normalizeKeySeq(rec.StringProp("key"))
		if bKey == "" {
			continue
		}
		exact := bKey == norm
		if !exact && !strings.HasPrefix(bKey, prefix) {
			continue
		}
		enabled := true
		if en, ok := rec.Props["enabled"].(bool); ok {
			enabled = en
		}
		mode := cmp.Or(strings.TrimSpace(rec.StringProp("mode")), "normal")
		action := strings.TrimSpace(rec.StringProp("action"))
		label := cmp.Or(strings.TrimSpace(rec.StringProp("label")), action)
		out = append(out, bindingMatch{
			ID:       rec.ID,
			Key:      bKey,
			Mode:     mode,
			Action:   action,
			When:     strings.TrimSpace(rec.StringProp("when")),
			Label:    label,
			Enabled:  enabled,
			Priority: rec.IntProp("priority"),
			Exact:    exact,
		})
	}
	slices.SortFunc(out, func(a, b bindingMatch) int {
		if a.Exact != b.Exact {
			if a.Exact {
				return -1
			}
			return 1
		}
		if a.Enabled != b.Enabled {
			if a.Enabled {
				return -1
			}
			return 1
		}
		if a.Priority != b.Priority {
			return cmp.Compare(b.Priority, a.Priority)
		}
		return cmp.Or(cmp.Compare(a.Mode, b.Mode), cmp.Compare(a.Action, b.Action), cmp.Compare(a.ID, b.ID))
	})
	return out
}

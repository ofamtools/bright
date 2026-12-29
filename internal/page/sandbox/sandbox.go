// Package sandbox implements the Binding Sandbox page: a live keypress inspector
// and reverse-chronological keypress/chord history that lets users inspect raw
// terminal bytes, decoded key names, and active bindings, then attach any
// captured key to a mode and catalog action via pickers. How it looks is in view.json.
package sandbox

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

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
	seq int
	ev  KeyEvent
	at  time.Time
}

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

// Page holds all private state for the Binding Sandbox & Auditor page.
type Page struct {
	host       *declarative.Host
	capturing  bool
	escPending bool
	history    []historyEntry
	nextSeq    int
	view       int // 0=Capture/History, 1=Key Boxes, 2=Actions
	groupIdx   int // active Prefix/Keyspace group in Key Boxes view
	filter     int // 0=All, 1=Available/Unbound, 2=Used/Bound, 3=Issues
	simPageIdx int
	simNounIdx int
	simModeIdx int
}

// New constructs a Binding Sandbox page starting in live Capture mode.
func New() *Page {
	p := &Page{capturing: true}
	p.host = declarative.New(declarative.Spec{
		View:    viewRaw,
		Arrange: presenter.NewList,
		MinW:    32,
		MinH:    12,
		Chrome:  17,
		Margin:  true,
		Read:    p.read,
		Do:      p.do,
	})
	return p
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
	var out []page.Key
	for _, k := range []struct{ name, cmd string }{
		{"i", "capture_start"}, {"c", "capture_start"}, {"enter", "bind"}, {"x", "clear"}, {"C", "clear"},
		{"tab", "view_next"}, {"backtab", "view_prev"}, {"l", "group_next"}, {"h", "group_prev"},
		{"f", "filter_cycle"}, {"p", "sim_page"}, {"n", "sim_noun"}, {"m", "sim_mode"}, {"u", "unset_toggle"},
	} {
		out = append(out, page.Key{Name: k.name, Mode: "normal", When: "!capturing", EndsCount: true, Intent: page.Command{Name: k.cmd}})
	}
	return out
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

func inspectorHeight(h int) int {
	if h >= 24 {
		return 10
	}
	if h >= 18 {
		return 8
	}
	return 7
}

func chromeHeight(h int) int { return inspectorHeight(h) + 7 }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) { p.host.Draw(c, s) }

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

// Facts describes the page's current state, mode guards, and history cursor.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	hf := p.host.Facts(s)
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

	if ev, ok := p.selectedEvent(); ok {
		extra["selectedKey"] = ev.Name
	}
	_, h := p.host.Size()
	hf.Cursor.Chrome = chromeHeight(h)
	hf.Cursor.InHistory = false
	return page.Facts{
		Badge:  badge,
		Cursor: hf.Cursor,
		Extra:  extra,
	}
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Command:
		return p.handleCommand(in, s), true
	case page.Click:
		if in.Kind != "row" || p.noRows() {
			return nil, true
		}
		return nil, false
	case page.Wheel:
		if p.noRows() {
			return nil, true
		}
		return nil, false
	case page.JumpRoot:
		return nil, true
	}
	return nil, false
}

// noRows is true when the key history is on screen and empty. The other views always have rows.
func (p *Page) noRows() bool { return (p.capturing || p.view == 0) && len(p.history) == 0 }

func (p *Page) handleCommand(cmd page.Command, s page.Snapshot) []page.Effect {
	switch cmd.Name {
	case "capture_start":
		p.capturing = true
		p.escPending = false
		p.view = 0
		return []page.Effect{page.Status{Text: "Capture mode · press ANY key to inspect · esc esc (or ctrl+g) to browse"}}
	case "capture_stop":
		p.capturing = false
		p.escPending = false
		return []page.Effect{page.Status{Text: "Browse mode · tab switch view (Capture/Boxes/Actions) · enter bind · u unset · p/n/m simulate"}}
	case "clear":
		p.history = nil
		p.escPending = false
		p.host.Reset()
		return []page.Effect{page.Status{Text: "Cleared keypress history"}}
	case "bind":
		return p.bindSelected(s)
	case "open":
		if !p.capturing {
			return p.bindSelected(s)
		}
	case "view_next", "view_prev":
		p.view = (p.view + stepDelta(cmd.Name, "view_prev") + 3) % 3
		p.host.Reset()
		return []page.Effect{page.Status{Text: "Sandbox view -> " + []string{"Capture / History", "Key Boxes (Colorful=Available)", "Action View"}[p.view]}}
	case "group_next", "group_prev":
		if p.view != 1 {
			return nil
		}
		groups := audit.BuildGroups(audit.LoadBindings(s), p.simContext())
		if len(groups) == 0 {
			return nil
		}
		p.groupIdx = (p.groupIdx + stepDelta(cmd.Name, "group_prev") + len(groups)) % len(groups)
		p.host.Reset()
		g := groups[p.groupIdx]
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s · %d available / %d used", g.Label, g.Free, g.Used)}}
	case "filter_cycle":
		p.filter = (p.filter + 1) % 4
		p.host.Reset()
		return []page.Effect{page.Status{Text: "Filter -> " + []string{"All", "Available / Unbound", "Used / Bound", "Clashes / Warns"}[p.filter]}}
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
		return p.unsetSelected(s)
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

	p.nextSeq++
	entry := historyEntry{seq: p.nextSeq, ev: ev, at: now}
	p.history = append([]historyEntry{entry}, p.history...)
	if len(p.history) > maxHistory {
		p.history = p.history[:maxHistory]
	}
	p.host.Reset()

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

func (p *Page) bindSelected(s page.Snapshot) []page.Effect {
	switch p.view {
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
	default:
		ev, ok := p.selectedEvent()
		if !ok {
			return []page.Effect{page.Status{Text: "No captured key selected · press i or c to capture", IsErr: true}}
		}
		return []page.Effect{page.Bound{Action: BindAction, Args: map[string]any{"key": ev.Name}}}
	}
}

func (p *Page) unsetSelected(s page.Snapshot) []page.Effect {
	var targetID, targetKey, targetAction string
	enabled := true
	switch p.view {
	case 1:
		if sl, ok := p.selectedSlot(s); ok && len(sl.Matches) > 0 {
			b := sl.Matches[0]
			targetID, targetKey, targetAction, enabled = b.ID, b.Key, b.Action, b.Enabled
		}
	case 2:
		if act, ok := p.selectedAction(s); ok && len(act.BindingIDs) > 0 {
			targetID, targetKey, targetAction = act.BindingIDs[0], strings.Join(act.Keys, ","), act.ID
		}
	default:
		if ev, ok := p.selectedEvent(); ok {
			if ms := matchingBindings(s, ev.Name); len(ms) > 0 {
				targetID, targetKey, targetAction, enabled = ms[0].ID, ms[0].Key, ms[0].Action, ms[0].Enabled
			}
		}
	}
	if targetID == "" {
		return []page.Effect{page.Status{Text: "Slot is already unbound"}}
	}
	next, verb := !enabled, "Unset"
	if next {
		verb = "Re-enabled"
	}
	return []page.Effect{
		page.Patch{Ref: domain.Ref{Kind: "binding", ID: targetID}, Props: map[string]any{"enabled": next}, Status: true, Action: "binding.toggle"},
		page.Status{Text: fmt.Sprintf("%s %s (%s)", verb, targetKey, targetAction)},
	}
}

func (p *Page) selectedSlot(s page.Snapshot) (audit.Slot, bool) {
	_, slots := audit.FilterSlots(s, p.simContext(), p.groupIdx, p.filter)
	if len(slots) == 0 {
		return audit.Slot{}, false
	}
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(slots) {
		return slots[i], true
	}
	return slots[0], true
}

func (p *Page) selectedAction(s page.Snapshot) (audit.ActionRow, bool) {
	rows := audit.FilterActions(s, p.filter)
	if len(rows) == 0 {
		return audit.ActionRow{}, false
	}
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(rows) {
		return rows[i], true
	}
	return rows[0], true
}

func (p *Page) selectedEntry() (historyEntry, bool) {
	if len(p.history) == 0 {
		return historyEntry{}, false
	}
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.history) {
		return p.history[i], true
	}
	return p.history[0], true
}

func (p *Page) selectedEvent() (KeyEvent, bool) {
	ent, ok := p.selectedEntry()
	if !ok {
		return KeyEvent{}, false
	}
	return ent.ev, true
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	if !p.capturing && p.view == 1 {
		return p.readBoxes(s)
	}
	if !p.capturing && p.view == 2 {
		return p.readActions(s)
	}
	bindCache := map[string][]bindingMatch{}
	getMatches := func(name string) []bindingMatch {
		if m, ok := bindCache[name]; ok {
			return m
		}
		m := matchingBindings(s, name)
		bindCache[name] = m
		return m
	}

	lines := make([]declarative.Line, len(p.history))
	for i, ent := range p.history {
		ev := ent.ev
		latest := i == 0
		lines[i] = declarative.Line{
			Key: strconv.Itoa(ent.seq),
			Values: func() []value.Field {
				hexStr := cmp.Or(FormatHex(ev.Raw), "—")
				badgeText, badgeTone := summarizeBindingBadge(getMatches(ev.Name))
				return []value.Field{
					declarative.Flag("latest", latest),
					declarative.Toned("time", ent.at.Format("15:04:05"), "muted"),
					declarative.Toned("key", ev.Name, "cyan"),
					declarative.Toned("hex", hexStr, "dim"),
					declarative.Toned("binding", badgeText, badgeTone),
				}
			},
		}
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.values(s, getMatches) },
	}
}

func (p *Page) readBoxes(s page.Snapshot) declarative.Reading {
	g, slots := audit.FilterSlots(s, p.simContext(), p.groupIdx, p.filter)
	lines := make([]declarative.Line, len(slots))
	for i, sl := range slots {
		lines[i] = declarative.Line{Key: "slot:" + sl.Key, Values: func() []value.Field { return audit.SlotLineValues(sl) }}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			out := audit.BoxHeaderValues(g, p.simLabel())
			sl, ok := p.selectedSlot(s)
			if !ok {
				return out
			}
			ev := audit.Simulate(audit.LoadBindings(s), sl.Key, p.simContext())
			out = append(out,
				declarative.Text("inspKey", sl.Key), declarative.Flag("hasTs", false),
				declarative.Toned("inspRaw", ev.StatusText, audit.EvalTone(ev)),
				declarative.Toned("inspDetails", fmt.Sprintf("Context %s · enter set/rebind · u unset/toggle", cmp.Or(p.simLabel(), "all")), "dim"),
			)
			for i := 0; i < len(sl.Matches) && i < 5; i++ {
				m := sl.Matches[i]
				out = append(out, declarative.Flag(fmt.Sprintf("hasB%d", i), true),
					bindingLineWords(fmt.Sprintf("bind%d", i), bindingMatch{ID: m.ID, Key: m.Key, Mode: m.Mode, Action: m.Action, When: m.When, Enabled: m.Enabled, Exact: true}))
			}
			if len(sl.Matches) == 0 {
				out = append(out, declarative.Flag("hasB0", true), declarative.Toned("bind0", "✦ AVAILABLE slot — press Enter to bind an action here", "emerald"))
			}
			return out
		},
	}
}

func (p *Page) readActions(s page.Snapshot) declarative.Reading {
	rows := audit.FilterActions(s, p.filter)
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		lines[i] = declarative.Line{Key: "act:" + r.ID, Values: func() []value.Field { return audit.ActionLineValues(r) }}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			act, ok := p.selectedAction(s)
			return audit.ActionHeaderValues(len(rows), act, ok)
		},
	}
}

func (p *Page) values(s page.Snapshot, getMatches func(string) []bindingMatch) []value.Field {
	w, h := p.host.Size()
	contentW := max(20, w-6)

	modeBadge := " ◆ BROWSE "
	hint := "tab Boxes/Actions · enter bind · u unset · p/n/m sim · i capture"
	if sim := p.simLabel(); sim != "" {
		modeBadge = " ◆ BROWSE · " + sim + " "
	}
	if p.capturing {
		hint = "Press ANY key to inspect · esc esc or ctrl+g to browse"
		if p.escPending {
			modeBadge = " ● CAPTURE · press esc again or ctrl+g to browse "
		} else {
			modeBadge = " ● CAPTURE "
		}
	}
	countLabel := fmt.Sprintf("%d/%d keys", len(p.history), maxHistory)
	if len([]rune(modeBadge))+2+len(countLabel)+2+len(hint) > contentW {
		hint = ""
	} else if pad := len(hint) - len([]rune(hint)); pad > 0 {
		hint += strings.Repeat(" ", pad)
	}

	inspTitle := " Live Key Inspector "
	if !p.capturing && len(p.history) > 0 {
		inspTitle = " Live Key Inspector (selected history entry) "
	}

	bindColX := 2 + 10 + 18 + 22
	if contentW < 64 {
		bindColX = 2 + 10 + 14 + 16
	}
	out := []value.Field{
		declarative.Flag("capturing", p.capturing),
		declarative.Flag("escPending", p.escPending),
		declarative.Text("modeBadge", modeBadge),
		declarative.Text("countLabel", countLabel),
		declarative.Text("hint", hint),
		declarative.Text("inspTitle", inspTitle),
		declarative.Flag("showBindCol", contentW-bindColX > 6),
	}

	ent, ok := p.selectedEntry()
	if !ok {
		return out
	}

	ev := ent.ev
	inW := max(8, contentW-4)
	valW := max(8, inW-10)
	ts := ent.at.Format("15:04:05.000")
	hasTs := valW > len(ts)+4

	out = append(out,
		declarative.Text("inspKey", ev.Name),
		declarative.Text("inspTs", ts),
		declarative.Flag("hasTs", hasTs),
		inspRawWords(ev),
		p.inspDetailWithSim(ev, s),
	)

	matches := getMatches(ev.Name)
	availRows := max(0, inspectorHeight(h)-5)
	if len(matches) == 0 {
		out = append(out,
			declarative.Flag("hasB0", true),
			declarative.Toned("bind0", fmt.Sprintf("None match %q · press esc esc (or ctrl+g) then Enter to bind", ev.Name), "muted"),
		)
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
		out = append(out,
			declarative.Flag(fmt.Sprintf("hasB%d", slot), true),
			bindingLineWords(fmt.Sprintf("bind%d", slot), matches[i]),
		)
		slot++
	}
	if overflow > 0 && slot < 5 {
		out = append(out,
			declarative.Flag(fmt.Sprintf("hasB%d", slot), true),
			declarative.Toned(fmt.Sprintf("bind%d", slot), fmt.Sprintf("+%d more matching binding(s)", overflow), "muted"),
		)
	}
	return out
}

func inspRawWords(ev KeyEvent) value.Field {
	hexStr := FormatHex(ev.Raw)
	if hexStr == "" {
		return declarative.Toned("inspRaw", "— (synthetic key without raw bytes)", "muted")
	}
	words := []declarative.Word{{Text: hexStr, Tone: "text", Bold: true}}
	if escStr := FormatEscaped(ev.Raw); escStr != "" {
		words = append(words,
			declarative.Word{Text: "  ·  ", Tone: "muted", Cut: true},
			declarative.Word{Text: escStr, Tone: "amber"},
		)
	}
	return declarative.Words("inspRaw", words...)
}

func (p *Page) inspDetailWithSim(ev KeyEvent, s page.Snapshot) value.Field {
	if sim := p.simLabel(); sim != "" {
		res := audit.Simulate(audit.LoadBindings(s), ev.Name, p.simContext())
		return declarative.Words("inspDetails",
			declarative.Word{Text: sim + " would run: ", Tone: "muted", Cut: true},
			declarative.Word{Text: res.StatusText, Tone: audit.EvalTone(res), Bold: true},
		)
	}
	return inspDetailWords(ev)
}

func inspDetailWords(ev KeyEvent) value.Field {
	runeStr := FormatRune(ev.Rune)
	mouseStr := FormatMouse(ev)
	switch {
	case runeStr != "" && mouseStr != "":
		return declarative.Words("inspDetails",
			declarative.Word{Text: "Rune " + runeStr, Tone: "emerald"},
			declarative.Word{Text: "  ·  ", Tone: "muted", Cut: true},
			declarative.Word{Text: "Mouse " + mouseStr, Tone: "violet"},
		)
	case runeStr != "":
		return declarative.Toned("inspDetails", "Rune "+runeStr, "emerald")
	case mouseStr != "":
		return declarative.Toned("inspDetails", "Mouse "+mouseStr, "violet")
	default:
		return declarative.Toned("inspDetails", "Special / non-printable key sequence", "dim")
	}
}

func bindingLineWords(prop string, m bindingMatch) value.Field {
	enText, enTone := "[ON] ", "emerald"
	if !m.Enabled {
		enText, enTone = "[OFF] ", "rose"
	}
	modeTone := "accent"
	if strings.HasPrefix(m.Mode, "minor.") {
		modeTone = "amber"
	}
	words := []declarative.Word{
		{Text: enText, Tone: enTone, Bold: true, Cut: true},
		{Text: m.Mode, Tone: modeTone, Bold: true},
		{Text: " -> ", Tone: "muted", Cut: true},
		{Text: m.Action, Tone: "text", Bold: true},
	}
	if !m.Exact {
		words = append(words, declarative.Word{Text: "  (chord: " + m.Key + ")", Tone: "blue"})
	}
	if m.When != "" {
		words = append(words,
			declarative.Word{Text: "  when: ", Tone: "muted", Cut: true},
			declarative.Word{Text: m.When, Tone: "dim"},
		)
	}
	return declarative.Words(prop, words...)
}

func summarizeBindingBadge(matches []bindingMatch) (string, string) {
	if len(matches) == 0 {
		return "unbound", "muted"
	}
	first := matches[0]
	if !first.Exact {
		return fmt.Sprintf("chord prefix (%d)", len(matches)), "blue"
	}
	tone, prefix := "emerald", ""
	if !first.Enabled {
		tone, prefix = "rose", "[OFF] "
	} else if strings.HasPrefix(first.Mode, "minor.") {
		tone = "amber"
	}
	text := fmt.Sprintf("%s%s -> %s", prefix, first.Mode, first.Action)
	if len(matches) > 1 {
		text += fmt.Sprintf(" (+%d)", len(matches)-1)
	}
	return text, tone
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

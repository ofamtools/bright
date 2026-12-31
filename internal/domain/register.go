package domain

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// RegisterKind classifies what a Vim-style register holds.
type RegisterKind string

const (
	RegisterText       RegisterKind = "text"
	RegisterRecord     RegisterKind = "record"
	RegisterAttachment RegisterKind = "attachment"
	RegisterFile       RegisterKind = "file"
)

// Special register names matching Vim conventions plus Mabuchii's attachment register.
const (
	RegUnnamed    = "\"" // "" — most recent yank, delete, or captured attachment
	RegYank       = "0"  // "0 — most recent explicit yank
	RegAttachment = "@"  // "@ — most recent captured or yanked attachment/file
	RegClipboard  = "+"  // "+ — OS system clipboard (live)
	RegSelection  = "*"  // "* — alias for OS system clipboard
	RegBlackHole  = "_"  // "_ — discards writes

	// RegistersSetting turns off all registers but the unnamed one.
	RegistersSetting = "ui.registers_enabled"
)

// RegisterEntry is an immutable value object stored in one register slot.
type RegisterEntry struct {
	Name      string       `json:"name"`
	Kind      RegisterKind `json:"kind"`
	Text      string       `json:"text"`
	Token     string       `json:"token,omitempty"`
	Label     string       `json:"label,omitempty"`
	Record    *Record      `json:"record,omitempty"`
	UpdatedAt time.Time    `json:"updatedAt,omitempty"`
}

// IsEmpty reports whether the entry has no pasteable content.
func (e RegisterEntry) IsEmpty() bool {
	return e.Text == "" && e.Token == "" && e.Record == nil
}

// InsertText returns the text to insert into a textbox (attachment @path token when available).
func (e RegisterEntry) InsertText() string {
	if e.Token != "" {
		return e.Token
	}
	return e.Text
}

// Preview returns a single-line human-readable summary suitable for pickers and toasts.
func (e RegisterEntry) Preview() string {
	if s := strings.TrimSpace(e.Label); s != "" {
		return s
	}
	raw := cmp.Or(strings.TrimSpace(e.Token), strings.TrimSpace(e.Text))
	if raw == "" && e.Record != nil {
		raw = e.Record.Title()
	}
	raw = strings.Join(strings.Fields(raw), " ")
	if len([]rune(raw)) > 72 {
		return string([]rune(raw)[:71]) + "…"
	}
	return raw
}

// Clone returns a deep copy of the register entry.
func (e RegisterEntry) Clone() RegisterEntry {
	cp := e
	if e.Record != nil {
		rec := e.Record.Clone()
		cp.Record = &rec
	}
	return cp
}

// IsValidRegister reports whether name is a supported single-character register name.
func IsValidRegister(name string) bool {
	if len(name) != 1 {
		return false
	}
	c := name[0]
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch name {
	case RegUnnamed, RegAttachment, RegClipboard, RegSelection, RegBlackHole:
		return true
	}
	return false
}

// NormalizeRegisterName returns the canonical storage slot name and whether writes append.
// Uppercase letters A-Z target lowercase a-z in append mode (Vim convention).
func NormalizeRegisterName(raw string) (slot string, appendMode bool, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return RegUnnamed, false, true
	}
	if len(raw) == 2 && raw[0] == '"' {
		raw = raw[1:]
	}
	if !IsValidRegister(raw) {
		return "", false, false
	}
	c := raw[0]
	if c >= 'A' && c <= 'Z' {
		return string(c - 'A' + 'a'), true, true
	}
	if raw == RegSelection {
		return RegClipboard, false, true
	}
	return raw, false, true
}

// FormatRegisterName formats a slot name in Vim notation (e.g. `"@`, `"0`, `"a`, `""`).
func FormatRegisterName(slot string) string {
	if slot == "" || slot == RegUnnamed {
		return `""`
	}
	return `"` + slot
}

// RegisterDescription explains the role of a register slot in plain words.
func RegisterDescription(slot string) string {
	switch slot {
	case "", RegUnnamed:
		return "unnamed · latest yank or attachment"
	case RegAttachment:
		return "attachment · latest pasted or yanked file/image"
	case RegYank:
		return "yank · most recent explicit yank"
	case RegClipboard, RegSelection:
		return "clipboard · live OS system clipboard"
	case RegBlackHole:
		return "black hole · discards writes"
	default:
		if len(slot) == 1 && slot[0] >= '1' && slot[0] <= '9' {
			return "history #" + slot
		}
		return "named register"
	}
}

// RegisterBank is a strictly encapsulated Vim-like register store with zero exported fields.
type RegisterBank struct {
	slots map[string]RegisterEntry
}

// NewRegisterBank creates an initialized empty RegisterBank.
func NewRegisterBank() *RegisterBank {
	return &RegisterBank{slots: map[string]RegisterEntry{}}
}

func (b *RegisterBank) ensure() {
	if b.slots == nil {
		b.slots = map[string]RegisterEntry{}
	}
}

// Get returns the entry stored in register raw, if present.
func (b *RegisterBank) Get(raw string) (RegisterEntry, bool) {
	if b == nil {
		return RegisterEntry{}, false
	}
	slot, _, ok := NormalizeRegisterName(raw)
	if !ok || slot == RegBlackHole {
		return RegisterEntry{}, false
	}
	e, found := b.slots[slot]
	if !found || e.IsEmpty() {
		return RegisterEntry{}, false
	}
	return e.Clone(), true
}

// Store records a yank or capture into the appropriate registers:
//   - Always updates unnamed ("") unless target is black hole ("_").
//   - Updates yank ("0") and shifts history ring ("1".."9") when entry differs from "1".
//   - Updates attachment register ("@") whenever Kind is attachment or file.
//   - Updates explicit named register ("a".."z" or append "A".."Z") when requested.
func (b *RegisterBank) Store(target string, entry RegisterEntry) RegisterEntry {
	b.ensure()
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = time.Now().UTC()
	}
	if entry.Kind == "" {
		entry.Kind = RegisterText
	}
	slot, appendMode, ok := NormalizeRegisterName(target)
	if !ok {
		slot = RegUnnamed
	}
	if slot == RegBlackHole {
		entry.Name = RegBlackHole
		return entry.Clone()
	}

	e := entry.Clone()
	if appendMode {
		if prev, exists := b.slots[slot]; exists && !prev.IsEmpty() {
			sep := "\n"
			if prev.Kind == RegisterAttachment || prev.Kind == RegisterFile || e.Kind == RegisterAttachment || e.Kind == RegisterFile {
				sep = " "
			}
			e.Text = strings.TrimRight(prev.Text, "\n") + sep + e.Text
			if prev.Token != "" || e.Token != "" {
				e.Token = strings.TrimSpace(prev.InsertText()) + " " + strings.TrimSpace(e.InsertText())
			}
			e.Record = nil
			e.Label = cmp.Or(prev.Label, prev.Preview()) + " + " + cmp.Or(e.Label, e.Preview())
		}
	}

	e.Name = slot
	if slot != RegUnnamed && slot != RegClipboard {
		b.slots[slot] = e.Clone()
	}

	// Unnamed register always tracks latest non-black-hole write.
	unnamed := e.Clone()
	unnamed.Name = RegUnnamed
	b.slots[RegUnnamed] = unnamed

	// Attachment & file captures always update the dedicated "@ register.
	if e.Kind == RegisterAttachment || e.Kind == RegisterFile {
		att := e.Clone()
		att.Name = RegAttachment
		b.slots[RegAttachment] = att
	}

	// Update "0 (latest yank) and shift numbered history "1".."9".
	if slot == RegUnnamed || slot == RegYank || slot == RegAttachment || (len(slot) == 1 && slot[0] >= 'a' && slot[0] <= 'z') {
		y0 := e.Clone()
		y0.Name = RegYank
		b.slots[RegYank] = y0
		b.pushHistory(e)
	}
	return e.Clone()
}

// StoreOnly keeps an entry in the unnamed register alone, for when registers are switched off.
// The other slots stay as they are until registers are on again.
func (b *RegisterBank) StoreOnly(entry RegisterEntry) RegisterEntry {
	b.ensure()
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = time.Now().UTC()
	}
	entry.Kind = cmp.Or(entry.Kind, RegisterText)
	entry.Name = RegUnnamed
	b.slots[RegUnnamed] = entry.Clone()
	return entry.Clone()
}

func (b *RegisterBank) pushHistory(entry RegisterEntry) {
	if prev, ok := b.slots["1"]; ok && prev.Kind == entry.Kind && prev.InsertText() == entry.InsertText() {
		// Refresh timestamp/metadata in place without duplicating identical consecutive entries.
		e := entry.Clone()
		e.Name = "1"
		b.slots["1"] = e
		return
	}
	for i := 9; i >= 2; i-- {
		src := string(rune('0' + i - 1))
		dst := string(rune('0' + i))
		if prev, ok := b.slots[src]; ok {
			moved := prev.Clone()
			moved.Name = dst
			b.slots[dst] = moved
		}
	}
	first := entry.Clone()
	first.Name = "1"
	b.slots["1"] = first
}

// Clear clears one register (when raw != "") or all registers (when raw == "").
func (b *RegisterBank) Clear(raw string) {
	if b == nil {
		return
	}
	if strings.TrimSpace(raw) == "" {
		b.slots = map[string]RegisterEntry{}
		return
	}
	slot, _, ok := NormalizeRegisterName(raw)
	if !ok {
		return
	}
	delete(b.slots, slot)
}

// List returns all populated registers in deterministic Vim display order:
// "@ (attachment), "" (unnamed), "0 (yank), "a.."z (named), "1.."9 (history).
func (b *RegisterBank) List() []RegisterEntry {
	if b == nil || len(b.slots) == 0 {
		return nil
	}
	priority := func(name string) int {
		switch name {
		case RegAttachment:
			return 0
		case RegUnnamed:
			return 1
		case RegYank:
			return 2
		case RegClipboard:
			return 3
		}
		if len(name) == 1 && name[0] >= 'a' && name[0] <= 'z' {
			return 10 + int(name[0]-'a')
		}
		if len(name) == 1 && name[0] >= '1' && name[0] <= '9' {
			return 50 + int(name[0]-'1')
		}
		return 99
	}
	out := make([]RegisterEntry, 0, len(b.slots))
	for _, e := range b.slots {
		if e.IsEmpty() {
			continue
		}
		out = append(out, e.Clone())
	}
	slices.SortFunc(out, func(a, c RegisterEntry) int {
		if pa, pc := priority(a.Name), priority(c.Name); pa != pc {
			return cmp.Compare(pa, pc)
		}
		return cmp.Compare(a.Name, c.Name)
	})
	return out
}

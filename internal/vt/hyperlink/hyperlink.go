// Package hyperlink implements OSC 8 terminal hyperlink parsing, formatting,
// interning, compaction, and compact sparse wire encoding.
package hyperlink

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"unicode/utf8"
)

// Link is an immutable OSC 8 terminal hyperlink attached to one or more cells.
type Link struct {
	URI    string `json:"uri"`
	Params string `json:"params,omitempty"`
}

// Empty reports whether the link carries no URI.
func (l Link) Empty() bool { return l.URI == "" }

// Valid reports whether the link has a non-empty URI and contains nothing that could
// break OSC 8 framing: no control characters, no invalid UTF-8, and no ';' in its params.
func (l Link) Valid() bool {
	return l.URI != "" && safeText(l.URI) && safeText(l.Params) && !strings.Contains(l.Params, ";")
}

// safeText rejects invalid UTF-8 first: ranging over it would turn a raw C1 byte into U+FFFD.
func safeText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	return true
}

// ParseOSC8 parses the payload after "8;" in an OSC 8 sequence ("params;uri").
// An empty URI returns (Link{}, true) to signal closing the active hyperlink.
// Malformed sequences or payloads containing control characters return (Link{}, false).
func ParseOSC8(payload string) (Link, bool) {
	params, uri, ok := strings.Cut(payload, ";")
	if !ok {
		return Link{}, false
	}
	if !safeText(params) || !safeText(uri) {
		return Link{}, false
	}
	if uri == "" {
		return Link{}, true
	}
	return Link{URI: uri, Params: params}, true
}

// WriteOSC8 writes an OSC 8 open or close sequence (using ST ESC \) into b.
// An empty or invalid Link writes the OSC 8 close sequence.
func WriteOSC8(b *bytes.Buffer, l Link) {
	if !l.Valid() {
		b.WriteString("\x1b]8;;\x1b\\")
		return
	}
	b.WriteString("\x1b]8;")
	b.WriteString(l.Params)
	b.WriteByte(';')
	b.WriteString(l.URI)
	b.WriteString("\x1b\\")
}

// Table interns Link values to compact 1-based uint32 IDs (0 means no link).
// Zero exported fields.
type Table struct {
	items []Link
	index map[Link]uint32
}

// Len returns the number of interned links currently held by the table.
func (t *Table) Len() int { return len(t.items) }

// Intern returns a stable 1-based ID for l, or 0 if l is empty or invalid.
func (t *Table) Intern(l Link) uint32 {
	if !l.Valid() {
		return 0
	}
	if id, ok := t.index[l]; ok {
		return id
	}
	if t.index == nil {
		t.index = make(map[Link]uint32)
	}
	t.items = append(t.items, l)
	id := uint32(len(t.items))
	t.index[l] = id
	return id
}

// Lookup resolves a 1-based link ID.
func (t *Table) Lookup(id uint32) (Link, bool) {
	if id == 0 || int(id) > len(t.items) {
		return Link{}, false
	}
	l := t.items[id-1]
	if !l.Valid() {
		return Link{}, false
	}
	return l, true
}

// All returns a shallow copy of all interned links in 1-based ID order, or nil if empty.
func (t *Table) All() []Link {
	if len(t.items) == 0 {
		return nil
	}
	out := make([]Link, len(t.items))
	copy(out, t.items)
	return out
}

// Reset clears all entries while retaining backing storage for reuse.
func (t *Table) Reset() {
	t.items = t.items[:0]
	clear(t.index)
}

// Load replaces the table with links, preserving their 1-based positional IDs.
func (t *Table) Load(links []Link) {
	t.Reset()
	if len(links) == 0 {
		return
	}
	if t.index == nil {
		t.index = make(map[Link]uint32, len(links))
	}
	t.items = append(t.items, links...)
	for i, l := range t.items {
		if l.Valid() {
			if _, exists := t.index[l]; !exists {
				t.index[l] = uint32(i + 1)
			}
		}
	}
}

// Extract gathers only the links referenced during visit in deterministic first-seen order
// and passes a remap function that converts each source ID into a compact 1-based ID.
// It does not mutate the table and performs zero allocations when no referenced links exist.
func (t *Table) Extract(visit func(remap func(uint32) uint32)) []Link {
	if len(t.items) == 0 {
		return nil
	}
	var seen []uint32
	var out []Link
	visit(func(id uint32) uint32 {
		if id == 0 || int(id) > len(t.items) {
			return 0
		}
		if seen == nil {
			seen = make([]uint32, len(t.items)+1)
		}
		if mapped := seen[id]; mapped != 0 {
			return mapped
		}
		l := t.items[id-1]
		if !l.Valid() {
			return 0
		}
		out = append(out, l)
		mapped := uint32(len(out))
		seen[id] = mapped
		return mapped
	})
	return out
}

// Compact drops unreferenced links and rewrites visited IDs in place.
func (t *Table) Compact(visit func(remap func(uint32) uint32)) {
	kept := t.Extract(visit)
	t.Load(kept)
}

// RemapInto interns every link in src and writes the 1-based mapping into dst
// (dst[0] == 0, dst[i+1] == t.Intern(src[i])), reusing dst's capacity when possible.
func (t *Table) RemapInto(dst []uint32, src []Link) []uint32 {
	need := len(src) + 1
	if cap(dst) < need {
		dst = make([]uint32, need)
	} else {
		dst = dst[:need]
	}
	dst[0] = 0
	for i, l := range src {
		dst[i+1] = t.Intern(l)
	}
	return dst
}

// State is a compact serializable snapshot of all OSC 8 hyperlinks across a terminal's
// primary grid, alternate grid, scrollback ring, and active pen.
type State struct {
	Links      []Link         `json:"links,omitempty"`
	Active     uint32         `json:"active,omitempty"`
	Cells      string         `json:"cells,omitempty"`
	AltCells   string         `json:"altCells,omitempty"`
	Scrollback map[int]string `json:"scrollback,omitempty"`
}

// Export captures referenced links from active, primary, alt, and scrollback grids without
// mutating t. Returns nil when no links are present.
func (t *Table) Export(
	active uint32,
	cellsN int, cellAt func(int) uint32,
	altN int, altAt func(int) uint32,
	sbRows int, sbRowLen func(int) int, sbAt func(row, col int) uint32,
) *State {
	if len(t.items) == 0 {
		return nil
	}
	st := &State{}
	st.Links = t.Extract(func(remap func(uint32) uint32) {
		st.Active = remap(active)
		st.Cells = EncodeRuns(cellsN, func(i int) uint32 { return remap(cellAt(i)) })
		st.AltCells = EncodeRuns(altN, func(i int) uint32 { return remap(altAt(i)) })
		for r := 0; r < sbRows; r++ {
			if enc := EncodeRuns(sbRowLen(r), func(c int) uint32 { return remap(sbAt(r, c)) }); enc != "" {
				if st.Scrollback == nil {
					st.Scrollback = make(map[int]string)
				}
				st.Scrollback[r] = enc
			}
		}
	})
	if len(st.Links) == 0 {
		return nil
	}
	return st
}

// Restore loads st into t, populates primary/alt/scrollback cell links, and returns the
// restored active link ID (0 if none or invalid).
func (t *Table) Restore(
	st *State,
	cellsN int, setCell func(int, uint32),
	altN int, setAlt func(int, uint32),
	sbStart, sbCount int, sbRowLen func(int) int, setSB func(row, col int, id uint32),
) uint32 {
	if st == nil || len(st.Links) == 0 {
		t.Reset()
		return 0
	}
	t.Load(st.Links)
	_ = DecodeRuns(st.Cells, cellsN, setCell)
	_ = DecodeRuns(st.AltCells, altN, setAlt)
	for i := 0; i < sbCount; i++ {
		if enc := st.Scrollback[sbStart+i]; enc != "" {
			_ = DecodeRuns(enc, sbRowLen(i), func(c int, id uint32) { setSB(i, c, id) })
		}
	}
	if _, ok := t.Lookup(st.Active); ok {
		return st.Active
	}
	return 0
}

const runBytes = 12

// EncodeRuns packs contiguous runs of non-zero link IDs over 0..n-1 into a compact
// base64 string (12 bytes per run: start, count, linkID). Returns "" when all IDs are 0.
func EncodeRuns(n int, linkAt func(i int) uint32) string {
	var buf []byte
	for i := 0; i < n; {
		id := linkAt(i)
		if id == 0 {
			i++
			continue
		}
		start := i
		i++
		for i < n && linkAt(i) == id {
			i++
		}
		off := len(buf)
		buf = append(buf, make([]byte, runBytes)...)
		binary.LittleEndian.PutUint32(buf[off:], uint32(start))
		binary.LittleEndian.PutUint32(buf[off+4:], uint32(i-start))
		binary.LittleEndian.PutUint32(buf[off+8:], id)
	}
	if len(buf) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// DecodeRuns unpacks base64 link runs encoded by EncodeRuns and applies them via setLink.
func DecodeRuns(b64 string, n int, setLink func(i int, id uint32)) error {
	if b64 == "" || n <= 0 {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return err
	}
	count := len(raw) / runBytes
	for r := 0; r < count; r++ {
		off := r * runBytes
		start := uint64(binary.LittleEndian.Uint32(raw[off:]))
		length := uint64(binary.LittleEndian.Uint32(raw[off+4:]))
		id := binary.LittleEndian.Uint32(raw[off+8:])
		if id == 0 || start >= uint64(n) || length == 0 {
			continue
		}
		end := start + length
		if end > uint64(n) {
			end = uint64(n)
		}
		for i := int(start); i < int(end); i++ {
			setLink(i, id)
		}
	}
	return nil
}

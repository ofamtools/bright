// Package searchbox is the `/` search text and unified filter mode state of a page that keeps its own.
package searchbox

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/textedit"
)

const (
	// OpCycleMode cycles to the next applicable filter_mode record.
	OpCycleMode = "cycle-mode"
	// OpSetModePrefix sets an explicit filter mode ID when passed as page.Search{Op: "set-mode:<id>"}.
	OpSetModePrefix = "set-mode:"
)

// Box holds a page-local search buffer and its active FilterModeSpec ID.
type Box struct {
	buf        *textedit.Buffer
	modeID     string
	targetKind string
}

func New() *Box { return &Box{buf: textedit.New("")} }

// Do reports whether the text or filter mode was edited, so that the page can go back to its first row.
// Clearing it or pasting into it is not such an edit.
func (b *Box) Do(in page.Search) bool {
	return b.DoForKind(in, nil, b.targetKind)
}

// DoForKind applies in using the live snapshot's applicable filter_mode records for targetKind.
func (b *Box) DoForKind(in page.Search, s page.Snapshot, targetKind string) bool {
	if targetKind != "" {
		b.targetKind = targetKind
	}
	switch {
	case in.Rune != 0:
		b.buf.TypeRune(in.Rune)
		return true
	case in.Paste != "":
		b.buf.InsertText(in.Paste)
		return false
	case in.Op == "clear":
		b.buf.Clear()
		return false
	case in.Op == "newline":
		return false
	case in.Op == OpCycleMode:
		b.CycleMode(s, b.targetKind)
		return true
	case strings.HasPrefix(in.Op, OpSetModePrefix):
		b.modeID = strings.TrimSpace(strings.TrimPrefix(in.Op, OpSetModePrefix))
		return true
	}
	return b.buf.ApplyReadline(in.Op)
}

func (b *Box) Text() string { return b.buf.String() }

// ModeID returns the explicitly selected filter_mode ID, or "" for default.
func (b *Box) ModeID() string { return b.modeID }

// SetMode sets an explicit filter_mode ID (empty restores the default mode).
func (b *Box) SetMode(id string) { b.modeID = strings.TrimSpace(id) }

// TargetKind returns the noun kind last associated with this search box.
func (b *Box) TargetKind() string { return b.targetKind }

// SetTargetKind sets the noun kind used to resolve target-specific filter modes.
func (b *Box) SetTargetKind(kind string) { b.targetKind = strings.TrimSpace(kind) }

// ApplicableModes returns the enabled FilterModeSpecs applicable to targetKind.
func (b *Box) ApplicableModes(s page.Snapshot, targetKind string) []domain.FilterModeSpec {
	var recs []domain.Record
	if s != nil {
		recs = s.Latest("filter_mode", 200)
	}
	return domain.ApplicableFilterModes(recs, targetKind)
}

// ActiveMode resolves the active FilterModeSpec for targetKind.
func (b *Box) ActiveMode(s page.Snapshot, targetKind string) domain.FilterModeSpec {
	modes := b.ApplicableModes(s, targetKind)
	return domain.ResolveFilterMode(modes, b.modeID)
}

// CycleMode advances to the next applicable FilterModeSpec for targetKind and persists its ID.
func (b *Box) CycleMode(s page.Snapshot, targetKind string) domain.FilterModeSpec {
	modes := b.ApplicableModes(s, targetKind)
	next := domain.CycleFilterMode(modes, b.modeID)
	b.modeID = next.ID
	return next
}

// Matcher compiles a unified domain.FilterMatcher for the current text and active mode.
func (b *Box) Matcher(s page.Snapshot, targetKind string) domain.FilterMatcher {
	return domain.CompileFilterMode(b.ActiveMode(s, targetKind), b.buf.String())
}

// HighlightEnabled reports whether match highlighting is enabled via ui.filter_highlight (default true).
func (b *Box) HighlightEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.filter_highlight", true)
}

// Facts describes the box to the shell, which draws it.
func (b *Box) Facts() *page.SearchBox {
	return &page.SearchBox{Text: b.buf.String(), Caret: b.buf.Cursor()}
}

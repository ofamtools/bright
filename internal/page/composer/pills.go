package composer

import (
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	ocomposer "ofam.dev/o-tui/composer"
)

// AttachmentToken describes one pill inside a text buffer: an @<abs_path> attachment mention, or
// a reference to a record, which has no Path.
type AttachmentToken = ocomposer.Token

// TextSegment is a single styled run within a RichLine.
type TextSegment = ocomposer.TextSegment

// RichLine is one wrapped display row that may mix plain text and compact attachment pills.
type RichLine = ocomposer.RichLine

// Pills says what a text field shows as pills: attached files (ui.attachment_pills), and
// references to records (ui.ref_pills). The zero value shows the text as it is.
type Pills = ocomposer.Pills

// PillsFor reads which pills are on. Without a snapshot only the files are.
func PillsFor(snap page.Snapshot) Pills {
	var finders []ocomposer.TokenFinder
	if snap == nil || snap.Flag("ui.attachment_pills", true) {
		finders = append(finders, ocomposer.FindFileTokens)
	}
	if snap != nil {
		refs := refpill.For(snap)
		finders = append(finders, func(text string) []ocomposer.Token {
			tokens := refs.Tokens(text)
			if len(tokens) == 0 {
				return nil
			}
			out := make([]ocomposer.Token, 0, len(tokens))
			for _, ref := range tokens {
				raw := text[ref.Start:ref.End]
				start := utf8.RuneCountInString(text[:ref.Start])
				out = append(out, ocomposer.Token{
					Start: start,
					End:   start + utf8.RuneCountInString(raw),
					Raw:   raw,
					Label: "[" + ref.Target.Label + "]",
				})
			}
			return out
		})
	}
	return ocomposer.NewPills(finders...)
}

// FindAttachmentTokens locates all whitespace-delimited @/<abs_path> (or @~/<path>) tokens in text.
func FindAttachmentTokens(text string) []AttachmentToken {
	return ocomposer.FindFileTokens(text)
}

// WrapRichInput wraps editable text to width columns, projecting attachment mentions and
// references as compact pills while keeping the underlying text buffer unchanged.
func WrapRichInput(text string, cursor, width int, pills Pills) ([]RichLine, int, int) {
	return ocomposer.WrapRichInput(text, cursor, width, pills)
}

// DrawRichLine renders a single RichLine, styling attachment pills with a semantic non-Focus badge.
func DrawRichLine(sc *render.Screen, x, y, w int, line RichLine, fg, bg vt.Color, attrs vt.Attr, pal render.Palette) int {
	if sc == nil {
		return x
	}
	return ocomposer.DrawRichLine(sc.Core(), x, y, w, line, fg, bg, attrs, pal)
}

// DrawCompactRichPreview renders a collapsed first-line preview with optional "(+NL)" badge,
// displaying attachment mentions and references as compact pills.
func DrawCompactRichPreview(sc *render.Screen, x, y, w int, first string, extra int, fg, badgeFG, bg vt.Color, attrs vt.Attr, pal render.Palette, pills Pills) {
	if sc == nil {
		return
	}
	ocomposer.DrawCompactRichPreview(sc.Core(), x, y, w, first, extra, fg, badgeFG, bg, attrs, pal, pills)
}

// DrawCompactRichLine renders a single compact line (with "(+NL)" when text spans multiple lines)
// and styles attachment mentions and references as compact pills.
func DrawCompactRichLine(sc *render.Screen, x, y, w int, text string, fg, badgeFG, bg vt.Color, attrs vt.Attr, pal render.Palette, pills Pills) {
	if sc == nil {
		return
	}
	ocomposer.DrawCompactRichLine(sc.Core(), x, y, w, text, fg, badgeFG, bg, attrs, pal, pills)
}

// DrawCompactRichOverflow renders an already-wrapped RichLine with a trailing "… (+NL)" overflow badge.
func DrawCompactRichOverflow(sc *render.Screen, x, y, w int, line RichLine, extra int, fg, badgeFG, bg vt.Color, attrs vt.Attr, pal render.Palette) {
	if sc == nil {
		return
	}
	ocomposer.DrawCompactRichOverflow(sc.Core(), x, y, w, line, extra, fg, badgeFG, bg, attrs, pal)
}

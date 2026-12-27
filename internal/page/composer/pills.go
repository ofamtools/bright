package composer

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const maxPillNameRunes = 24

// AttachmentToken describes one pill inside a text buffer: an @<abs_path> attachment mention, or
// a reference to a record, which has no Path.
type AttachmentToken struct {
	Start int    // starting rune index ('@')
	End   int    // exclusive ending rune index
	Raw   string // verbatim token stored in the buffer ("@/abs/path/to/file.ext")
	Path  string // filesystem path without leading '@'
	Label string // compact display label, e.g. "[📎 file.ext]"
}

// TextSegment is a single styled run within a RichLine.
type TextSegment struct {
	Text   string
	IsPill bool
	Raw    string
}

// RichLine is one wrapped display row that may mix plain text and compact attachment pills.
type RichLine struct {
	Segments []TextSegment
}

// Pills says what a text field shows as pills: attached files (ui.attachment_pills), and
// references to records (ui.ref_pills). The zero value shows the text as it is.
type Pills struct {
	files bool
	refs  refpill.Set
}

// PillsFor reads which pills are on. Without a snapshot only the files are.
func PillsFor(snap page.Snapshot) Pills {
	if snap == nil {
		return Pills{files: true}
	}
	return Pills{files: snap.Flag("ui.attachment_pills", true), refs: refpill.For(snap)}
}

// tokens are the pills of text in order. Their places are in runes.
func (p Pills) tokens(text string) []AttachmentToken {
	var out []AttachmentToken
	if p.files {
		out = FindAttachmentTokens(text)
	}
	refs := p.refs.Tokens(text)
	if len(refs) == 0 {
		return out
	}
	for _, ref := range refs {
		raw := text[ref.Start:ref.End]
		start := utf8.RuneCountInString(text[:ref.Start])
		out = append(out, AttachmentToken{
			Start: start, End: start + utf8.RuneCountInString(raw), Raw: raw, Label: "[" + ref.Target.Label + "]",
		})
	}
	slices.SortFunc(out, func(a, b AttachmentToken) int { return cmp.Compare(a.Start, b.Start) })
	return out
}

// FindAttachmentTokens locates all whitespace-delimited @/<abs_path> (or @~/<path>) tokens in text.
func FindAttachmentTokens(text string) []AttachmentToken {
	if !strings.Contains(text, "@/") && !strings.Contains(text, "@~/") {
		return nil
	}
	runes := []rune(text)
	n := len(runes)
	var out []AttachmentToken
	for i := 0; i < n; i++ {
		if runes[i] != '@' {
			continue
		}
		if i > 0 && !unicode.IsSpace(runes[i-1]) {
			continue
		}
		isAbs := i+2 < n && runes[i+1] == '/'
		isHome := i+3 < n && runes[i+1] == '~' && runes[i+2] == '/'
		if !isAbs && !isHome {
			continue
		}
		j := i + 1
		for j < n && !unicode.IsSpace(runes[j]) {
			j++
		}
		raw := string(runes[i:j])
		path := raw[1:]
		if !isValidAttachmentTokenPath(path) {
			i = j - 1
			continue
		}
		out = append(out, AttachmentToken{
			Start: i,
			End:   j,
			Raw:   raw,
			Path:  path,
			Label: formatAttachmentPillLabel(path),
		})
		i = j - 1
	}
	return out
}

func isValidAttachmentTokenPath(path string) bool {
	if len(path) < 2 || strings.HasSuffix(path, "/") {
		return false
	}
	base := filepath.Base(path)
	return base != "" && base != "." && base != "/" && base != "~"
}

func formatAttachmentPillLabel(path string) string {
	return "[📎 " + shortAttachmentName(filepath.Base(path)) + "]"
}

func shortAttachmentName(base string) string {
	name := stripGeneratedAttachmentPrefix(base)
	runes := []rune(name)
	if len(runes) <= maxPillNameRunes {
		return name
	}
	ext := filepath.Ext(name)
	extRunes := []rune(ext)
	if len(extRunes) > 0 && len(extRunes) < maxPillNameRunes-4 {
		keep := maxPillNameRunes - len(extRunes) - 1
		return string(runes[:keep]) + "…" + ext
	}
	return string(runes[:maxPillNameRunes-1]) + "…"
}

// stripGeneratedAttachmentPrefix turns "20261224-165439-a1b2c3d4-diagram.png" into "diagram.png"
// and "clipboard-20261224-165439-a1b2c3d4.png" into "clipboard-a1b2c3d4.png" for compact pills.
func stripGeneratedAttachmentPrefix(base string) string {
	// Format 1: YYYYMMDD-HHMMSS-<8hex>-<origName>
	if len(base) > 25 && isDigits(base[0:8]) && base[8] == '-' && isDigits(base[9:15]) && base[15] == '-' && isHex(base[16:24]) && base[24] == '-' {
		if rest := base[25:]; rest != "" {
			return rest
		}
	}
	// Format 2: clipboard-YYYYMMDD-HHMMSS-<8hex>.<ext>
	if strings.HasPrefix(base, "clipboard-") {
		rest := strings.TrimPrefix(base, "clipboard-")
		if len(rest) >= 24 && isDigits(rest[0:8]) && rest[8] == '-' && isDigits(rest[9:15]) && rest[15] == '-' && isHex(rest[16:24]) {
			return "clipboard-" + rest[16:]
		}
	}
	return base
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// Plain replaces what is shown as pills with their labels, for plain-text previews.
func (p Pills) Plain(text string) string {
	tokens := p.tokens(text)
	if len(tokens) == 0 {
		return text
	}
	runes := []rune(text)
	var b strings.Builder
	pos := 0
	for _, tok := range tokens {
		b.WriteString(string(runes[pos:tok.Start]))
		b.WriteString(tok.Label)
		pos = tok.End
	}
	b.WriteString(string(runes[pos:]))
	return b.String()
}

func runeCellWidth(r rune) int {
	if r == '\t' {
		return 1
	}
	rw := runewidth.RuneWidth(r)
	if rw < 0 {
		return 0
	}
	return rw
}

// WrapRichInput wraps editable text to width columns, projecting attachment mentions and
// references as compact pills while keeping the underlying text buffer unchanged. A text
// without any goes directly to render.WrapInput.
func WrapRichInput(text string, cursor, width int, pills Pills) ([]RichLine, int, int) {
	tokens := pills.tokens(text)
	if len(tokens) == 0 {
		rawLines, curRow, curCol := render.WrapInput(text, cursor, width)
		out := make([]RichLine, len(rawLines))
		for i, l := range rawLines {
			if l != "" {
				out[i] = RichLine{Segments: []TextSegment{{Text: l}}}
			}
		}
		return out, curRow, curCol
	}

	if width < 4 {
		width = 4
	}
	runes := []rune(text)
	cursor = max(0, min(cursor, len(runes)))

	lines := []RichLine{{}}
	curW := 0
	curRow, curCol := 0, 0
	placed := false
	tokIdx := 0

	appendPlainRune := func(r rune) {
		line := &lines[len(lines)-1]
		if n := len(line.Segments); n > 0 && !line.Segments[n-1].IsPill {
			line.Segments[n-1].Text += string(r)
		} else {
			line.Segments = append(line.Segments, TextSegment{Text: string(r)})
		}
	}

	for i := 0; i < len(runes); {
		if tokIdx < len(tokens) && i == tokens[tokIdx].Start {
			tok := tokens[tokIdx]
			tokIdx++
			pw := runewidth.StringWidth(tok.Label)
			if curW > 0 && curW+pw > width {
				lines = append(lines, RichLine{})
				curW = 0
			}
			if !placed && cursor == tok.Start {
				curRow, curCol, placed = len(lines)-1, curW, true
			}
			lines[len(lines)-1].Segments = append(lines[len(lines)-1].Segments, TextSegment{
				Text:   tok.Label,
				IsPill: true,
				Raw:    tok.Raw,
			})
			curW += pw
			if !placed && cursor > tok.Start && cursor < tok.End {
				curRow, curCol, placed = len(lines)-1, curW, true
			}
			i = tok.End
			continue
		}

		if !placed && i == cursor {
			curRow, curCol, placed = len(lines)-1, curW, true
		}
		r := runes[i]
		i++
		if r == '\r' {
			continue
		}
		if r == '\n' {
			lines = append(lines, RichLine{})
			curW = 0
			continue
		}
		rw := runeCellWidth(r)
		if curW > 0 && rw > 0 && curW+rw > width {
			lines = append(lines, RichLine{})
			curW = 0
		}
		appendPlainRune(r)
		curW += rw
	}
	if !placed {
		curRow = len(lines) - 1
		curCol = curW
	}
	return lines, curRow, curCol
}

func attachmentPillColors(pal render.Palette) (fg, bg vt.Color) {
	// Never use pal.Focus or pal.FocusBg for attachment pills.
	bg = pal.Cyan
	if bg == pal.Focus || bg == pal.FocusBg || bg.IsDefault() {
		bg = pal.Emerald
	}
	fg = pal.Bg
	return fg, bg
}

// DrawRichLine renders a single RichLine, styling attachment pills with a semantic non-Focus badge.
func DrawRichLine(sc *render.Screen, x, y, w int, line RichLine, fg, bg vt.Color, attrs vt.Attr, pal render.Palette) int {
	if w <= 0 {
		return x
	}
	cx := x
	limit := x + w
	pillFG, pillBG := attachmentPillColors(pal)
	for _, seg := range line.Segments {
		rem := limit - cx
		if rem <= 0 {
			break
		}
		if seg.IsPill {
			if runewidth.StringWidth(seg.Text) > rem {
				cx = sc.DrawTruncated(cx, y, rem, seg.Text, pillFG, pillBG, vt.AttrBold)
			} else {
				cx = sc.DrawText(cx, y, rem, seg.Text, pillFG, pillBG, vt.AttrBold)
			}
			continue
		}
		cx = sc.DrawText(cx, y, rem, seg.Text, fg, bg, attrs)
	}
	return cx
}

func richLineFromSingleLine(text string, pills Pills) RichLine {
	tokens := pills.tokens(text)
	if len(tokens) == 0 {
		return RichLine{Segments: []TextSegment{{Text: text}}}
	}
	runes := []rune(text)
	var segs []TextSegment
	pos := 0
	for _, tok := range tokens {
		if tok.Start > pos {
			segs = append(segs, TextSegment{Text: string(runes[pos:tok.Start])})
		}
		segs = append(segs, TextSegment{Text: tok.Label, IsPill: true, Raw: tok.Raw})
		pos = tok.End
	}
	if pos < len(runes) {
		segs = append(segs, TextSegment{Text: string(runes[pos:])})
	}
	return RichLine{Segments: segs}
}

func richLineWidth(line RichLine) int {
	total := 0
	for _, seg := range line.Segments {
		total += runewidth.StringWidth(seg.Text)
	}
	return total
}

func drawRichLineTruncated(sc *render.Screen, x, y, w int, line RichLine, fg, bg vt.Color, attrs vt.Attr, pal render.Palette) int {
	if w <= 0 {
		return x
	}
	if richLineWidth(line) <= w {
		return DrawRichLine(sc, x, y, w, line, fg, bg, attrs, pal)
	}
	if w == 1 {
		return sc.DrawText(x, y, 1, "…", fg, bg, attrs)
	}
	cx := x
	limit := x + w - 1 // reserve 1 cell for trailing ellipsis
	pillFG, pillBG := attachmentPillColors(pal)
	for _, seg := range line.Segments {
		rem := limit - cx
		if rem <= 0 {
			break
		}
		sw := runewidth.StringWidth(seg.Text)
		if sw <= rem {
			if seg.IsPill {
				cx = sc.DrawText(cx, y, rem, seg.Text, pillFG, pillBG, vt.AttrBold)
			} else {
				cx = sc.DrawText(cx, y, rem, seg.Text, fg, bg, attrs)
			}
			continue
		}
		clip := runewidth.Truncate(seg.Text, rem, "")
		if seg.IsPill {
			cx = sc.DrawText(cx, y, rem, clip, pillFG, pillBG, vt.AttrBold)
		} else {
			cx = sc.DrawText(cx, y, rem, clip, fg, bg, attrs)
		}
		break
	}
	return sc.DrawText(cx, y, max(0, x+w-cx), "…", fg, bg, attrs)
}

// DrawCompactRichPreview renders a collapsed first-line preview with optional "(+NL)" badge,
// displaying attachment mentions and references as compact pills.
func DrawCompactRichPreview(sc *render.Screen, x, y, w int, first string, extra int, fg, badgeFG, bg vt.Color, attrs vt.Attr, pal render.Palette, pills Pills) {
	if w <= 0 {
		return
	}
	if len(pills.tokens(first)) == 0 {
		drawCompactPreview(sc, x, y, w, first, extra, fg, badgeFG, bg, attrs)
		return
	}
	line := richLineFromSingleLine(first, pills)
	if extra <= 0 {
		drawRichLineTruncated(sc, x, y, w, line, fg, bg, attrs, pal)
		return
	}
	badge := fmt.Sprintf(" (+%dL)", extra)
	badgeW := runewidth.StringWidth(badge)
	if w <= badgeW {
		sc.DrawTruncated(x, y, w, strings.TrimSpace(badge), badgeFG, bg, 0)
		return
	}
	headMax := w - badgeW - 1
	nx := x
	if headMax > 0 && richLineWidth(line) > 0 {
		if richLineWidth(line) > headMax {
			nx = drawRichLineTruncated(sc, x, y, headMax+1, line, fg, bg, attrs, pal)
		} else {
			nx = DrawRichLine(sc, x, y, headMax, line, fg, bg, attrs, pal)
			nx = sc.DrawText(nx, y, max(0, x+w-badgeW-nx), "…", fg, bg, attrs)
		}
	} else {
		nx = sc.DrawText(x, y, max(0, w-badgeW), "…", fg, bg, attrs)
	}
	sc.DrawText(nx, y, max(0, x+w-nx), badge, badgeFG, bg, 0)
}

// DrawCompactRichLine renders a single compact line (with "(+NL)" when text spans multiple lines)
// and styles attachment mentions and references as compact pills.
func DrawCompactRichLine(sc *render.Screen, x, y, w int, text string, fg, badgeFG, bg vt.Color, attrs vt.Attr, pal render.Palette, pills Pills) {
	first, extra := compactPreview(text)
	DrawCompactRichPreview(sc, x, y, w, first, extra, fg, badgeFG, bg, attrs, pal, pills)
}

// DrawCompactRichOverflow renders an already-wrapped RichLine with a trailing "… (+NL)" overflow badge.
func DrawCompactRichOverflow(sc *render.Screen, x, y, w int, line RichLine, extra int, fg, badgeFG, bg vt.Color, attrs vt.Attr, pal render.Palette) {
	if w <= 0 {
		return
	}
	if extra <= 0 {
		drawRichLineTruncated(sc, x, y, w, line, fg, bg, attrs, pal)
		return
	}
	badge := fmt.Sprintf(" (+%dL)", extra)
	badgeW := runewidth.StringWidth(badge)
	if w <= badgeW {
		sc.DrawTruncated(x, y, w, strings.TrimSpace(badge), badgeFG, bg, 0)
		return
	}
	headMax := w - badgeW - 1
	nx := x
	if headMax > 0 && richLineWidth(line) > 0 {
		if richLineWidth(line) > headMax {
			nx = drawRichLineTruncated(sc, x, y, headMax+1, line, fg, bg, attrs, pal)
		} else {
			nx = DrawRichLine(sc, x, y, headMax, line, fg, bg, attrs, pal)
			nx = sc.DrawText(nx, y, max(0, x+w-badgeW-nx), "…", fg, bg, attrs)
		}
	} else {
		nx = sc.DrawText(x, y, max(0, w-badgeW), "…", fg, bg, attrs)
	}
	sc.DrawText(nx, y, max(0, x+w-nx), badge, badgeFG, bg, 0)
}

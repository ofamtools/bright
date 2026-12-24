package render

import (
	"regexp"
	"strings"

	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// RichTokenKind classifies an inline span in reference-style text (such as the Changelog).
type RichTokenKind int

const (
	RichPlain   RichTokenKind = iota
	RichTerm                  // Wikipedia-style key concept/term: [[Term]] or **Term**
	RichSetting               // Setting or identifier: `foo.bar` or auto-detected ui.*/summary.*/etc.
	RichKey                   // Keybinding or chord: g ?, g w, ctrl+r, shift+enter, h/l
)

// RichSpan is one styled segment of parsed reference text.
type RichSpan struct {
	Text string
	Kind RichTokenKind
}

var (
	// Matches explicit markup first, then auto-detected setting IDs and key chords.
	richTokenRe = regexp.MustCompile(
		`\[\[([^\]\n]+)\]\]` + // 1: [[Key Term]]
			`|\*\*([^\*\n]+)\*\*` + // 2: **Key Term**
			"|`([^`\\n]+)`" + // 3: `setting.or.code`
			`|\b((?:ui|summary|signals|feed|mux|scope|task|pipeline|agent|project|input)\.[a-z0-9_]+)\b` + // 4: auto setting ID
			`|\b(g\s+[A-Za-z0-9]\b|g\s+[,?<>/]|(?:ctrl|alt|shift)\+[a-zA-Z0-9_\[\]/]+(?:/[a-zA-Z0-9_\[\]/]+)*|[hjkl]/[hjkl]\b|H/M/L\b)|(\{/\})`, // 5/6: auto key chord
	)
)

// ParseRichText splits s into styled spans (plain prose, Wikipedia-style key terms,
// settings/identifiers, and keybindings). Explicit markup delimiters ([[ ]], ** **, ` `)
// are stripped from the rendered text while preserving all content.
func ParseRichText(s string) []RichSpan {
	if s == "" {
		return nil
	}
	idxs := richTokenRe.FindAllStringSubmatchIndex(s, -1)
	if len(idxs) == 0 {
		return []RichSpan{{Text: s, Kind: RichPlain}}
	}
	out := make([]RichSpan, 0, len(idxs)*2+1)
	pos := 0
	for _, m := range idxs {
		start, end := m[0], m[1]
		if start > pos {
			out = append(out, RichSpan{Text: s[pos:start], Kind: RichPlain})
		}
		switch {
		case m[2] >= 0: // [[Term]]
			out = append(out, RichSpan{Text: s[m[2]:m[3]], Kind: RichTerm})
		case m[4] >= 0: // **Term**
			out = append(out, RichSpan{Text: s[m[4]:m[5]], Kind: RichTerm})
		case m[6] >= 0: // `code/setting`
			out = append(out, RichSpan{Text: s[m[6]:m[7]], Kind: RichSetting})
		case m[8] >= 0: // auto setting ID
			out = append(out, RichSpan{Text: s[m[8]:m[9]], Kind: RichSetting})
		case m[10] >= 0: // auto key chord
			out = append(out, RichSpan{Text: s[m[10]:m[11]], Kind: RichKey})
		case m[12] >= 0: // {/} key chord
			out = append(out, RichSpan{Text: s[m[12]:m[13]], Kind: RichKey})
		default:
			out = append(out, RichSpan{Text: s[start:end], Kind: RichPlain})
		}
		pos = end
	}
	if pos < len(s) {
		out = append(out, RichSpan{Text: s[pos:], Kind: RichPlain})
	}
	return out
}

// StripRichMarkup removes explicit [[...]], **...**, and `...` delimiters for width measurement.
func StripRichMarkup(s string) string {
	spans := ParseRichText(s)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.Text)
	}
	return b.String()
}

// RichSpanStyle returns the semantic (non-Focus) foreground color and attributes for a RichTokenKind.
func RichSpanStyle(kind RichTokenKind, baseFG vt.Color, pal Palette) (vt.Color, vt.Attr) {
	switch kind {
	case RichTerm:
		col := pal.Cyan
		if col == pal.Focus || col.IsDefault() {
			col = pal.Teal
		}
		return col, vt.AttrBold | vt.AttrUnderline
	case RichSetting:
		col := pal.Violet
		if col == pal.Focus || col.IsDefault() {
			col = pal.Magenta
		}
		return col, vt.AttrBold
	case RichKey:
		col := pal.Amber
		if col == pal.Focus || col.IsDefault() {
			col = pal.Gold
		}
		return col, vt.AttrBold
	default:
		return baseFG, 0
	}
}

// DrawRichText draws reference-styled text inside maxWidth cells, highlighting [[Key Terms]],
// `settings`/setting IDs, and keybindings distinctly from normal prose (never using pal.Focus).
func (s *Screen) DrawRichText(x, y, maxWidth int, text string, baseFG, bg vt.Color, pal Palette) int {
	if maxWidth <= 0 || text == "" {
		return x
	}
	spans := ParseRichText(text)
	cx := x
	rem := maxWidth
	for _, sp := range spans {
		if rem <= 0 {
			break
		}
		fg, attr := RichSpanStyle(sp.Kind, baseFG, pal)
		w := runewidth.StringWidth(sp.Text)
		if w <= rem {
			cx = s.DrawText(cx, y, rem, sp.Text, fg, bg, attr)
			rem -= w
		} else {
			cx = s.DrawTruncated(cx, y, rem, sp.Text, fg, bg, attr)
			rem = 0
		}
	}
	return cx
}

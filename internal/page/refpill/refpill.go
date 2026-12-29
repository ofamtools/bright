// Package refpill shows the references written in a text, such as /ref:task-1234abcd or a plain
// record ID, as pills with the name of the record, and attached files (@/path/to/file) as pills
// with the name of the file. A reference to nothing stays as it is written.
//
// Show puts the name of the record into the text between marks that take no room, so the text
// can be wrapped and cut like any other, and Draw gives what is between them the look of a link.
package refpill

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// HitKind is the hit zone of a pill. Its ID is the reference, as kind:id.
const HitKind = "ref_pill"

const maxLabel = 32

// The marks have no width on the screen. After opens come the bits of the number of the pill,
// up to the first rune that is no bit. A file has no number, but fileMark in its place.
const (
	bitZero = '\u206a'
	bitOne  = '\u206b'
	opens   = '\u206c'
	closes  = '\u206d'

	fileMark = '\u206e'
)

// Target is a record that a text refers to.
type Target struct {
	Ref   domain.Ref
	Label string // with the icon of its noun
}

// Finder is an optional ability of a Snapshot: to find the record that a reference names. kind
// is empty when the text gives only an ID. It finds nothing while ui.ref_pills is off.
type Finder interface {
	FindRef(kind, id string) (Target, bool)
}

// Token is one reference to an existing record in a text. Start and End are places in bytes.
type Token struct {
	Start, End int
	Target     Target
}

// Set turns references into pills for one frame. The zero Set shows every text as it is.
type Set struct {
	files   bool
	find    Finder
	focus   func() (domain.DotSpec, bool)
	targets *[]domain.Ref
}

// For is the Set for what src can find, and for files unless its setting ui.attachment_pills
// is off.
func For(src any) Set {
	var set Set
	if flags, ok := src.(interface{ Flag(string, bool) bool }); ok {
		set.files = flags.Flag("ui.attachment_pills", true)
	}
	find, ok := src.(Finder)
	if !ok {
		return set
	}
	set.find, set.targets = find, &[]domain.Ref{}
	if snap, ok := src.(page.Snapshot); ok {
		set.focus = snap.FocusedDot
	}
	return set
}

// Names is the Set for a text that is kept: its pills show names, but none is focused or clicked.
func (t Set) Names() Set {
	t.focus, t.targets = nil, nil
	return t
}

// Tokens are the references in text that have a record.
func (t Set) Tokens(text string) []Token {
	if t.find == nil {
		return nil
	}
	var out []Token
	for _, tok := range domain.RefTokens(text) {
		if target, ok := t.find.FindRef(tok.Kind, tok.ID); ok {
			target.Label = tidy(target.Label)
			out = append(out, Token{Start: tok.Start, End: tok.End, Target: target})
		}
	}
	return out
}

// tidy keeps a label on one line, and without what Markdown would read as a mark.
func tidy(label string) string {
	label = strings.NewReplacer("|", "¦", "`", "", "*", "").Replace(strings.Join(strings.Fields(label), " "))
	return render.Truncate(label, maxLabel)
}

// Show is text with a pill for every reference that has a record, and for every attached file.
func (t Set) Show(text string) string {
	if t.files {
		text = showFiles(text)
	}
	tokens := t.Tokens(text)
	if len(tokens) == 0 {
		return text
	}
	var out strings.Builder
	at := 0
	for _, tok := range tokens {
		out.WriteString(text[at:tok.Start])
		out.WriteRune(opens)
		if t.targets != nil {
			for n := len(*t.targets); n > 0; n >>= 1 {
				out.WriteRune(rune(bitZero + n&1))
			}
			*t.targets = append(*t.targets, tok.Target.Ref)
		}
		out.WriteString(tok.Target.Label)
		out.WriteRune(closes)
		at = tok.End
	}
	out.WriteString(text[at:])
	return out.String()
}

// Carry closes a pill that a line leaves open, and opens it again on the next one, so that each
// line can be drawn by itself.
func Carry(lines []string) []string {
	open := ""
	for i, line := range lines {
		if open != "" {
			lines[i] = open + line
		}
		if at := strings.LastIndexFunc(line, func(r rune) bool { return r == opens || r == closes }); at >= 0 {
			open = ""
			if strings.HasPrefix(line[at:], string(opens)) {
				_, _, label := mark(line[at+len(string(opens)):])
				open = line[at : len(line)-len(label)]
			}
		}
		if open != "" {
			lines[i] += string(closes)
		}
	}
	return lines
}

// mark splits what opens a pill from the text after it: the number of its record, or that it
// is a file.
func mark(s string) (number int, file bool, rest string) {
	if rest, file := strings.CutPrefix(s, string(fileMark)); file {
		return 0, true, rest
	}
	bit := 0
	for i, r := range s {
		if r != bitZero && r != bitOne {
			return number, false, s[i:]
		}
		number |= int(r-bitZero) << bit
		bit++
	}
	return number, false, ""
}

// Look is how a line is drawn apart from its pills. Live is set for the record that has the
// focus: a pill in it is highlighted while the dot focus is on its record. Cut ends a line that
// is too long with …, and Scope is that of the hit zones, or empty for none.
type Look struct {
	FG, BG    vt.Color
	Attrs     vt.Attr
	Live, Cut bool
	Scope     string
	// Plain, if set, draws the text between the pills in w columns instead of FG and Attrs, and
	// returns the column after it.
	Plain func(x, y, w int, text string) int
}

// Has reports whether a line that came out of Show has a pill.
func Has(line string) bool { return strings.ContainsRune(line, opens) }

// Unmarked is a line that came out of Show without the marks of its pills.
func Unmarked(line string) string {
	return strings.Map(func(r rune) rune {
		if r >= bitZero && r <= fileMark {
			return -1
		}
		return r
	}, line)
}

// Draw paints a line that came out of Show in w columns, and returns the column after it.
func (t Set) Draw(scr *render.Screen, x, y, w int, line string, look Look, pal render.Palette) int {
	if look.Cut && runewidth.StringWidth(line) > w {
		line = runewidth.Truncate(line, w, "…")
	}
	right := x + w
	for line != "" && x < right {
		plain, rest, found := strings.Cut(line, string(opens))
		if look.Plain != nil {
			x = look.Plain(x, y, right-x, plain)
		} else {
			x = scr.DrawText(x, y, right-x, plain, look.FG, look.BG, look.Attrs)
		}
		if !found || x >= right {
			break
		}
		number, file, rest := mark(rest)
		label, after, _ := strings.Cut(rest, string(closes))
		line = after
		if file {
			fg, bg := FileColors(pal)
			x = scr.DrawText(x, y, right-x, label, fg, bg, vt.AttrBold)
			continue
		}
		from := x
		x = t.drawPill(scr, x, y, right-x, label, number, look, pal)
		if ref, ok := t.target(number); ok && look.Scope != "" {
			scr.AddHit(render.HitZone{Rect: render.Rect{X: from, Y: y, W: x - from, H: 1}, Scope: look.Scope, Kind: HitKind, ID: ref.String()})
		}
	}
	return x
}

func (t Set) target(number int) (domain.Ref, bool) {
	if t.targets == nil || number >= len(*t.targets) {
		return domain.Ref{}, false
	}
	return (*t.targets)[number], true
}

func (t Set) drawPill(scr *render.Screen, x, y, w int, label string, number int, look Look, pal render.Palette) int {
	fg, bg, attrs := pal.Cyan, pal.SurfaceHi, vt.AttrBold|vt.AttrUnderline
	if look.Live && t.focus != nil {
		if ref, ok := t.target(number); ok {
			if dot, on := t.focus(); on && dot.Ref == ref {
				fg, bg = pal.Bg, pal.Focus
			}
		}
	}
	return scr.DrawText(x, y, w, label, fg, bg, attrs)
}

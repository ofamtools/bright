package whatsnew

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/keybind"
	"ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// Columns are the edges that the rows of every section share. Detail is left out when it has no width.
// Sign is the cell before the value, for a value that is not the default.
type Columns struct {
	Mark, Title, Sign, Value, Detail int
	TitleW, ValueW, DetailW, W       int
}

func relColumnsFor(x, w int) Columns {
	inner := w - 6 - render.StarGutterWidth - 2
	c := Columns{Mark: x + 3 + render.StarGutterWidth, W: inner}
	c.Title = c.Mark + 2
	c.ValueW = min(52, inner*52/100)
	if inner >= 116 {
		c.DetailW = inner - 44 - 52 - 5
	}
	c.TitleW = inner - c.ValueW - 3
	if c.DetailW > 0 {
		c.TitleW = 44
	}
	c.Sign = c.Title + c.TitleW + 1
	c.Value = c.Sign + 2
	c.Detail = c.Value + c.ValueW + 2
	return c
}

func whatLook(what string, pal render.Palette) (rune, vt.Color) {
	switch what {
	case domain.ReleaseChanged:
		return '~', pal.Amber
	case domain.ReleaseRemoved:
		return '−', pal.Muted
	}
	return '+', pal.Emerald
}

// DrawChange draws a line of news with what you did about it.
func DrawChange(c page.Canvas, s page.Snapshot, cols Columns, rec domain.Record, y int, bg vt.Color) {
	pal := c.Palette
	_, word, col := windowOf(s).look(rec, pal)
	wordW := runewidth.StringWidth(word)
	c.Screen.SetCell(cols.Mark, y, vt.Cell{Rune: '·', FG: pal.Muted, BG: bg, Width: 1})
	right := cols.Title + cols.W
	c.Screen.DrawTruncated(cols.Title, y, right-wordW-2-cols.Title, rec.Title(), pal.Text, bg, 0)
	c.Screen.DrawTruncated(right-wordW, y, wordW, word, col, bg, 0)
}

// Draw draws a thing in the columns of the page. The page has drawn what is behind it.
func (v *Shelf) Draw(c page.Canvas, s page.Snapshot, cols Columns, t Thing, y int, bg vt.Color, selected bool) {
	row := t.data()
	pal := c.Palette
	text := func(at, width int, words string, fg vt.Color, attr vt.Attr) int {
		if width <= 0 || words == "" {
			return at
		}
		return c.Screen.DrawTruncated(at, y, width, words, fg, bg, attr)
	}
	mark, col := whatLook(row.item.What, pal)
	c.Screen.SetCell(cols.Mark, y, vt.Cell{Rune: mark, FG: col, BG: bg, Width: 1})
	title, was := cmp.Or(row.item.Now.Title, row.item.Now.ID), ""
	if gone(row) {
		text(cols.Title, cols.TitleW, title, pal.Muted, 0)
		words := "gone"
		switch {
		case v.coming != "" && row.item.What != domain.ReleaseRemoved:
			words = "comes with " + v.coming
		case row.item.Now.Key != "":
			words = "was " + row.item.Now.Key
		}
		text(cols.Value+1, cols.ValueW-1, words, pal.Muted, 0)
		text(cols.Detail, cols.DetailW, v.name(row.item.Now.ID), pal.Muted, 0)
		return
	}
	text(cols.Title, cols.TitleW, title, pal.Text, 0)
	if row.differs {
		c.Screen.SetCell(cols.Sign, y, vt.Cell{Rune: '≠', FG: pal.Amber, BG: bg, Width: 1})
	}
	detail := v.name(row.item.Now.ID)
	switch row.section {
	case secSettings:
		st := value.Style{BG: bg, Palette: pal, Marked: -1}
		if selected {
			st.Marked = v.marked
		}
		value.Draw(c.Screen, cols.Value, y, cols.ValueW, value.Shown(s, row.view), st)
		if row.item.Was != nil {
			detail = "default was " + cmp.Or(domain.FormatValue(row.item.Was.Value), "empty")
		}
	case secKeys, secActions:
		if row.item.Was != nil {
			was = changedKey(row.item)
		}
		if row.section == secKeys {
			detail = v.name(row.rec.StringProp("action"))
		}
		if !row.has {
			text(cols.Value+1, cols.ValueW-1, "no key", pal.Muted, 0)
			break
		}
		fg, words := pal.Accent, row.rec.StringProp("key")
		if !keybind.On(row.rec) {
			fg, words = pal.Muted, words+" (off)"
		}
		at := text(cols.Value+1, cols.ValueW-1, words, fg, vt.AttrBold)
		if v.plain {
			detail, was = keyWords(row), ""
			break
		}
		if mode := row.rec.StringProp("mode"); mode != "normal" {
			was = strings.TrimPrefix(was+" · "+mode, " · ")
		}
		text(at+2, cols.Value+cols.ValueW-at-2, was, pal.Muted, 0)
	case secNouns:
		text(cols.Value+1, cols.ValueW-1, fmt.Sprintf("%d stored", s.Count(row.item.Now.ID)), pal.TextDim, 0)
	}
	text(cols.Detail, cols.DetailW, detail, pal.Muted, 0)
}

// keyWords says where a key works and what it was before, without the words of its guard.
func keyWords(row releaseRow) string {
	words := ""
	switch mode := row.rec.StringProp("mode"); {
	case mode == "normal" || mode == "":
	case strings.HasPrefix(mode, "minor."):
		of := strings.ReplaceAll(strings.TrimPrefix(mode, "minor."), "_", " ")
		article := "a "
		if strings.ContainsAny(of[:min(1, len(of))], "aeiou") {
			article = "an "
		}
		words = "on " + article + of
	default:
		words = "in " + strings.ReplaceAll(mode, "_", " ") + " mode"
	}
	was := row.item.Was
	switch {
	case was == nil:
	case was.Key != row.item.Now.Key:
		words = join(words, "was "+was.Key)
	case was.Action != row.item.Now.Action:
		words = join(words, "did something else before")
	default:
		words = join(words, "worked elsewhere before")
	}
	return words
}

// changedKey says what a release changed about a binding.
func changedKey(it domain.ReleaseItem) string {
	switch {
	case it.Was.Key != it.Now.Key:
		return "was " + it.Was.Key
	case it.Was.Mode != it.Now.Mode:
		return "mode was " + it.Was.Mode
	case it.Was.Action != it.Now.Action:
		return "was for " + it.Was.Action
	case it.Was.When == "":
		return "now only when " + it.Now.When
	case it.Now.When == "":
		return "was only when " + it.Was.When
	}
	return "when was " + it.Was.When
}

func whatsNewKey(s page.Snapshot, cmd, fb string) string {
	return page.CommandKey(s, "whatsnew", cmd, 0, fb)
}

// AboutChange is what a line of news says about itself, and the keys that work on it.
func AboutChange(s page.Snapshot, rec domain.Record) (about, keys string) {
	look := cmp.Or(rec.StringProp("expect"), rec.StringProp("look"))
	open := whatsNewKey(s, "open", "enter")
	tryK := whatsNewKey(s, "try", "t y")
	if windowOf(s).newer(rec.StringProp("version")) {
		return said(s, rec, look), page.JoinHints(page.Hint("how to try it", open), page.Hint("updates Mabuchii", tryK))
	}
	return said(s, rec, cmp.Or(look, "Where: "+rec.StringProp("where"))), page.JoinHints(
		page.Hint("how to try it", open),
		page.Hint("take me there", tryK),
		page.Hint("works", whatsNewKey(s, "works", "w")),
		page.Hint("broken", whatsNewKey(s, "broken", "b")),
	)
}

// missing says why a thing is not here.
func (v *Shelf) missing(row releaseRow) string {
	name := cmp.Or(row.item.Now.Title, row.item.Now.ID)
	if v.coming != "" && row.item.What != domain.ReleaseRemoved {
		return name + " comes with " + v.coming
	}
	return name + " is not in Mabuchii any more"
}

// About is what a thing is, and the keys that work on it.
func (v *Shelf) About(s page.Snapshot, t Thing, cols Columns) (about, keys string) {
	row := t.data()
	id := row.item.Now.ID
	if gone(row) {
		return v.missing(row), page.HintWith(" ", "rows", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k"))
	}
	open := whatsNewKey(s, "open", "enter")
	toggle := whatsNewKey(s, "toggle", "space")
	setting := whatsNewKey(s, "setting", "S")
	switch row.section {
	case secSettings:
		about = join(v.name(id), row.rec.StringProp("description"))
		if row.item.Was != nil {
			about = "The default was " + cmp.Or(domain.FormatValue(row.item.Was.Value), "empty") + ". " + about
		}
		choices := page.HintWith(" ", "choices", page.MotionKey(s, "column", -1, "h"), page.MotionKey(s, "column", 1, "l"))
		switch {
		case inPlace(row, cols):
			keys = page.JoinHints(choices, page.Hint("sets", toggle), page.Hint("Config", open))
			if v.marked >= 0 && v.marked != row.view.At() {
				keys = page.JoinHints(choices, page.HintWith(" or ", "sets "+row.view.Choices[v.marked], toggle, open))
			}
		case row.view.Kind == domain.ValueFree:
			keys = page.JoinHints(page.Hint("changes it", open), page.Hint("Config", setting))
		default:
			keys = page.JoinHints(page.Hint("picks", open), page.Hint("Config", setting))
		}
	case secKeys, secActions:
		about = v.name(id)
		if row.has {
			about = v.name(row.rec.StringProp("action"))
			if v.plain {
				about = join(row.rec.StringProp("description"), keyWords(row))
			} else if when := row.rec.StringProp("when"); when != "" {
				about = join(about, "when "+when)
			}
		}
		if h, ok := releasesOn(s); ok && row.differs {
			if def, ok := h.Default(row.rec.Ref()); ok {
				about = "Mabuchii comes with " + def.Key + " for this. " + about
			}
		}
		if row.action.Description != "" {
			about = join(about, row.action.Description)
		}
		bind := whatsNewKey(s, "broken", "b")
		run := whatsNewKey(s, "run", "r")
		keys = page.JoinHints(page.Hint("give it a key", bind), page.Hint("run", run), page.Hint("its noun", open))
		if row.has {
			keys = page.JoinHints(page.Hint("other key", bind), page.Hint("on/off", toggle), page.Hint("run", run), page.Hint("Config", open))
		}
	case secPages:
		about, keys = "The page "+cmp.Or(row.item.Now.Title, id), page.Hint("goes there", open)
	case secNouns:
		about, keys = row.rec.StringProp("description"), page.Hint("opens it on Nouns", open)
	}
	return about, keys
}

// name is the ID of a thing, on the pages that show them.
func (v *Shelf) name(id string) string {
	if v.plain {
		return ""
	}
	return id
}

func join(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + " · " + b
}

// DrawAbout writes what a row is about below a list, broken into no more than n lines.
func DrawAbout(c page.Canvas, s page.Snapshot, x, y, w, n int, about string) {
	lines := wrapRich(about, w)
	for i, line := range lines[:min(n, len(lines))] {
		drawRich(c, s, x, y+i, w, line, c.Palette.TextDim, c.Palette.Bg)
	}
}

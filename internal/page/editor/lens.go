package editor

import (
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/render"
)

// view is a way to look at a file.
type view string

const (
	viewText    view = "text"
	viewTree    view = "tree"
	viewTable   view = "table"
	viewOutline view = "outline"
	viewPreview view = "preview"
)

// lens shows a file in one way and changes it there. It keeps where it is, and reads the text
// from the file each time, so that all lenses of a file agree.
type lens interface {
	view() view
	// open goes to a byte of the text, or says why there is nothing to show.
	open(at int) string
	place() int // the byte of the text that it is at
	settle(matcher domain.FilterMatcher)
	size(w, h, scrolloff int, pastEnd bool)
	command(c page.Command) []page.Effect
	answer(name, text string) []page.Effect // to a question that it asked
	choose(row int)
	column(step int)
	click(in page.Click)
	wheel(delta int)
	facts(out *page.Facts)
	where() string // what the cursor is on
	hint() string
	draw(c page.Canvas, r render.Rect, search string)
}

const answerPrefix = "answer:"

// ask opens Bright's text dialog. The answer comes back as a command.
func ask(f *file, name, title, initial string) []page.Effect {
	return []page.Effect{page.Prompt{Title: title, Body: f.name(), Initial: initial, Arg: answerPrefix + name}}
}

func status(format string, args ...any) []page.Effect {
	return []page.Effect{page.Status{Text: fmt.Sprintf(format, args...)}}
}

func problem(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }

// done says that something was done, unless it was not.
func done(out []page.Effect, format string, args ...any) []page.Effect {
	if out != nil {
		return out
	}
	return status(format, args...)
}

func short(text string) string { return render.Truncate(grid.OneLine(text), 80) }

func say(c page.Canvas, r render.Rect, text string) {
	c.Screen.DrawTruncated(r.X+2, r.Y, r.W-4, text, c.Palette.Muted, c.Palette.Bg, 0)
}

func nothing(search, otherwise string) string {
	if search != "" {
		return "Nothing matches " + search
	}
	return otherwise
}

func cursorOf(at, n, top, bottom, lines int) page.Cursor {
	return page.Cursor{At: at, Size: n, Chrome: lines, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true}
}

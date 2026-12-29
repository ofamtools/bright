package questions

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"

	"github.com/mattn/go-runewidth"
)

const scrollStep = 3 // lines that one key press scrolls inside a tall card

// scrollKeys take the row keys from the shell while the card under the cursor, or the one
// that k goes back to, is taller than the sheet. A count still moves by cards.
func scrollKeys() []page.Key {
	var rows []page.Key
	for _, name := range []string{"j", "down"} {
		rows = append(rows, page.Key{Name: name, Mode: "normal", When: "!counting && cardDown", Intent: page.Command{Name: "scroll", N: 1}})
	}
	for _, name := range []string{"k", "up"} {
		rows = append(rows, page.Key{Name: name, Mode: "normal", When: "!counting && cardUp", Intent: page.Command{Name: "scroll", N: -1}})
	}
	return rows
}

// scrollFacts sets the guards of scrollKeys.
func (p *Page) scrollFacts(extra map[string]string, grp group, at int) {
	offset := p.offset(grp, at)
	if offset < p.hidden(grp, at) {
		extra["cardDown"] = "true"
	}
	if offset > 0 || p.hidden(grp, at-1) > 0 {
		extra["cardUp"] = "true"
	}
}

// hidden is how many lines of a sheet row do not fit in the sheet.
func (p *Page) hidden(grp group, row int) int {
	if p.space == 0 || row < 0 || row >= len(grp.questions) {
		return 0
	}
	return max(0, p.cardHeight(grp, row, p.sheetW-4)-p.space)
}

// offset is how many lines of a sheet row are scrolled off its top.
func (p *Page) offset(grp group, row int) int {
	if row >= len(grp.questions) || grp.questions[row].ID != p.scrollID {
		return 0
	}
	return min(p.scroll, p.hidden(grp, row))
}

// scrollCard scrolls inside the card under the cursor. Up from its start goes to the end
// of the card before it.
func (p *Page) scrollCard(step int, s page.Snapshot) {
	grp, ok := p.active(groupQuestions(p.filter, s))
	if !ok {
		return
	}
	n := len(grp.questions)
	at := p.items.At(n + 1)
	offset := p.offset(grp, at)
	if step < 0 && offset == 0 && at > 0 {
		p.items.Move(-1, n+1)
		p.scrollID, p.scroll = grp.questions[at-1].ID, p.hidden(grp, at-1)
		return
	}
	if at < n {
		lines := min(scrollStep, max(1, p.space-2)) // never past a line that was not shown
		p.scrollID = grp.questions[at].ID
		p.scroll = max(0, min(offset+step*lines, p.hidden(grp, at)))
	}
}

// settleScroll starts a newly focused card at its top, and keeps the answer in view while
// it is typed, and the choices once one is picked.
func (p *Page) settleScroll(grp group, sheet render.Rect) {
	p.sheetW, p.space = sheet.W, sheetLines(sheet)
	at := p.items.At(len(grp.questions) + 1)
	p.scroll = p.offset(grp, at)
	picked := p.picked
	p.scrollID, p.picked = "", ""
	if at == len(grp.questions) {
		return
	}
	q := grp.questions[at]
	p.scrollID = q.ID

	// Lines are counted from the card's top border. The card ends with the choices, the
	// answer's label, the answer and the bottom border.
	innerW := cardInnerW(p.sheetW - 4)
	end := p.cardHeight(grp, at, p.sheetW-4) - 2
	label := end - p.answerHeight(q, innerW)
	switch {
	case p.editing && p.editID == q.ID:
		_, caret, _ := render.WrapInput(p.editor.String(), p.editor.Cursor(), max(innerW-2, 10))
		caret = min(label+1+caret, end)
		p.reveal(label, end)
		p.reveal(caret, caret)
	case picked == q.ID:
		opts := choices(q)
		chosen := label - len(opts) + max(0, slices.Index(opts, p.drafts[q.ID]))
		p.reveal(label-len(opts), label-1)
		p.reveal(chosen, chosen)
	}
	p.scroll = p.offset(grp, at)
}

// reveal scrolls the least that shows a card's lines from first to last. If they do not
// all fit, it shows the first ones.
func (p *Page) reveal(first, last int) {
	p.scroll = max(p.scroll, last-(p.space-2))
	p.scroll = max(0, min(p.scroll, first-1))
}

// drawCutCard draws the part of a card of h lines that fits in box, and on its border how
// many lines are hidden above and below.
func (p *Page) drawCutCard(c page.Canvas, s page.Snapshot, box render.Rect, h, offset, num int, q domain.Record, focused bool) {
	whole := c
	whole.Screen = render.NewScreen(box.W, h)
	p.drawCard(whole, s, render.Rect{W: box.W, H: h}, num, q, focused)

	offset = max(0, min(offset, h-box.H))
	for y := range box.H {
		from := offset + y
		if y == 0 {
			from = 0
		} else if y == box.H-1 {
			from = h - 1
		}
		for x := range box.W {
			c.Screen.SetCell(box.X+x, box.Y+y, whole.Screen.CellAt(x, from))
		}
	}
	if x, y, on := whole.Screen.Cursor(); on && y > offset && y < offset+box.H-1 {
		c.Screen.SetCursor(box.X+x, box.Y+y-offset, true)
	}
	bg := whole.Screen.CellAt(0, 0).BG
	mark := func(y int, arrow string, n int) {
		if n > 0 {
			c.Screen.DrawTruncated(box.X+2, y, box.W-4, fmt.Sprintf(" %s %d more %s ", arrow, n, lineWord(n)), c.Palette.Muted, bg, 0)
		}
	}
	mark(box.Y, "↑", offset)
	mark(box.Y+box.H-1, "↓", h-box.H-offset)
}

func lineWord(n int) string {
	if n == 1 {
		return "line"
	}
	return "lines"
}

// badgeLabel is a card's status, or what is being done to its answer.
func (p *Page) badgeLabel(q domain.Record) string {
	switch {
	case p.editing && p.editID == q.ID:
		return "EDITING"
	case strings.TrimSpace(p.drafts[q.ID]) != "":
		return "DRAFTED"
	}
	return strings.ToUpper(q.StringProp("status"))
}

// titleWidth is the space that the number and status badges leave for the title.
func (p *Page) titleWidth(num int, q domain.Record, innerW int) int {
	const padding = 3 // two cells inside each badge and one after it
	extra := 0
	if bb := domain.BatchBadge(q); bb != "" {
		extra = runewidth.StringWidth(bb) + padding
	}
	return max(innerW-runewidth.StringWidth("Q"+strconv.Itoa(num))-runewidth.StringWidth(p.badgeLabel(q))-2*padding-extra, 10)
}

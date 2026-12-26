package agents

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// drawWaiting puts the count into the top border and the newest message into the bottom one,
// so that the terminal between them does not move.
func drawWaiting(c page.Canvas, r render.Rect, w page.Waiting, s page.Snapshot) {
	if w.Count == 0 || r.W < 20 {
		return
	}
	pal := c.Palette
	count := fmt.Sprintf(" ✉ %d waiting ", w.Count)
	countW := render.StringWidth(count)
	c.Screen.DrawText(r.X+r.W-2-countW, r.Y, countW, count, pal.Bg, w.Mark, vt.AttrBold)

	now := time.Now()
	if s != nil {
		now = s.Now()
	}
	age := " " + domain.ShortAge(now.Sub(w.Newest.CreatedAt)) + " "
	ageW := render.StringWidth(age)
	bg := pal.Bg
	if w.Themed {
		bg = w.Bg
	}
	y, x, maxX := r.Y+r.H-1, r.X+2, r.X+r.W-2-ageW
	from := render.Truncate(domain.FirstLine(w.Newest.StringProp("from")), max(8, r.W/3))
	line := fmt.Sprintf(" ✉ from %s: “%s” ", from, domain.HideSecrets(domain.FirstLine(w.Newest.StringProp("text"))))
	if note := w.Newest.StringProp("note"); note != "" { // first, so that a long text cannot push it out
		line = fmt.Sprintf(" ✉ %s · %s", note, strings.TrimPrefix(line, " ✉ "))
	}
	c.Screen.DrawTruncated(x, y, maxX-x-1, line, w.Mark, bg, 0)
	c.Screen.DrawText(maxX, y, ageW, age, pal.Muted, bg, 0)
}

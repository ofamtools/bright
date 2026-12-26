package runs

import (
	"fmt"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// place is where an option of a setting stands: they go on in the next line when one is full.
type place struct{ x, line, w int }

func placeOptions(opts []option, w int) (out []place, lines int) {
	x, line := 0, 0
	for _, o := range opts {
		ow := min(render.StringWidth(o.name())+2, w)
		if x > 0 && x+ow > w {
			x, line = 0, line+1
		}
		out = append(out, place{x, line, ow})
		x += ow + 1
	}
	return out, line + 1
}

// settingRow draws a setting: its options with the chosen one filled, or its text.
func (p *Page) settingRow(c page.Canvas, x, w int, set setting, index int, focused bool, kind string) block {
	pal := c.Palette
	valueX, valueW := x+labelW+1, w-labelW-2
	spots, h := placeOptions(set.options(), valueW)
	if len(spots) == 0 {
		h = 1
	}
	return block{h: h, focused: focused, draw: func(y int) {
		bg := rowBack(c, x, y, w, h, focused, false)
		hit(c, x, y, w, h, kind, index, 0)
		c.Screen.DrawTruncated(x+1, y, labelW-1, set.name(), pal.Muted, bg, 0)
		if len(spots) == 0 {
			c.Screen.DrawTruncated(valueX+1, y, valueW-1, set.value(), pal.Text, bg, 0)
			return
		}
		at := -1
		if focused {
			if at = p.edit.option(); at < 0 {
				at = set.chosen()
			}
		}
		for i, spot := range spots {
			fg, back, attr := pal.TextDim, bg, vt.Attr(0)
			if i == set.chosen() {
				fg, back, attr = pal.Bg, pal.Violet, vt.AttrBold
			}
			if i == at {
				attr |= vt.AttrUnderline | vt.AttrBold
				if i != set.chosen() {
					fg = pal.Text
				}
			}
			ox, oy := valueX+spot.x, y+spot.line
			c.Screen.FillRect(render.Rect{X: ox, Y: oy, W: spot.w, H: 1}, ' ', fg, back, 0)
			c.Screen.DrawTruncated(ox+1, oy, spot.w-2, set.options()[i].name(), fg, back, attr)
			hit(c, ox, oy, spot.w, 1, kind, index, i+1)
		}
	}}
}

func (p *Page) drawChange(c page.Canvas, s page.Snapshot) string {
	a, pal, e := c.Area, c.Palette, p.edit
	x, w := a.X+2, a.W-4
	end := c.Screen.DrawTruncated(x, a.Y, w, e.target().name(), pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(end+3, a.Y, x+w-end-3, "Every change is saved at once · u takes it back", pal.Muted, pal.Bg, 0)
	most := max(2, a.H/6)
	lines := render.Wrap(e.story(s), min(w, 150))
	if len(lines) > most {
		lines = append(lines[:most-1:most-1], render.Truncate(lines[most-1]+" …", w))
	}
	y := a.Y + 1
	for _, line := range lines {
		c.Screen.DrawTruncated(x, y, w, line, pal.TextDim, pal.Bg, 0)
		y++
	}
	y++
	leftAt := e.leftAt()
	for i, set := range e.head() {
		row := p.settingRow(c, x, w, set, i, !e.onRight() && leftAt == i, "left")
		row.draw(y)
		y += row.h
	}
	c.Screen.DrawText(x+1, y, labelW-1, "Starts", pal.Muted, pal.Bg, 0)
	c.Screen.DrawTruncated(x+labelW+2, y, w-labelW-3, starts(e.pipeline(), s), pal.Text, pal.Bg, 0)
	y += 2

	bottom := a.Y + a.H - 2
	left := render.Rect{X: x, Y: y, W: w * 36 / 100, H: bottom - y}
	right := render.Rect{X: x + left.W + 3, Y: y, W: w - left.W - 3, H: bottom - y}
	if !p.wide() {
		left.W, left.H = w, min(len(e.steps())+2, max(4, (bottom-y)*2/5))
		right = render.Rect{X: x, Y: y + left.H + 1, W: w, H: bottom - y - left.H - 1}
	}
	drawStack(c, left, p.stepRows(c, s, left))
	drawStack(c, right, p.stepSide(c, right))
	return p.changeHint()
}

// starts says when a pipeline starts, from the schedules that there are for it.
func starts(id string, s page.Snapshot) string {
	for rec := range s.Records("schedule") {
		args, _ := rec.Props["args"].(map[string]any)
		if rec.StringProp("action") == "pipeline.run" && domain.FormatValue(args["id"]) == id {
			return "when you say so, and by the schedule “" + rec.Title() + "”"
		}
	}
	return "when you say so, with r"
}

func (p *Page) stepRows(c page.Canvas, s page.Snapshot, area render.Rect) []block {
	pal, e, x, w := c.Palette, p.edit, area.X, area.W
	before, at := len(e.head()), e.leftAt()
	out := []block{heading(c, x, w, "STEPS", fmt.Sprint(len(e.steps())))}
	row := func(i int, draw func(y int, bg vt.Color)) {
		out = append(out, block{h: 1, focused: i == at, draw: func(y int) {
			bg := rowBack(c, x, y, w, 1, i == at && !e.onRight(), i == at)
			hit(c, x, y, w, 1, "left", i, 0)
			draw(y, bg)
		}})
	}
	for i, step := range e.steps() {
		row(before+i, func(y int, bg vt.Color) {
			const doerW = 11
			doer := who(step.StringProp("stepKind"), step.StringProp("harness"), step.StringProp("expect"))
			c.Screen.DrawText(x+1, y, 2, fmt.Sprintf("%2d", i+1), pal.Muted, bg, 0)
			fg, attr := render.StarredText(step.BoolProp("starred"), pal.Text, 0, pal)
			c.Screen.DrawTruncated(x+4, y, w-doerW-6, recordName(step), fg, bg, attr)
			c.Screen.DrawTruncated(x+w-doerW-1, y, doerW, doer, whoColor(step.StringProp("stepKind"), pal, doer == "you"), bg, 0)
		})
	}
	row(before+len(e.steps()), func(y int, bg vt.Color) {
		c.Screen.DrawText(x+4, y, w-4, "+ Add a step", pal.Cyan, bg, 0)
	})
	return out
}

func (p *Page) stepSide(c page.Canvas, area render.Rect) []block {
	pal, e, x, w := c.Palette, p.edit, area.X, area.W
	at := e.stepAt()
	if e.writtenInside() {
		return texts(c, x, w, render.Wrap("The steps of this pipeline are written inside it as text, so they can't be chosen here. They run as before. e opens the text.", w), pal.Muted, 0)
	}
	if at < 0 {
		return texts(c, x, w, render.Wrap("A step is something that an agent, a command, Bright or you do. They go one after the other, and each gets what the ones before it gave.", w), pal.Muted, 0)
	}
	out := []block{heading(c, x, w, fmt.Sprintf("STEP %d", at+1), recordName(e.steps()[at]))}
	row, _ := e.cursor()
	for i, set := range e.settings() {
		out = append(out, p.settingRow(c, x, w, set, i, e.onRight() && row == i, "setting"))
	}
	out = append(out, blank())
	for _, fact := range stepFacts(e.steps(), at, e.alsoIn()) {
		out = append(out, labelled(c, x+1, w-1, fact[0], fact[1], 3)...)
	}
	return out
}

func (p *Page) changeHint() string {
	e := p.edit
	if set, ok := e.focused(); ok {
		out := "enter changes it"
		if len(set.options()) > 0 {
			out = "h l choices · space sets"
		}
		if e.onRight() {
			return out + " · tab steps · esc back to the steps"
		}
		return out + " · j k down to the steps · r start it · esc back"
	}
	if _, ok := e.step(); ok {
		return "enter its settings · a add a step · J K move it · d take it out · e everything about it · esc back"
	}
	return "enter add a step · o add with every field · esc back"
}

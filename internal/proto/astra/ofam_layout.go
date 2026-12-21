package astra

import (
	"fmt"
	"slices"
	"strings"
)

func tone(p palette, status string) ink {
	switch status {
	case "done":
		return p.Emerald
	case "open", "review":
		return p.Amber
	default:
		return p.Cyan
	}
}
func choices(c canvas, p palette, w, h int, input *buffer, labels []string, pos int) {
	ids := fuzzy(input.String(), labels)
	x := max(3, (w-60)/2)
	width := min(60, w-x-2)
	bar := c.strip(x, 7, width, p.SurfaceHi)
	bar.col(x+1, 7, 6, p.TextDim, "Find")
	bar.input(x+7, 7, width-16, p.Text, input, true)
	bar.col(x+width-8, 7, 8, p.Cyan, fmt.Sprintf("%d/%d", min(pos+1, len(ids)), len(ids)))
	if len(ids) == 0 {
		c.line(x+3, 10, p.Amber, "No matches · try fewer letters")
		return
	}
	size := max(1, h-12)
	start := max(0, pos-size+1)
	for i, id := range ids[start:min(len(ids), start+size)] {
		y := 9 + i
		r := c.pick(x, y, width, i+start == pos)
		label, detail, has := strings.Cut(labels[id], "   ·   ")
		if has {
			r.col(x+3, y, width-16, p.Text, label)
			r.col(x+width-11, y, 10, p.TextDim, detail)
		} else {
			r.col(x+3, y, width-4, p.Text, label)
		}
	}
}
func links(c canvas, p palette, x, y, width int, g graph, row noun) {
	for i, k := range row.links() {
		other := g[g.find(row[k])]
		top := y + 3*i
		c.col(x, top, width, p.TextDim, k[1:])
		c.col(x, top+1, width, p.Cyan, other["title"])
	}
}
func drawBrief(c canvas, p palette, w, h int, g graph, row noun) {
	c.pick(2, 5, min(w-4, 42), true).line(5, 5, tone(p, row["status"]), row["status"])
	c.line(3, 8, p.Text, row["note"])
	top := choose(h < 22, 10, 11)
	c.title(3, top, p.Accent, "Connections")
	for i, k := range row.links() {
		n := g[g.find(row[k])]
		y := top + choose(h < 22, 1, 2)*(i+1)
		c.col(3, y, 13, p.TextDim, k[1:])
		c.col(17, y, min(48, w-32), p.Cyan, n["title"])
		c.line(min(67, w-13), y, tone(p, n["status"]), n["status"])
	}
}
func drawBands(c canvas, p palette, w, h int, g graph, ids []int, pos int, expanded bool) {
	row := g[ids[pos]]
	side := w >= 76
	edge := choose(side, 2*w/3, w-2)
	if !expanded || side {
		step := min(5, max(2, (h-7)/len(ids)))
		for i, id := range ids {
			n := g[id]
			y := 5 + step*i
			r := c.pick(2, y, edge-3, i == pos)
			if edge >= 66 || step < 3 {
				r.col(5, y, 13, p.Accent, n["kind"])
				r.col(19, y, edge-31, p.Text, n["title"])
			} else {
				r.col(5, y, edge-17, p.Text, n["title"])
				c.col(5, y+1, 14, p.Accent, n["kind"])
				c.col(20, y+1, edge-22, p.TextDim, n["owner"])
			}
			r.col(edge-10, y, 9, tone(p, n["status"]), n["status"])
			c.col(5, y+choose(edge < 66 && step >= 3, 2, 1), edge-7, p.TextDim, n["note"])
			if step >= 5 && edge >= 66 {
				c.col(5, y+2, edge-8, p.Cyan, "↳  "+g.value(n, n.links()[0]))
			}
		}
	}
	if side || expanded {
		x := choose(side, edge+2, 3)
		c.title(x, 5, choose(side, p.Accent, p.Focus), choose(expanded, "Linked work · status", "Linked work"))
		if expanded {
			for i, k := range row.links() {
				n := g[g.find(row[k])]
				c.col(x, 7+3*i, w-x-1, p.Cyan, n["title"])
				c.line(x, 8+3*i, tone(p, n["status"]), n["status"]+"   ·   "+n["owner"])
			}
		} else {
			links(c, p, x, 7, w-x-1, g, row)
		}
	}
}
func drawTree(c canvas, p palette, w, h int, g graph, ids, all, levels []int, pos int) {
	edge := min(85, w-2)
	for i, id := range ids {
		n := g[id]
		depth := levels[slices.Index(all, id)]
		y := 5 + choose(h < 21, 2, 3)*i
		r := c.pick(2, y, edge-2, i == pos)
		x := 5 + depth*3
		if depth > 0 {
			branch := "└─"
			for _, next := range ids[i+1:] {
				d := levels[slices.Index(all, next)]
				if d <= depth {
					if d == depth {
						branch = "├─"
					}
					break
				}
			}
			r.col(x-3, y, 3, p.Muted, branch)
		}
		r.col(x, y, edge-x-22, p.Text, n["title"])
		r.col(edge-21, y, 10, tone(p, n["status"]), n["status"])
		r.col(edge-10, y, 9, p.TextDim, n["owner"])
		c.col(x, y+1, edge-x-2, p.TextDim, n["kind"]+"   ·   "+n["note"])
	}
}
func drawSignals(c canvas, p palette, w int, g graph, ids []int, pos int, events [][]string, n int, paused bool) {
	c.line(3, 5, p.TextDim, choose(paused, "Frozen", "Live")+"    /    Lane activity")
	for i, id := range ids {
		row := g[id]
		x := 3 + 6*i
		r := c.pick(x, 7, 4, pos == i)
		r.col(x+2, 7, 2, tone(p, row["status"]), choose(row["status"] == "done", "✓", "●"))
	}
	row := g[ids[pos]]
	c.title(3, 10, tone(p, row["status"]), row["status"])
	c.line(3, 12, p.Text, row["note"])
	for i := range 3 {
		seq := n + 3 - i
		c.col(3, 15+i, 8, p.Muted, fmt.Sprintf("%03d", seq))
		c.line(12, 15+i, choose(i == 0, p.Text, p.TextDim), events[pos][(seq-1)%len(events[pos])])
	}
	if w >= 76 {
		links(c, p, w*2/3, 6, w/3-1, g, row)
	}
}

package agents

import "bright/internal/render"

// tile is where the pane at row goes.
type tile struct {
	row  int
	rect render.Rect
}

func tiles(r render.Rect, count, active int, layout string) []tile {
	if count <= 0 {
		return nil
	}
	if count == 1 || layout == "focus" {
		return []tile{{active, r}}
	}
	out := make([]tile, 0, count)
	switch layout {
	case "columns":
		w := r.W / count
		for i := range count {
			tw := w
			if i == count-1 {
				tw = r.W - i*w
			}
			out = append(out, tile{i, render.Rect{X: r.X + i*w, Y: r.Y, W: tw, H: r.H}})
		}

	case "stack":
		left := r.W * 55 / 100
		out = append(out, tile{active, render.Rect{X: r.X, Y: r.Y, W: left, H: r.H}})
		h := r.H / (count - 1)
		for i := range count {
			if i == active {
				continue
			}
			y, th := (len(out)-1)*h, h
			if len(out) == count-1 {
				th = r.H - y
			}
			out = append(out, tile{i, render.Rect{X: r.X + left, Y: r.Y + y, W: r.W - left, H: th}})
		}

	default:
		const cols = 2
		rows := (count + cols - 1) / cols
		w, h := r.W/cols, r.H/rows
		for i := range count {
			col, row := i%cols, i/cols
			tw, th := w, h
			if col == cols-1 {
				tw = r.W - col*w
			}
			if row == rows-1 {
				th = r.H - row*h
			}
			out = append(out, tile{i, render.Rect{X: r.X + col*w, Y: r.Y + row*h, W: tw, H: th}})
		}
	}
	return out
}

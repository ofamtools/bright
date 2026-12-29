package astra

import (
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-edit/textedit"
)

func hyperSet() proto.Set {
	return set("tui-design-hyperskills", "Pulse", "Live measurements keep their units, sample identity and drill-down context as focus moves through the runner pool.", dashboard, pools, latency, budget, runnerPicker, transfer)
}

func meter(c canvas, x, y, width, value, total int, fg, bg ink) {
	cells := max(0, width) * min(total, max(0, value)) * 8 / total
	c.col(x, y, width, bg, strings.Repeat("─", max(0, width)))
	bar := strings.Repeat("█", cells/8)
	if cells%8 != 0 {
		bar += string([]rune(" ▏▎▍▌▋▊▉")[cells%8])
	}
	c.col(x, y, width, fg, bar)
}
func sample(id, n int) int {
	pattern := []int{21, 30, 20, 18, 22, 23, 49, 43, 39, 14, 25, 31, 22, 34, 30, 18, 12, 26, 32, 38, 31, 20, 24, 36}
	return pattern[(n+len(pattern)+id*7)%len(pattern)] + id*20
}
func spark(id, n, count int) string {
	var s strings.Builder
	for j := n - count + 1; j <= n; j++ {
		s.WriteRune([]rune("▁▂▃▄▅▆▇█")[min(7, sample(id, j)*8/100)])
	}
	return s.String()
}
func runner(i int) string { return []string{"iris-1", "atlas-2", "cedar-4"}[i] }
func dashboard() proto.Component {
	pos, n, beat := 0, 24, 0
	hold, zoom := false, false
	return view{proto.KindPage, "Pool monitor", "Jump to a runner and freeze a sample to inspect CPU usage.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Cyan, "BUILD   /   CPU")
		c.line(22, 1, choose(hold || zoom, p.Amber, p.TextDim), fmt.Sprintf("%s    sample %03d", choose(hold || zoom, "Frozen", "Live"), n))
		c.line(5, 4, p.TextDim, "Runner")
		c.line(19, 4, p.TextDim, "Now")
		c.line(29, 4, p.TextDim, "Last 20 samples")
		if w > 62 {
			c.line(54, 4, p.TextDim, "Job")
		}
		for i := range 3 {
			y := 6 + 2*i
			value := sample(i, n)
			r := c.pick(2, y, min(w-4, 70), pos == i && !zoom)
			r.col(5, y, 13, p.Text, fmt.Sprintf("%d  %s", i+1, runner(i)))
			r.col(18, y, 8, p.Text, fmt.Sprintf("%3d%%", value))
			r.col(29, y, 20, choose(value >= 75, p.Amber, p.Cyan), spark(i, n, 20))
			if w > 62 {
				r.line(54, y, p.TextDim, []string{"lint", "replay", "integration"}[i])
			}
		}
		x, y := 3, 13
		if w >= 100 {
			x = 72
			y = 4
		}
		c.title(x, y, choose(zoom, p.Focus, p.Accent), runner(pos)+"   /   "+choose(zoom, "Snapshot", "Headroom"))
		if zoom {
			for i := range 3 {
				c.line(x, y+2+i, p.Text, fmt.Sprintf("#%03d    %2d%% used", n-i, sample(pos, n-i)))
			}
		} else {
			free := 100 - sample(pos, n)
			meter(c, x, y+2, min(w-x-3, 24), free, 100, p.Emerald, p.Muted)
			c.line(x, y+3, p.TextDim, fmt.Sprintf("%d%% available", free))
		}
	}, func() (b bindings) {
		if zoom {
			b.add("esc", "pool", toggle(&zoom))
			return
		}
		b.move(&pos, 3)
		for i := range 3 {
			b.add(strconv.Itoa(1+i), runner(i), func() { pos = i })
		}
		b.add("enter", "snapshot", toggle(&zoom))
		b.add("space", choose(hold || zoom, "live", "freeze"), toggle(&hold))
		return
	}, func() bool {
		if hold || zoom {
			return false
		}
		beat++
		if beat%8 != 0 {
			return false
		}
		n++
		return true
	}}
}
func pools() proto.Component {
	groups := []string{"Build", "Review", "Docs"}
	jobs := [][]string{{"Lint packages", "Replay suite", "Integration"}, {"Patch audit", "API diff"}, {"Site index", "Link check", "Examples"}}
	group := 0
	selected := [3]int{}
	level := 0
	buf := textedit.New("")
	return view{proto.KindList, "Runner browser", "Open a pool, filter jobs and return to the same row.", func(c canvas, p palette, w, h int) {
		ids := matches(buf.String(), jobs[group])
		c.title(2, 1, p.Text, "Runners    /    "+groups[group])
		wide := w >= 70
		x := choose(wide, 21, 2)
		if wide || level == 0 {
			c.line(3, 4, p.Cyan, "Pool")
			for i, g := range groups {
				r := c.pick(2, 6+i*2, 16, i == group && level == 0)
				r.col(5, 6+i*2, 11, choose(i == group, p.Cyan, p.Text), g)
			}
		}
		if wide || level == 1 {
			c.line(x, 4, p.Cyan, "Job")
			for i, id := range ids {
				r := c.pick(x, 6+i*2, 21, level == 1 && i == selected[group])
				r.col(x+3, 6+i*2, 18, p.Text, jobs[group][id])
			}
			if level == 1 {
				c.line(x, 13, p.Muted, "/")
				c.input(x+2, 13, 20, p.Text, buf, true)
			}
			if len(ids) == 0 {
				c.line(x, 6, p.Amber, "No matching jobs")
			}
		}
		if (wide || level == 2) && len(ids) > 0 {
			col := choose(wide, 46, 2)
			id := ids[selected[group]]
			c.line(col, 4, choose(level == 2, p.Focus, p.Cyan), "Allocation")
			c.title(col, 6, p.Text, jobs[group][id])
			c.line(col, 8, p.TextDim, runner(id))
			c.line(col, 9, p.Text, fmt.Sprintf("%d MiB reserved", 256*(group+1)*(id+1)))
		}
	}, func() (b bindings) {
		switch level {
		case 0:
			b.move(&group, len(groups))
			b.add("enter/right", "jobs", func() { level++ })
		case 1:
			ids := matches(buf.String(), jobs[group])
			b.input(buf, "filter", func() { selected[group] = 0 })
			b.move(&selected[group], len(ids))
			if len(ids) > 0 {
				b.add("enter", "allocation", func() { level++ })
			}
			if buf.Len() > 0 {
				b.add("esc", "clear", func() { selected[group] = idsOrZero(ids, selected[group]); buf.Clear() })
			} else {
				b.add("esc", "pools", func() { level-- })
			}
		case 2:
			b.add("esc/left", "jobs", func() { level-- })
		}
		return
	}, nil}
}
func idsOrZero(ids []int, i int) int {
	if len(ids) == 0 {
		return 0
	}
	return ids[i]
}

func latency() proto.Component {
	pos := 3
	relative := false
	times := []int{13, 24, 35, 89, 41, 12}
	return view{proto.KindRecord, "Slow run", "Scrub the critical path and switch between milliseconds and share.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Text, "Run 193   /   atlas-2")
		c.line(3, 3, p.TextDim, "Replay    214 ms total    ·    "+choose(relative, "share of run", "elapsed time"))
		for i, step := range []string{"Resolve", "Spawn", "Read", "Resize", "Paint", "Flush"} {
			y := 5 + 2*i
			r := c.pick(2, y, min(w-4, 74), i == pos)
			r.col(5, y, 10, p.Text, step)
			value := times[i]
			r.col(16, y, 8, p.Text, choose(relative, fmt.Sprintf("%3d %%", 100*value/214), fmt.Sprintf("%3d ms", value)))
			meter(r, 25, y, min(w-29, 48), value, choose(relative, 214, 100), choose(value > 80, p.Amber, p.Cyan), p.Muted)
		}
		c.line(3, 18, p.TextDim, []string{"Resolved task graph", "Started pane 07", "Loaded screen snapshot", "Exceeded the 80 ms resize budget by 9 ms", "Drew 1920 cells", "Wrote 4 KiB"}[pos])
	}, func() (b bindings) { b.move(&pos, len(times)); b.add("tab", "units", toggle(&relative)); return }, nil}
}

func budget() proto.Component {
	limits := []*buffer{textedit.New("55"), textedit.New("75"), textedit.New("85")}
	saved := []int{55, 75, 85}
	pos := 0
	msg := ""
	return view{proto.KindForm, "CPU alerts", "Edit each runner’s threshold and preview the alert before applying.", func(c canvas, p palette, w, h int) {
		c.title(3, 1, p.Text, "CPU alert   /   sample 024")
		c.line(5, 4, p.TextDim, "Runner")
		c.line(18, 4, p.TextDim, "Saved")
		c.line(30, 4, p.TextDim, "Limit %")
		c.line(42, 4, p.TextDim, "Preview")
		for i, f := range limits {
			y := 6 + i*3
			r := c.pick(2, y, min(68, w-4), pos == i)
			r.col(5, y, 10, p.Text, runner(i))
			r.col(18, y, 8, p.TextDim, fmt.Sprintf("%d%%", saved[i]))
			r.input(30, y, 8, p.Text, f, pos == i)
			n, e := strconv.Atoi(f.String())
			if e != nil || n < 1 || n > 100 {
				r.line(42, y, p.Rose, "Use 1–100")
				continue
			}
			val := sample(i, 24)
			r.line(42, y, choose(val >= n, p.Amber, p.Emerald), fmt.Sprintf("%2d%%   %s", val, choose(val >= n, "Alert", "OK")))
			meter(c, 5, y+1, min(w-8, 32), n, 100, p.Cyan, p.Muted)
		}
		c.line(3, 16, p.Emerald, msg)
	}, func() (b bindings) {
		b.input(limits[pos], "limit", func() { msg = "" })
		b.add("tab", "runner", cycle(&pos, 3))
		dirty := false
		for i, f := range limits {
			if f.String() != strconv.Itoa(saved[i]) {
				dirty = true
			}
		}
		b.add("enter", "apply", func() {
			var next []int
			for i, f := range limits {
				n, e := strconv.Atoi(f.String())
				if e != nil || n < 1 || n > 100 {
					pos = i
					return
				}
				next = append(next, n)
			}
			saved = next
			msg = "✓ Applied all three thresholds"
		})
		if dirty {
			b.add("esc", "discard", func() {
				for i, f := range limits {
					f.Set(strconv.Itoa(saved[i]))
				}
			})
		}
		return
	}, nil}
}
func runnerPicker() proto.Component {
	pos, assigned := 1, 1
	open := true
	return view{proto.KindOverlay, "Handoff", "Compare free memory before moving the replay job.", func(c canvas, p palette, w, h int) {
		x, y := max(2, (w-54)/2), max(1, h/2-5)
		c.title(x, y, p.Text, "Replay   /   "+runner(assigned))
		if !open {
			c.line(x, y+3, p.Focus, "› Change runner")
			return
		}
		c.line(x, y+2, p.Cyan, "Available memory   ·   requires 512 MiB")
		for i, n := range []int{896, 640, 256} {
			row := y + 4 + i*2
			r := c.pick(x, row, min(w-4, 50), i == pos)
			r.col(x+3, row, 10, p.Text, runner(i))
			meter(r, x+14, row, 16, n, 1024, choose(n < 512, p.Amber, p.Emerald), p.Muted)
			r.line(x+33, row, p.Text, fmt.Sprintf("%3d MiB", n))
		}
		if pos == 2 {
			c.line(x, y+10, p.Amber, "Short by 256 MiB · select another runner")
		}
	}, func() (b bindings) {
		if !open {
			b.add("enter", "open", toggle(&open))
			return
		}
		b.move(&pos, 3)
		if pos != 2 {
			b.add("enter", "assign", func() { assigned = pos; open = false })
		}
		b.add("esc", "cancel", func() { pos = assigned; open = false })
		return
	}, nil}
}

func transfer() proto.Component {
	sent := 12
	pause, offline, retried := false, false, false
	return view{proto.KindFeedback, "Cache restore", "Recover a stalled transfer without repeating completed chunks.", func(c canvas, p palette, w, h int) {
		c.title(3, 2, p.Text, "Restore   /   replay fixtures")
		c.line(3, 4, p.TextDim, "cache-19    ·    atlas-2")
		meter(c, 3, 7, min(w-6, 64), sent, 96, choose(offline, p.Amber, p.Cyan), p.Muted)
		c.title(3, 9, p.Text, fmt.Sprintf("%3d / 96 MiB    %3d%%", sent, 100*sent/96))
		state := "Receiving"
		if pause {
			state = "Paused"
		} else if offline {
			state = "Disconnected · chunk 4 timed out"
		} else if sent == 96 {
			state = "Verified · ready for replay"
		}
		c.line(3, 11, choose(offline || pause, p.Amber, p.Emerald), state)
		c.line(3, 14, p.Focus, "› "+choose(offline, "Reconnect", choose(sent == 96, "New run", choose(pause, "Continue", "Pause"))))
		if retried {
			c.line(3, 16, p.TextDim, "Recovered at 48 MiB · 1 retry")
		}
	}, func() (b bindings) {
		switch {
		case offline:
			b.add("r", "reconnect", func() { offline = false; retried = true })
		case sent == 96:
			b.add("r", "new run", func() { sent = 0; retried = false })
		default:
			b.add("space", choose(pause, "continue", "pause"), toggle(&pause))
		}
		return
	}, func() bool {
		if pause || offline || sent == 96 {
			return false
		}
		sent++
		offline = sent == 48 && !retried
		return true
	}}
}

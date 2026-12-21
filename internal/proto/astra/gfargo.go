package astra

import (
	"fmt"
	"strconv"
	"strings"

	"bright/internal/proto"
	"bright/internal/textedit"
)

func gfargoSet() proto.Set {
	return set("tui-design-gfargo", "Checkpoint", "Stable panels collapse to drill-down, with reversible selection, explicit receipts and a log that waits while you read.", reviewDesk, reviewQueue, hunks, retryForm, actionFinder, tail)
}
func (b *bindings) browse(pos *int, n int) {
	if n < 2 {
		return
	}
	b.add("j/down", "next", cycle(pos, n))
	b.add("k/up", "prev", func() { *pos = (*pos + n - 1) % n })
}
func reviewDesk() proto.Component {
	titles := []string{"Resize replay", "Archive closed tasks", "Preserve draft", "Render wide glyphs", "Restore tabs"}
	files := []string{"replay.go", "archive.go", "draft.go", "cells.go", "tabs.go"}
	status := []string{"failed", "ready", "review", "failed", "ready"}
	detail := false
	pos, job := 0, 0
	return view{proto.KindPage, "Review desk", "Walk the queue, inspect a job and rerun a failed check.", func(c canvas, p palette, w, h int) {
		wide := w >= 76
		x := choose(wide, min(w/2+3, 48), 2)
		c.title(2, 1, p.Text, "bright  /  pull requests")
		c.line(31, 1, p.TextDim, fmt.Sprintf("%d of %d", pos+1, len(titles)))
		if wide || !detail {
			edge := choose(wide, x-3, w-3)
			c.line(2, 3, p.Cyan, "1   Queue")
			for i, t := range titles {
				y := 5 + 2*i
				r := c.pick(2, y, edge-2, i == pos && !detail)
				r.col(5, y, 5, choose(i == pos, p.Cyan, p.TextDim), fmt.Sprintf("#%d", 184-i))
				r.col(11, y, edge-20, p.Text, t)
				r.col(edge-7, y, 7, choose(status[i] == "failed", p.Rose, p.TextDim), status[i])
			}
		}
		if wide || detail {
			c.line(x, 3, p.Cyan, fmt.Sprintf("2   Checks    /    #%d", 184-pos))
			c.title(x, 5, p.Text, titles[pos])
			c.line(x, 6, p.TextDim, "internal/ui/"+files[pos])
			for i, t := range []string{"Replay", "Build", "Lint"} {
				y := 8 + i*2
				failed := status[pos] == "failed" && i == 0
				r := c.pick(x, y, min(w-x-2, 40), detail && job == i)
				r.col(x+3, y, 10, p.Text, t)
				r.line(x+15, y, choose(failed, p.Rose, p.Emerald), choose(failed, "failed · timeout", "passed"))
			}
		}
		c.strip(1, h-2, w-2, p.Surface).line(3, h-2, p.TextDim, choose(detail, "CHECKS   Esc returns to queue", "QUEUE    Enter inspects checks"))
	}, func() (b bindings) {
		if detail {
			b.browse(&job, 3)
			if job == 0 && status[pos] == "failed" {
				b.add("r", "retry", func() { status[pos] = "review" })
			}
			b.add("esc/tab", "queue", toggle(&detail))
		} else {
			b.browse(&pos, len(titles))
			b.add("enter/tab", "checks", func() { detail = true; job = 0 })
		}
		return
	}, nil}
}

func reviewQueue() proto.Component {
	names := []string{"Replay on resize", "Sync review labels", "Inline answers", "Persist split ratios", "Limit retry count", "Draft recovery", "Queue empty state"}
	original := []string{"mina", "kai", "mina", "rui", "kai", "lin", "rui"}
	owners := append([]string{}, original...)
	marked := map[int]bool{}
	pos := 0
	buf := textedit.New("")
	edit := false
	receipt := ""
	return view{proto.KindList, "Assign reviews", "Mark across filters, assign to yourself and undo.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Text, "Needs review")
		c.line(19, 1, p.Cyan, fmt.Sprintf("%d marked", len(marked)))
		c.line(2, 3, choose(edit, p.Focus, p.Muted), "/")
		c.input(5, 3, w-8, p.Text, buf, edit)
		ids := matches(buf.String(), names)
		if len(ids) == 0 {
			c.line(3, 6, p.Amber, "No matching PRs · Esc clears filter")
		}
		edge := min(w-3, 70)
		for i, id := range ids {
			y := 6 + i
			r := c.pick(2, y, edge-2, pos == i && !edit)
			if marked[id] {
				r.line(4, y, p.Accent, "*")
			}
			r.col(7, y, 6, p.TextDim, fmt.Sprintf("#%d", 184-id))
			r.col(14, y, edge-29, p.Text, names[id])
			r.col(edge-14, y, 6, p.Cyan, owners[id])
			r.line(edge-6, y, p.TextDim, fmt.Sprintf("%3dh", 2+id*4))
		}
		c.line(3, 15, p.Emerald, receipt)
	}, func() (b bindings) {
		reset := func() { edit = false; buf.Clear(); pos = 0 }
		if edit {
			b.input(buf, "filter", func() { pos = 0 })
			b.add("enter", "keep", toggle(&edit))
			b.add("esc", "reset", reset)
			return
		}
		ids := matches(buf.String(), names)
		b.browse(&pos, len(ids))
		b.add("/", "filter", toggle(&edit))
		if len(ids) > 0 {
			b.add("space", "mark", func() {
				id := ids[pos]
				if marked[id] {
					delete(marked, id)
				} else {
					marked[id] = true
				}
			})
		}
		if len(marked) > 0 {
			b.add("enter", "assign", func() {
				receipt = fmt.Sprintf("Assigned %d to you", len(marked))
				for id := range marked {
					owners[id] = "you"
				}
				clear(marked)
			})
		}
		if receipt != "" {
			b.add("z", "reset assignments", func() { copy(owners, original); receipt = "" })
		}
		if buf.Len() > 0 {
			b.add("esc", "reset", reset)
		} else if len(marked) > 0 {
			b.add("esc", "unmark", func() { clear(marked) })
		}
		return
	}, nil}
}
func hunks() proto.Component {
	pos := 0
	checked := [3]bool{}
	return view{proto.KindRecord, "Patch reader", "Review individual hunks with a split or unified diff.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Text, "#184    internal/ui/replay.go")
		c.line(2, 3, p.Focus, fmt.Sprintf("Hunk %d / 3    %s", pos+1, choose(checked[pos], "[x] reviewed", "[ ] pending")))
		c.line(2, 5, p.TextDim, []string{"Keep the last usable width", "Apply size before repaint", "Record elapsed time"}[pos])
		before := []string{"width := 80", "screen.Paint()", "log.Done()"}[pos]
		after := []string{"width := pane.Width()", "screen.ResizeAndPaint()", "log.Done(elapsed)"}[pos]
		x, y := 2, 10
		if w >= 90 {
			x = w / 2
			y = 8
		}
		line := []int{23, 54, 62}[pos]
		c.line(2, 8, p.Rose, fmt.Sprintf("%3d   -   %s", line, before))
		c.line(x, y, p.Emerald, fmt.Sprintf("%3d   +   %s", line, after))
		n := 0
		for _, v := range checked {
			if v {
				n++
			}
		}
		c.line(2, 13, choose(n == 3, p.Emerald, p.TextDim), fmt.Sprintf("%d of 3 hunks reviewed", n))
	}, func() (b bindings) { b.browse(&pos, 3); b.add("space", "review", toggle(&checked[pos])); return }, nil}
}
func retryForm() proto.Component {
	fields := []*buffer{textedit.New("replay"), textedit.New("2")}
	pos := 0
	err, done := "", ""
	return view{proto.KindForm, "Retry policy", "Set a job name and retry limit, then save the policy.", func(c canvas, p palette, w, h int) {
		c.title(3, 1, p.Text, "Pipeline  /  Retry policy")
		for i, label := range []string{"Job", "Retries"} {
			y := 4 + i*4
			r := c.pick(2, y, min(w-4, 58), i == pos)
			r.col(5, y, 11, p.TextDim, label)
			r.input(17, y, min(w-20, 40), p.Text, fields[i], pos == i)
			c.line(17, y+1, p.Muted, []string{"Required · match the job name", "0–5 attempts · 0 disables retries"}[i])
		}
		c.line(3, 12, choose(err != "", p.Rose, p.Emerald), err+done)
	}, func() (b bindings) {
		clearNote := func() { err = ""; done = "" }
		b.input(fields[pos], "edit", clearNote)
		b.add("tab/backtab", "field", cycle(&pos, 2))
		b.add("enter", "save", func() {
			clearNote()
			name := strings.TrimSpace(fields[0].String())
			n, e := strconv.Atoi(fields[1].String())
			if name == "" {
				pos = 0
				err = "Enter the job name."
				return
			}
			if e != nil || n < 0 || n > 5 {
				pos = 1
				err = "Retries must be an integer from 0 to 5."
				return
			}
			done = fmt.Sprintf("Saved · retry limit %d for %s", n, name)
		})
		return
	}, nil}
}

func actionFinder() proto.Component {
	names := []string{"Retry pipeline", "Request review", "Copy PR link", "Open patch"}
	results := []string{"Queued run 93", "Review requested from Mina", "Copied bright/pull/184", "replay.go   +3  −3"}
	buf := textedit.New("")
	pos := 0
	receipt := ""
	filter := func() []int {
		var ids []int
		for i, t := range names {
			rest := strings.ToLower(t)
			ok := true
			for _, ch := range strings.ToLower(buf.String()) {
				_, rest, ok = strings.Cut(rest, string(ch))
				if !ok {
					break
				}
			}
			if ok {
				ids = append(ids, i)
			}
		}
		return ids
	}
	return view{proto.KindOverlay, "Quick action", "Type initials to find a pull request action.", func(c canvas, p palette, w, h int) {
		x, y := max(2, (w-52)/2), max(1, (h-10)/2)
		c.line(x, y, p.TextDim, "#184   /   Resize replay")
		if receipt != "" {
			c.title(x, y+2, p.Text, receipt)
			c.line(x, y+4, p.Focus, "› More actions")
			return
		}
		r := c.strip(x, y+2, min(w-4, 52), p.SurfaceHi)
		r.title(x+1, y+2, p.Focus, ":")
		r.input(x+4, y+2, min(46, w-7), p.Text, buf, true)
		ids := filter()
		if len(ids) == 0 {
			c.line(x, y+4, p.Amber, "No action matches · shorten the query")
		}
		for i, id := range ids {
			c.pick(x, y+4+i, min(52, w-4), pos == i).line(x+3, y+4+i, p.Text, names[id])
		}
	}, func() (b bindings) {
		if receipt != "" {
			b.add("enter", "open", func() { receipt = "" })
			return
		}
		ids := filter()
		b.input(buf, "find", func() { pos = 0 })
		b.move(&pos, len(ids))
		close := func() { pos = 0; buf.Clear() }
		if len(ids) > 0 {
			b.add("enter", "run", func() { receipt = results[ids[pos]]; close() })
		}
		b.add("esc", "close", func() { receipt = "No action taken"; close() })
		return
	}, nil}
}

func tail() proto.Component {
	latest, at, ticks := 10, 10, 0
	follow := true
	return view{proto.KindFeedback, "Build tail", "Scroll back while the pipeline continues and jump to the tail.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Text, "run 92   /   replay")
		c.line(25, 1, p.Cyan, choose(follow, "▼ Following", fmt.Sprintf("Ⅱ Paused    %d new", latest-at)))
		for i := max(1, at-h+6); i <= at; i++ {
			y := min(h-2, at+3) - (at - i)
			stage := (i - 1) % 5
			r := c.pick(2, y, w-4, i == at)
			r.col(5, y, 10, p.Muted, fmt.Sprintf("%02d:%02d", i/60, i%60))
			r.col(16, y, 10, []ink{p.Cyan, p.TextDim, p.Amber, p.TextDim, p.Emerald}[stage], []string{"START", "INFO", "RETRY", "INFO", "PASS"}[stage])
			r.line(27, y, p.Text, []string{"Opening replay fixture", "Restoring pane size", "Late frame · retry in 40 ms", "Replaying resize", "Frame matches snapshot"}[stage])
		}
	}, func() (b bindings) {
		if at > 1 {
			b.add("k/up", "older", func() { at--; follow = false })
		}
		if at < latest {
			b.add("j/down", "newer", func() { at++ })
		}
		if !follow {
			b.add("G/end", "latest", func() { follow = true; at = latest })
		}
		b.add("F", choose(follow, "pause", "follow"), func() {
			follow = !follow
			if follow {
				at = latest
			}
		})
		return
	}, func() bool {
		ticks++
		if ticks%7 != 0 {
			return false
		}
		latest++
		if follow {
			at = latest
		}
		return true
	}}
}

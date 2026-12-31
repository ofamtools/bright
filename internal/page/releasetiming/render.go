package releasetiming

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/releasebook"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

var (
	text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag
	statusTones       = map[string]string{"passed": "emerald", "failed": "crimson", "running": "amber"}
)

func (p *Page) pageValues(allCount int, sum summaryMetrics, s page.Snapshot) []value.Field {
	rk := func(cmd string, step int, fb string) string {
		return page.CommandKey(s, "release_timing", cmd, step, fb)
	}
	filterKey := rk("filter", 1, "f")
	empty := "No releases recorded yet. Releases run through Mabuchii queues appear here with timing history."
	if allCount > 0 {
		empty = pickStr(s.Search() != "",
			page.JoinHints(fmt.Sprintf("No release matches %q under %s filter", s.Search(), filterLabels[p.filter]), page.Hint("cycle", filterKey), page.Hint("clear", "esc")),
			fmt.Sprintf("No releases match %s filter · press %s or click All (%d total)", filterLabels[p.filter], cmp.Or(filterKey, "f"), allCount))
	}
	hintParts := []string{
		page.Hint("select", page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")),
		page.Hint("release", "enter"),
		page.Hint("run", rk("open_run", 0, "r")),
		page.Hint("record", rk("open_record", 0, "o")),
		page.Hint("filter", filterKey),
		page.Hint("sort", rk("sort", 1, "s")),
		page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
	}
	if len(p.book.Repos()) > 1 {
		hintParts = append(hintParts, page.Hint("repo", rk("repo", 0, "R")))
	}
	return append(sum.cardFields(),
		declarative.Words("head", sum.headWords(cmp.Or(p.book.Repo(p.repo), p.repo, "All repos"))...),
		declarative.Words("legend",
			declarative.Word{Text: "━ ", Tone: "sky", Bold: true}, declarative.Word{Text: "Review / Prep   ", Tone: "dim"},
			declarative.Word{Text: "━ ", Tone: "amber", Bold: true}, declarative.Word{Text: "Full Test   ", Tone: "dim"},
			declarative.Word{Text: "━ ", Tone: "violet", Bold: true}, declarative.Word{Text: "News   ", Tone: "dim"},
			declarative.Word{Text: "━ ", Tone: "emerald", Bold: true}, declarative.Word{Text: "Build & Sign   ", Tone: "dim"},
			declarative.Word{Text: "─ ", Tone: "muted"}, declarative.Word{Text: "Wait (hand-in → out)", Tone: "muted"},
		),
		text("activeFilter", filterIDs[p.filter]), text("activeSort", sortIDs[p.sortBy]), text("empty", empty),
		text("hints", page.JoinHints(hintParts...)),
	)
}

// headWords is the line on top: whose releases these are, how many, and the slowest phase.
func (sum summaryMetrics) headWords(repo string) []declarative.Word {
	head := []declarative.Word{
		{Text: "⏱ Release & Test Timing", Tone: "amber", Bold: true},
		{Text: " · " + repo, Tone: "dim"},
		{Text: fmt.Sprintf(" · %d/%d shown", sum.shown, sum.total), Tone: "muted"},
	}
	if sum.slowestPhase != "" {
		head = append(head, declarative.Word{Text: " · bottleneck: ", Tone: "muted"}, declarative.Word{Text: sum.slowestPhase, Tone: "amber", Bold: true})
	}
	return head
}

// cardFields are the values of the six cards.
func (sum summaryMetrics) cardFields() []value.Field {
	medSub, medTone := trendWords(sum.hasMedianDelta, sum.medianDeltaMs, "no baseline", func(v int64) string { return fmtMs(v) + " vs prev" })
	testSub, testTone := trendWords(sum.hasTestDelta, int64(sum.testDeltaPct), pickStr(sum.testAvgMs > 0, "avg full-test", "no test runs"), func(v int64) string { return fmt.Sprintf("%d%% vs prev", v) })
	waitVal, waitTone, waitSub := "–", "dim", "no wait data"
	if sum.avgWaitMs+sum.avgWorkMs > 0 {
		waitVal, waitSub, waitTone = fmt.Sprintf("%d%% wait", sum.waitPct), fmtMs(sum.avgWaitMs)+" / "+fmtMs(sum.avgWorkMs), bandTone(100-sum.waitPct, 85, 70)
	}
	passVal, passTone, passSub := "–", "dim", "no completed"
	if sum.doneN > 0 {
		passVal, passTone, passSub = fmt.Sprintf("%d%%", sum.firstTryPassPct), bandTone(sum.firstTryPassPct, 85, 60), fmt.Sprintf("%d of %d on 1st try", sum.firstTryPassed, sum.doneN)
	}
	slowVal, slowSub := cmp.Or(sum.slowestPhase, "–"), pickStr(sum.slowestPhase != "", fmt.Sprintf("%s avg (%d%%)", fmtMs(sum.slowestPhaseAvgMs), sum.slowestPhasePct), "no step data")
	return []value.Field{
		text("m0Val", fmtMs(sum.medianMs)), toned("m0Sub", medSub, medTone),
		toned("m1Val", fmtMs(sum.testAvgMs), "amber"), toned("m1Sub", testSub, testTone),
		toned("m2Val", waitVal, waitTone), text("m2Sub", waitSub),
		toned("m3Val", passVal, passTone), text("m3Sub", passSub),
		toned("m4Val", slowVal, "violet"), text("m4Sub", slowSub),
		toned("m5Val", fmt.Sprintf("%d / %d", sum.shown, sum.total), "cyan"),
		text("m5Sub", fmt.Sprintf("%d ok · %d err · %d retry", sum.passed, sum.failed, sum.retried)),
	}
}

func (sum summaryMetrics) longest() int64 { return sum.maxTotalMs }

func pickStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func trendWords(ok bool, delta int64, fallback string, mag func(int64) string) (string, string) {
	if !ok {
		return fallback, "muted"
	}
	if delta < 0 {
		return "↓ " + mag(-delta), "emerald"
	}
	if delta > 0 {
		return "↑ " + mag(delta), "amber"
	}
	return "steady vs prev", "dim"
}

func bandTone(val, good, warn int) string {
	return pickStr(val >= good, "emerald", pickStr(val >= warn, "amber", "crimson"))
}

func rowValues(e releaseEntry, now time.Time, starred bool) []value.Field {
	triesTxt, triesTone := pickStr(e.tries > 1, fmt.Sprintf("%d tries", e.tries), "1 try"), pickStr(e.tries >= 3, "crimson", pickStr(e.tries > 1, "amber", "dim"))
	var meta []string
	if e.phaseMs[phaseWait] > 0 && e.totalMs > 0 {
		meta = append(meta, fmt.Sprintf("%d%% wait", pctOf(e.phaseMs[phaseWait], e.totalMs)))
	}
	if !e.rel.At().IsZero() {
		meta = append(meta, domain.AgeSince(e.rel.At(), now))
	}
	sub := pickStr(len(e.branches) > 0, fmt.Sprintf("%d br · %s", len(e.branches), e.rel.Brought()), e.rel.Brought())
	return []value.Field{
		flag("starred", starred), text("version", e.rel.Version()), text("status", " "+e.status+" "),
		text("stTone", cmp.Or(statusTones[e.status], "blue")), text("total", fmtMs(e.totalMs)),
		toned("tries", triesTxt, triesTone), text("meta", strings.Join(meta, " · ")), text("sub", sub),
	}
}

func waterfallSegments(e releaseEntry, maxMs int64, width int, pal render.Palette) []render.Segment {
	if width <= 0 || e.totalMs <= 0 {
		return nil
	}
	barW := min(width, max(1, int(math.Round(float64(e.totalMs)*float64(width)/float64(max(maxMs, e.totalMs))))))
	styles := [5]render.Segment{
		{Rune: '━', FG: pal.Sky, Attr: vt.AttrBold}, {Rune: '━', FG: pal.Amber, Attr: vt.AttrBold},
		{Rune: '━', FG: pal.Violet, Attr: vt.AttrBold}, {Rune: '━', FG: pal.Emerald, Attr: vt.AttrBold}, {Rune: '─', FG: pal.Muted},
	}
	segs := make([]render.Segment, 0, barW)
	for i, n := range allocateCells(e.phaseMs, barW) {
		for range n {
			segs = append(segs, styles[i])
		}
	}
	return segs
}

func allocateCells(ms [5]int64, total int) (out [5]int) {
	var sum int64
	nonZero, used := 0, 0
	for _, v := range ms {
		if v > 0 {
			sum, nonZero = sum+v, nonZero+1
		}
	}
	if sum <= 0 || total <= 0 {
		return out
	}
	var rem [5]float64
	for i, v := range ms {
		if v > 0 {
			exact := float64(v) * float64(total) / float64(sum)
			n := int(math.Floor(exact))
			if n == 0 && nonZero <= total {
				n = 1
			}
			out[i], used, rem[i] = n, used+n, exact-float64(n)
		}
	}
	for used != total {
		best := -1
		for i := range ms {
			if (used < total && ms[i] > 0 && (best < 0 || rem[i] > rem[best])) || (used > total && out[i] > 1 && (best < 0 || out[i] > out[best])) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		if used < total {
			out[best], rem[best], used = out[best]+1, -1, used+1
		} else {
			out[best], used = out[best]-1, used-1
		}
	}
	return out
}

func (p *Page) drawWaterfallBar(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.entries) || at.Rect.W <= 0 {
		return
	}
	if segs := waterfallSegments(p.entries[at.Line], p.summary.longest(), at.Rect.W, at.Canvas.Palette); len(segs) > 0 {
		at.Canvas.Screen.DrawSegmentBar(at.Rect.X, at.Rect.Y, len(segs), 1, false, segs, at.Back)
	} else {
		at.Canvas.Screen.DrawTruncated(at.Rect.X, at.Rect.Y, at.Rect.W, "no timing recorded", at.Canvas.Palette.Muted, at.Back, 0)
	}
}

func (p *Page) drawDetail(at declarative.Place) {
	scr, pal, r := at.Canvas.Screen, at.Canvas.Palette, at.Rect
	bg := pal.Surface
	if r.W < 10 || r.H < 3 {
		return
	}
	e, ok := p.current()
	if !ok {
		scr.DrawTruncated(r.X, r.Y+1, r.W, "Select a release to inspect step timings & attempt history.", pal.Muted, bg, 0)
		return
	}
	y, maxY, rightX := r.Y, r.Y+r.H, r.X+r.W
	x := scr.DrawBadge(scr.DrawTruncated(r.X, y, r.W, e.rel.Version(), pal.Cyan, bg, vt.AttrBold)+1, y, rightX, e.status, pal.Bg, pal.SemanticColor(cmp.Or(statusTones[e.status], "blue")), true) + 1
	scr.DrawTruncated(x, y, rightX-x, fmt.Sprintf("%s total · %d %s", fmtMs(e.totalMs), e.tries, pickStr(e.tries == 1, "try", "tries")), pal.Text, bg, vt.AttrBold)
	if y++; y < maxY {
		line := fmt.Sprintf("Work %s · Wait %s", fmtMs(e.workMs), fmtMs(e.phaseMs[phaseWait])) + pickStr(e.handInToTestMs > 0, " · Hand-in→Test "+fmtMs(e.handInToTestMs), "") + pickStr(e.repoName != "", " · "+e.repoName, "") + pickStr(!e.rel.At().IsZero(), " · "+e.rel.At().Local().Format("2 Jan 15:04"), "")
		scr.DrawTruncated(r.X, y, r.W, line, pal.TextDim, bg, 0)
	}
	if y++; y < maxY {
		scr.DrawTruncated(r.X, y, r.W, pickStr(len(e.branches) > 0, fmt.Sprintf("Branches (%d): %s", len(e.branches), strings.Join(e.branches, ", ")), "Branches: none recorded"), pal.TextDim, bg, 0)
	}
	if y++; y < maxY {
		scr.DrawHLine(r.X, y, r.W, pal.Border, bg)
	}
	if y++; y < maxY {
		scr.DrawTruncated(r.X, y, r.W-18, "STEP & ATTEMPT BREAKDOWN", pal.Cyan, bg, vt.AttrBold)
		if r.W >= 34 {
			scr.DrawTruncated(rightX-17, y, 17, fmt.Sprintf("%7s  %7s", "WORK", "WAIT"), pal.Muted, bg, 0)
		}
	}
	if y++; len(e.steps) == 0 && y < maxY {
		scr.DrawTruncated(r.X, y, r.W, "No step-level timing stored for this release.", pal.Muted, bg, 0)
		return
	}
	phaseCols, shown := [5]vt.Color{pal.Sky, pal.Amber, pal.Violet, pal.Emerald, pal.Muted}, 0
	for i, st := range e.steps {
		limit := maxY
		if i < len(e.steps)-1 {
			limit-- // the last row says how many more there are
		}
		if y >= limit {
			break
		}
		shown++
		g, gCol := stepGlyph(st.status, pal)
		cx := scr.DrawTruncated(scr.DrawTruncated(r.X, y, 2, g, gCol, bg, vt.AttrBold)+1, y, 2, "━", phaseCols[st.phase], bg, vt.AttrBold) + 1
		rightCols := 0
		if r.W >= 34 {
			rightCols = 18
		}
		scr.DrawTruncated(cx, y, max(6, rightX-rightCols-cx), st.name+pickStr(st.tries > 1, fmt.Sprintf(" (%dx)", st.tries), ""), pal.Text, bg, 0)
		if rightCols > 0 {
			scr.DrawTruncated(rightX-17, y, 8, fmt.Sprintf("%7s", fmtMs(st.workMs)), pal.TextDim, bg, 0)
			scr.DrawTruncated(rightX-8, y, 8, fmt.Sprintf("%7s", fmtMs(st.waitMs)), map[bool]vt.Color{true: pal.Amber, false: pal.Muted}[st.waitMs > 0], bg, 0)
		}
		y++
		for ai, att := range st.attempts {
			if (len(st.attempts) <= 1 && st.status != "failed") || y >= limit {
				break
			}
			ag, ac := stepGlyph(att.Status, pal)
			ax := scr.DrawTruncated(scr.DrawTruncated(r.X+2, y, 3, pickStr(ai == len(st.attempts)-1, "└─", "├─"), pal.Border, bg, 0)+1, y, 2, ag, ac, bg, vt.AttrBold) + 1
			txt := fmt.Sprintf("%s try · %s work", releasebook.Nth(att.Attempt), fmtMs(att.WorkMs)) + pickStr(att.WaitMs > 0, " · "+fmtMs(att.WaitMs)+" wait", "") + pickStr(att.Status != "" && att.Status != "passed", " ("+att.Status+")", "")
			scr.DrawTruncated(ax, y, rightX-ax, txt, pal.TextDim, bg, 0)
			y++
		}
	}
	if shown < len(e.steps) && r.H > 5 {
		moreText := page.JoinHints(fmt.Sprintf("+%d more steps", len(e.steps)-shown), page.Hint("opens Release page", "enter"))
		scr.DrawTruncated(r.X, maxY-1, r.W, moreText, pal.Muted, bg, 0)
	}
}

func stepGlyph(status string, pal render.Palette) (string, vt.Color) {
	switch status {
	case "passed":
		return "✓", pal.Emerald
	case "failed", "cancelled":
		return "✗", pal.Crimson
	case "running", "needs_input":
		return "●", pal.Amber
	}
	return "○", pal.Muted
}

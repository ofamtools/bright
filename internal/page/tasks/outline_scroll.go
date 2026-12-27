package tasks

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/refpill"
	"bright/internal/render"
)

const defaultExpandMaxLines = 8

func tasksWrapEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_wrap", true)
}

func tasksDetailRight(s page.Snapshot, split bool) bool {
	return split && s.Flag("ui.tasks_detail_right", false)
}

// tasksExpandMaxLines returns the maximum wrapped lines for an inline-expanded focused
// task. 0 means unlimited; when unset, it defaults to defaultExpandMaxLines.
func tasksExpandMaxLines(s page.Snapshot) int {
	raw := settingText(s, "ui.tasks_expand_max_lines")
	if raw == "" {
		return defaultExpandMaxLines
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return defaultExpandMaxLines
	}
	return max(0, n)
}

func hasTaskBody(t domain.Record) bool {
	return strings.TrimSpace(t.StringProp("body")) != ""
}

// hasDistinctTitle reports whether t has both a non-empty title and body where title is a
// distinct custom heading rather than an auto-compacted prefix of body.
func hasDistinctTitle(t domain.Record) bool {
	rawTitle := strings.TrimSpace(t.StringProp("title"))
	rawBody := strings.TrimSpace(t.StringProp("body"))
	if rawTitle == "" || rawBody == "" {
		return false
	}
	if rawTitle == rawBody || rawTitle == domain.CompactTaskTitle(rawBody) {
		return false
	}
	prefix := strings.TrimSuffix(rawTitle, "…")
	return prefix == "" || !strings.HasPrefix(rawBody, prefix)
}

// capExpandedLines limits wrapped lines to maxLines (0 = unlimited). When truncated with
// maxLines >= 2, the final slot holds a muted "+N more lines" indicator.
func capExpandedLines(lines []string, maxLines int) ([]string, bool) {
	if maxLines <= 0 || len(lines) <= maxLines {
		return lines, false
	}
	if maxLines == 1 {
		return lines[:1], false
	}
	shown := maxLines - 1
	hidden := len(lines) - shown
	out := make([]string, maxLines)
	copy(out, lines[:shown])
	out[shown] = fmt.Sprintf("… (+%d more lines)", hidden)
	return out, true
}

// outlineDisplayLines computes the display lines for a non-editing task row.
// A task without a `body` property is never truncated with an ellipsis when wrap is on;
// title abbreviation is only allowed when full content lives in `body`.
// References in the text become pills.
func outlineDisplayLines(t domain.Record, pills refpill.Set, textW int, selected, detailRight, wrap bool, maxLines int) (lines []string, truncate, overflowLine bool) {
	title := cmp.Or(t.StringProp("title"), "(empty task)")
	bodyPresent := hasTaskBody(t)
	textW = max(1, textW)

	if selected {
		if detailRight {
			if bodyPresent {
				// Full title + body live in the right detail column; keep the tree compact.
				return []string{pills.Show(title)}, true, false
			}
			if !wrap {
				return []string{pills.Show(title)}, true, false
			}
			wrapped, _, _ := render.WrapCells(pills.Show(title), 0, textW)
			wrapped = refpill.Carry(wrapped)
			capped, ov := capExpandedLines(wrapped, maxLines)
			return capped, false, ov
		}
		full := cmp.Or(t.TaskBody(), title)
		if hasDistinctTitle(t) {
			full = strings.TrimSpace(t.StringProp("title")) + "\n" + strings.TrimSpace(t.StringProp("body"))
		}
		wrapped, _, _ := render.WrapCells(pills.Show(full), 0, textW)
		wrapped = refpill.Carry(wrapped)
		capped, ov := capExpandedLines(wrapped, maxLines)
		return capped, false, ov
	}

	// Unfocused row: only abbreviate/ellipsize when a body prop preserves the full text
	// (or when the user explicitly disables ui.tasks_wrap).
	title = pills.Show(title)
	if !bodyPresent && wrap {
		if !strings.ContainsRune(title, '\n') && len(title) <= textW {
			return []string{title}, false, false
		}
		wrapped, _, _ := render.WrapCells(title, 0, textW)
		return refpill.Carry(wrapped), false, false
	}
	return []string{title}, true, false
}

// outlineSpan is the virtual line interval [start, end) of one visible task row.
type outlineSpan struct {
	start int
	end   int
}

func computeOutlineSpans(n int, spaceBefore func(int) int, height func(int) int) ([]outlineSpan, int) {
	spans := make([]outlineSpan, n)
	y := 0
	for i := range n {
		if i > 0 && spaceBefore != nil {
			y += max(0, spaceBefore(i))
		}
		h := max(1, height(i))
		spans[i] = outlineSpan{start: y, end: y + h}
		y += h
	}
	return spans, y
}

func viewRangeForSpans(spans []outlineSpan, topLine, avail, cur int) (int, int) {
	if len(spans) == 0 {
		return 0, 0
	}
	winEnd := topLine + max(1, avail)
	first, last := -1, -1
	for i, sp := range spans {
		if sp.end > topLine && sp.start < winEnd {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		at := clamp(cur, len(spans))
		return at, at
	}
	return first, last
}

// outlineScroll tracks virtual-line viewport scrolling for the Tasks outliner and modal
// so expanding a focused item never jolts scroll and tall items sub-scroll cleanly.
type outlineScroll struct {
	top       int
	viewTop   int
	viewBot   int
	avail     int
	width     int
	total     int
	scrolloff int
	lastCur   int
	focusID   string
	hasLayout bool
}

func (o *outlineScroll) reset() {
	off := o.scrolloff
	*o = outlineScroll{scrolloff: off}
}

func (o *outlineScroll) setScrolloff(n int) {
	o.scrolloff = max(0, n)
}

func (o outlineScroll) topLine() int {
	return o.top
}

func (o outlineScroll) lastSize() (w, h int, ok bool) {
	return o.width, o.avail, o.hasLayout && o.width > 0 && o.avail > 0
}

func (o outlineScroll) viewRange(n int) (int, int) {
	if n <= 0 {
		return 0, 0
	}
	if !o.hasLayout {
		return 0, n - 1
	}
	top := clamp(o.viewTop, n)
	bot := clamp(o.viewBot, n)
	if bot < top {
		bot = top
	}
	return top, bot
}

// settle reconciles the viewport top line with the focused task without jolting scroll
// when a newly focused task expands past the viewport bottom.
func (o *outlineScroll) settle(spans []outlineSpan, total, cur int, curID string, avail, w int, editing bool, caretRow int, stickyReserve, stickyPinned func(top int) int) {
	if len(spans) == 0 {
		o.reset()
		return
	}
	avail = max(1, avail)
	cur = clamp(cur, len(spans))
	sp := spans[cur]
	maxTop := max(0, total-avail)
	sameFocus := o.hasLayout && o.focusID == curID && curID != ""

	if editing {
		caretLine := sp.start + max(0, min(caretRow, sp.end-sp.start-1))
		if caretLine < o.top {
			o.top = caretLine
		}
		if caretLine >= o.top+avail {
			o.top = caretLine - avail + 1
		}
	} else if !sameFocus {
		delta := cur - o.lastCur
		if delta < 0 {
			delta = -delta
		}
		inViewJump := o.hasLayout && delta > 1 && sp.start >= o.top && sp.end <= o.top+avail
		if !inViewJump {
			pad := list.EffectiveScrolloff(avail, o.scrolloff)
			if sp.start < o.top+pad {
				o.top = sp.start - pad
			} else if sp.start >= o.top+avail-pad {
				o.top = sp.start - avail + 1 + pad
			}
			o.top = max(0, min(o.top, maxTop))
			if stickyReserve != nil && o.top > 0 {
				if need := stickyReserve(o.top); need > 0 && sp.start < o.top+need {
					o.top = max(0, sp.start-need)
				}
			}
		}
	} else {
		if sp.end <= o.top {
			o.top = sp.start
		} else if sp.start >= o.top+avail {
			o.top = sp.start - avail + 1
		}
	}

	o.top = max(0, min(o.top, maxTop))
	o.avail = avail
	o.width = w
	o.total = total
	o.lastCur = cur
	o.focusID = curID
	o.hasLayout = true
	visTop, visAvail := o.top, avail
	if !editing && stickyPinned != nil {
		if pinned := stickyPinned(o.top); pinned > 0 && pinned < avail {
			visTop = o.top + pinned
			visAvail = avail - pinned
		}
	}
	o.viewTop, o.viewBot = viewRangeForSpans(spans, visTop, visAvail, cur)
}

// trySubScroll consumes a single-step j/k selection when the currently focused item still
// has lines hidden past the viewport bottom (stepping down) or above the viewport top
// (stepping up), keeping that item focused while scrolling its hidden lines into view.
func (o *outlineScroll) trySubScroll(spans []outlineSpan, total, cur int, curID string, targetIdx, avail, w int) bool {
	n := len(spans)
	if n == 0 || avail <= 0 {
		return false
	}
	cur = clamp(cur, n)
	targetIdx = clamp(targetIdx, n)
	sp := spans[cur]
	maxTop := max(0, total-avail)
	delta := targetIdx - cur

	wantDown := delta == 1 || (delta == 0 && cur == n-1)
	wantUp := delta == -1 || (delta == 0 && cur == 0)

	if wantDown && sp.end > o.top+avail && o.top < maxTop {
		o.top = min(maxTop, o.top+1)
		o.avail = avail
		o.width = w
		o.total = total
		o.focusID = curID
		o.hasLayout = true
		o.viewTop, o.viewBot = viewRangeForSpans(spans, o.top, avail, cur)
		return true
	}
	if wantUp && sp.start < o.top && o.top > 0 {
		o.top = max(0, o.top-1)
		o.avail = avail
		o.width = w
		o.total = total
		o.focusID = curID
		o.hasLayout = true
		o.viewTop, o.viewBot = viewRangeForSpans(spans, o.top, avail, cur)
		return true
	}
	return false
}

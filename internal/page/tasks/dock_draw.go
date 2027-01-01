package tasks

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

// dockWidths are the columns that the rows in sight share.
type dockWidths struct {
	name, turns int
	gutter      bool
}

func (p *Page) drawActivePanesDock(c page.Canvas, r render.Rect, s page.Snapshot) {
	rows := p.activePaneRows(s)
	if r.H <= 0 || r.W < 12 || len(rows) == 0 {
		return
	}
	per := dockRowHeight(rows, s)
	focused, inSight := p.dockFocused(s) && c.Live, max(0, r.H-1)/per
	cur := clamp(p.dockIdx, len(rows))
	start := clamp(p.dockScroll, max(1, len(rows)-inSight+1))
	head := p.dockHead(rows, r.W, inSight, start, focused, s)
	ground := "surface"
	if focused && p.dockCollapsed {
		ground = "focusBg"
	}
	if start = max(min(start, cur), cur-inSight+1); p.dockCollapsed || inSight == 0 {
		start = len(rows)
	}
	shown := rows[start:min(len(rows), start+inSight)]
	cols := dockWidths{gutter: dockGutterEnabled(s), name: 10}
	for _, row := range shown {
		cols.name = max(cols.name, runewidth.StringWidth(domain.WaitingMark(row.pane)+row.name))
		if cols.gutter && r.W >= 54 && row.turns > 0 {
			cols.turns = max(cols.turns, runewidth.StringWidth(fmt.Sprintf("≡%d", row.turns)))
		}
	}
	cols.name = min(cols.name, max(10, min(26, r.W/3)))
	lines := make([]declarative.Line, len(shown))
	for i, row := range shown {
		lines[i] = declarative.Line{Key: row.pane.ID, Record: row.pane, Values: func() []value.Field {
			return append(dockValues(row, cols, r.W, focused && start+i == cur, s.Now()), declarative.Flag("hasSubagents", per > 1))
		}}
	}
	p.sheets["dock"].draw(c, r, nil, lines, func(canvas string, at declarative.Place) {
		if canvas == "subagents" {
			x := at.Rect.X + dockNameColumn(cols)
			dotstrip.DrawSubagents(c.Screen, x, at.Rect.Y, at.Rect.X+at.Rect.W-1-x, shown[at.Line].pane, at.Back, c.Palette, s)
			return
		}
		if canvas == "head" {
			p.drawBar(c, r.X, r.Y, r.W, ground, head, s)
			return
		}
		row := shown[at.Line]
		c.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "page", Kind: "dock_row", ID: row.pane.ID, Index: start + at.Line})
		tellDockSigns(c.Screen, row, cols, at.Rect)
	}, s)
}

// dockHead counts the panes, and says what the keys do.
func (p *Page) dockHead(rows []activePaneRow, w, inSight, start int, focused bool, s page.Snapshot) *bar {
	running, needs, unread, asks := 0, 0, 0, 0
	for _, row := range rows {
		switch {
		case dockRuns(row.status):
			running++
		case strings.EqualFold(row.status, "needs_input"):
			needs++
		}
		if row.unread > 0 {
			unread++
		}
		if row.openQuestions > 0 {
			asks++
		}
	}
	head, sign, tone := newBar(w-1), "▾", "cyan"
	if focused {
		tone = "focus"
	}
	if p.dockCollapsed {
		sign = "▸"
	}
	if focused && p.dockCollapsed {
		head.text("▌", "focus", "bold")
	} else {
		head.skip(1)
	}
	head.cut(sign+" Active Panes ", tone, "bold").cut(fmt.Sprintf("(%d)", len(rows)), "text", "bold")
	count := func(n int, says, tone string) {
		if n > 0 && head.room() > 4 {
			head.cut(fmt.Sprintf(" · %d%s", n, says), tone, "bold")
		}
	}
	count(needs, " needs input", "orange")
	count(running, " running", "amber")
	if dockGutterEnabled(s) {
		count(unread, " unread", "gold")
		count(asks, "?", "orange")
	}
	actKey := page.CommandKey(s, "tasks", "dock_activate", 0, "enter")
	colKey := page.CommandKey(s, "tasks", "dock_toggle_collapse", 0, "z")
	hint := page.JoinHints(
		page.Hint("focus", page.WinKey("j")),
		page.Hint("hide", page.ActionKeyIn(s, "task.hub_toggle_dock", "minor.page.tasks", "g h d")),
	)
	if focused && p.dockCollapsed {
		hint = page.JoinHints(
			page.Hint("expand", actKey, colKey),
			page.Hint("leave", page.WinKey("k")),
		)
	} else if focused {
		hint = page.JoinHints(
			page.Hint("task+thread", actKey),
			page.Hint("live", page.CommandKey(s, "tasks", "dock_open_live", 0, "v")),
			page.Hint("collapse", colKey),
			page.Hint("leave", page.WinKey("k")),
		)
	}
	if !p.dockCollapsed && inSight > 0 && len(rows) > inSight {
		hint = fmt.Sprintf("%d-%d/%d · %s", start+1, min(len(rows), start+inSight), len(rows), hint)
	}
	if page.NewActivePanes(s).Only() {
		hint = "only active (F a) · " + hint
	}
	if hintW := runewidth.StringWidth(hint); head.room() >= hintW+2 {
		head.skip(head.room()-hintW).text(hint, "muted", "")
	} else if head.room() > 4 {
		head.skip(2).text(hint, "muted", "")
	}
	return head
}

func dockRuns(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "working", "in_progress":
		return true
	}
	return false
}

// dockNameColumn is the column of a row at which the name of its pane starts.
func dockNameColumn(cols dockWidths) int {
	if !cols.gutter {
		return 4
	}
	if cols.turns > 0 {
		return 8 + cols.turns + 1
	}
	return 8
}

// dockRowHeight is the height of a row: its own line, and that of the subagents of its pane.
func dockRowHeight(rows []activePaneRow, s page.Snapshot) int {
	for _, row := range rows {
		if dotstrip.SubagentRows(row.pane, s) > 0 {
			return 2
		}
	}
	return 1
}

// dockValues are what the view asks about a pane.
func dockValues(row activePaneRow, cols dockWidths, w int, on bool, now time.Time) []value.Field {
	spec, _ := domain.LookupStatusIndicator(row.status)
	bar, talk := dockStatusBar(row), dockTalk(row)
	left := dockNameColumn(cols)
	turns := declarative.Word{Text: fmt.Sprintf("≡%d", row.turns), Tone: "dim"}
	if row.unread > 0 || row.openQuestions > 0 {
		turns.Tone, turns.Bold = "cyan", true
	}
	if row.turns == 0 {
		turns.Text = ""
	}
	name := declarative.Word{Text: domain.WaitingMark(row.pane) + row.name, Tone: "cyan", Bold: true}
	says := declarative.Word{Text: row.summary, Tone: "dim"}
	if row.isShell {
		name.Tone = "violet"
	}
	if on {
		name.Tone, says.Tone = "text", "text"
		bar = declarative.Word{Text: "▌", Tone: "focus", Bold: true}
	} else if !cols.gutter {
		bar.Text = ""
	}
	if row.isEmpty {
		says.Tone, says.Weight = "muted", "italic"
	}
	since := declarative.Word{Tone: "muted"}
	if row.hasSince {
		since.Text = formatDockDuration(now.Sub(row.since))
		if dockRuns(row.status) {
			since.Tone, since.Bold = "amber", true
		} else if strings.EqualFold(row.status, "needs_input") {
			since.Tone, since.Bold = "orange", true
		}
	}
	right := w - 1
	if n := runewidth.StringWidth(since.Text); n == 0 || right-n <= left+cols.name+4 {
		since.Text = ""
	} else {
		right -= n + 2
	}
	nameW := min(cols.name, max(0, right-left))
	name.Text = runewidth.Truncate(name.Text, nameW, "…")
	return []value.Field{
		declarative.Flag("on", on), declarative.Flag("gutter", cols.gutter), declarative.Flag("counted", cols.turns > 0), declarative.Flag("timed", since.Text != ""),
		number("turnsW", cols.turns+1), number("nameW", nameW),
		declarative.Words("bar", bar), declarative.Words("sign", declarative.Word{Text: cmp.Or(spec.Glyph, "●"), Tone: colorName(row.status), Bold: true}),
		declarative.Words("talk", talk.sign), declarative.Words("turns", turns), declarative.Words("name", name), declarative.Words("says", says),
		declarative.Words("since", since),
	}
}

// dockStatusBar is the mark at the left of a row without the focus.
func dockStatusBar(row activePaneRow) declarative.Word {
	st := strings.ToLower(strings.TrimSpace(row.status))
	switch {
	case st == "needs_input" || row.openQuestions > 0:
		return declarative.Word{Text: "┃", Tone: "orange", Weight: "bold"}
	case st == "failed" || st == "error":
		return declarative.Word{Text: "┃", Tone: "crimson", Weight: "bold"}
	case dockRuns(st):
		return declarative.Word{Text: "▎", Tone: "amber", Weight: "bold"}
	case row.unread > 0:
		return declarative.Word{Text: "▎", Tone: "gold", Weight: "bold"}
	}
	return declarative.Word{Text: "▏", Tone: "slate", Weight: "dim"}
}

// dockSign is a sign with what the help says about it.
type dockSign struct {
	sign declarative.Word
	is   domain.IndicatorSpec
}

// dockTalk is how the conversation of a pane stands: a question, a reply, or a prompt without one.
func dockTalk(row activePaneRow) dockSign {
	known := func(sign, tone, key string) dockSign {
		spec, _ := domain.LookupIndicatorByKey(key)
		return dockSign{declarative.Word{Text: sign, Tone: tone, Bold: true}, spec}
	}
	switch {
	case row.openQuestions > 0:
		return known("?", "orange", "badge:open_questions")
	case row.unread > 0:
		return known("●", "gold", "badge:unread")
	case row.waitingMsg:
		return dockSign{declarative.Word{Text: "◷", Tone: "gold", Bold: true}, domain.IndicatorSpec{
			Key: "dock:waiting_message", Label: "Queued Message", ColorToken: "gold", Category: "signal",
			Meaning: "A message is waiting to be delivered to this pane once it is free.",
		}}
	case row.turns > 0 && row.hasResponse:
		return dockSign{declarative.Word{Text: "✓", Tone: "emerald"}, domain.IndicatorSpec{
			Key: "dock:conversation_replied", Label: "Conversation Replied", ColorToken: "emerald", Category: "conversation",
			Meaning: "Latest conversation turn has an agent reply you have read.",
		}}
	case row.turns > 0:
		return dockSign{declarative.Word{Text: "…", Tone: "cyan", Bold: true}, domain.IndicatorSpec{
			Key: "dock:conversation_pending", Label: "Awaiting Reply", ColorToken: "cyan", Category: "conversation",
			Meaning: "Prompt sent in this pane's conversation; awaiting agent reply.",
		}}
	}
	return dockSign{sign: declarative.Word{Text: "·", Tone: "muted", Weight: "dim"}}
}

// tellDockSigns notes the signs of a row for the help about signs (g ?).
func tellDockSigns(scr *render.Screen, row activePaneRow, cols dockWidths, r render.Rect) {
	tell := func(spec domain.IndicatorSpec, sign string, x int) {
		if spec.Key == "" {
			return
		}
		scr.RecordIndicator(render.RenderedIndicator{
			Key: spec.Key, Label: spec.Label, Glyph: sign, ColorToken: spec.ColorToken, Category: spec.Category, Meaning: spec.Meaning,
			BadgeRect: render.Rect{X: r.X + x, Y: r.Y, W: runewidth.StringWidth(sign), H: 1}, OwnerRect: r, OwnerRef: row.pane.Ref(), OwnerLabel: row.name,
		})
	}
	spec, _ := domain.LookupStatusIndicator(row.status)
	tell(spec, cmp.Or(spec.Glyph, "●"), 2)
	if !cols.gutter {
		return
	}
	talk := dockTalk(row)
	tell(talk.is, talk.sign.Text, 4)
	if cols.turns > 0 && row.turns > 0 {
		tell(domain.IndicatorSpec{
			Key: "dock:conversation_turns", Label: "Conversation Turns", ColorToken: "cyan", Category: "conversation",
			Meaning: "Number of recorded conversation turns on this pane.",
		}, fmt.Sprintf("≡%d", row.turns), 6)
	}
}

package feed

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/questions"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

func feedLayoutMode(s page.Snapshot) string {
	for rec := range s.Records("setting") {
		if rec.ID == "ui.feed_layout" {
			if v := strings.ToLower(strings.TrimSpace(rec.StringProp("value"))); v == "stacked" || v == "columns" {
				return v
			}
		}
	}
	return "columns"
}

func defaultHarness(s page.Snapshot) string {
	for rec := range s.Records("setting") {
		if rec.ID == "agent.default_harness" {
			if v := strings.TrimSpace(rec.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return "claude"
}

func (p *Page) activeProfile(s page.Snapshot) domain.Record {
	profID := p.composer.Profile()
	var first domain.Record
	hasFirst := false
	if profID != "" {
		for rec := range s.Records("profile") {
			if rec.ID == profID {
				return rec
			}
		}
	}
	defH := defaultHarness(s)
	for rec := range s.Records("profile") {
		if !hasFirst {
			first, hasFirst = rec, true
		}
		if rec.StringProp("harness") == defH {
			return rec
		}
	}
	if hasFirst {
		return first
	}
	return domain.Record{
		ID:   defH + "-default",
		Kind: "profile",
		Props: map[string]any{
			"title":   strings.ToUpper(defH) + " · Default",
			"harness": defH,
			"model":   "default",
			"effort":  "high",
		},
	}
}

func savedPane(id string, s page.Snapshot) (domain.Record, bool) {
	if id == "" {
		return domain.Record{}, false
	}
	for rec := range s.Records("pane") {
		if rec.ID == id {
			return rec, true
		}
	}
	return s.Record(domain.Ref{Kind: "pane", ID: id})
}

func paneLiveStatus(paneID string, s page.Snapshot) (string, bool) {
	if paneID == "" {
		return "", false
	}
	for lp := range s.LivePanes() {
		if lp.ID == paneID {
			if st := lp.StringProp("runStatus"); st != "" {
				return st, true
			}
		}
	}
	if saved, ok := savedPane(paneID, s); ok {
		if st := saved.StringProp("runStatus"); st != "" {
			return st, true
		}
	}
	return "", false
}

func effectiveCardStatus(tr domain.Record, s page.Snapshot) string {
	if tr.Kind == "pane" {
		if st, ok := paneLiveStatus(tr.ID, s); ok {
			return st
		}
		return cmp.Or(tr.StringProp("runStatus"), tr.StringProp("status"), "idle")
	}
	if pid := tr.StringProp("paneId"); pid != "" {
		if st, ok := paneLiveStatus(pid, s); ok {
			return st
		}
	}
	return cmp.Or(tr.StringProp("status"), "idle")
}

func effectiveTurnTaskID(tr domain.Record, s page.Snapshot) string {
	if pid := tr.StringProp("paneId"); pid != "" {
		if saved, ok := savedPane(pid, s); ok {
			if _, hasTask := saved.Props["taskId"]; hasTask {
				if tid := strings.TrimSpace(saved.StringProp("taskId")); tid != "" {
					return tid
				}
			}
		}
		for lp := range s.LivePanes() {
			if lp.ID == pid {
				if tid := strings.TrimSpace(lp.StringProp("taskId")); tid != "" {
					return tid
				}
				break
			}
		}
	}
	return tr.StringProp("taskId")
}

func isTurnOrPaneStarred(tr domain.Record, s page.Snapshot) bool {
	if tr.BoolProp("starred") {
		return true
	}
	if pid := tr.StringProp("paneId"); pid != "" {
		if saved, ok := savedPane(pid, s); ok && saved.BoolProp("starred") {
			return true
		}
	}
	return false
}

func turnRecordForScope(tr domain.Record, s page.Snapshot) domain.Record {
	effTask := strings.TrimSpace(effectiveTurnTaskID(tr, s))
	if effTask == "" || effTask == strings.TrimSpace(tr.StringProp("taskId")) {
		return tr
	}
	props := make(map[string]any, len(tr.Props)+1)
	for k, v := range tr.Props {
		props[k] = v
	}
	props["taskId"] = effTask
	tr.Props = props
	return tr
}

func (p *Page) matchingTurns(s page.Snapshot) []domain.Record {
	liveOnly := p.isLiveOnly(s)
	taskID := p.composer.Task()
	var out []domain.Record
	for tr := range s.Records("turn") {
		if p.isShown(tr) {
			out = append(out, tr)
			continue
		}
		if !page.ScopeMatches(s, turnRecordForScope(tr, s)) {
			continue
		}
		if p.unreadOnly && !tr.BoolProp("unread") {
			continue
		}
		if p.starredOnly && !isTurnOrPaneStarred(tr, s) {
			continue
		}
		if p.activeOnly {
			st := effectiveCardStatus(tr, s)
			if st != "running" && st != "working" && st != "needs_input" && st != "queued" {
				continue
			}
		}
		if liveOnly {
			if pid := tr.StringProp("paneId"); pid != "" && !s.PaneAlive(pid) {
				continue
			}
		}
		if p.taskOnly && taskID != "" && effectiveTurnTaskID(tr, s) != taskID {
			continue
		}
		out = append(out, tr)
	}
	return out
}

func (p *Page) turnIdx(pid string, group []domain.Record, s page.Snapshot) int {
	if rep, open := s.Replying(); open {
		if i := slices.IndexFunc(group, func(tr domain.Record) bool { return tr.Ref() == rep }); i >= 0 {
			return i
		}
	}
	return clamp(p.paneTurnIdx[pid], len(group))
}

func (p *Page) paneTurns(tr domain.Record, s page.Snapshot) ([]domain.Record, int) {
	pid := tr.StringProp("paneId")
	if pid == "" {
		return []domain.Record{tr}, 0
	}
	var group []domain.Record
	for _, cand := range p.matchingTurns(s) {
		if cand.StringProp("paneId") == pid {
			group = append(group, cand)
		}
	}
	if len(group) == 0 {
		return []domain.Record{tr}, 0
	}
	slices.SortStableFunc(group, func(x, y domain.Record) int {
		return cmp.Or(
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return group, p.turnIdx(pid, group, s)
}

func (p *Page) filteredTurns(s page.Snapshot) []domain.Record {
	byPane := make(map[string][]domain.Record)
	var paneOrder []string
	var out []domain.Record
	for _, tr := range p.matchingTurns(s) {
		pid := tr.StringProp("paneId")
		if pid == "" {
			out = append(out, tr)
			continue
		}
		if _, seen := byPane[pid]; !seen {
			paneOrder = append(paneOrder, pid)
		}
		byPane[pid] = append(byPane[pid], tr)
	}
	for _, pid := range paneOrder {
		group := byPane[pid]
		slices.SortStableFunc(group, func(x, y domain.Record) int {
			return cmp.Or(
				y.CreatedAt.Compare(x.CreatedAt),
				cmp.Compare(x.ID, y.ID),
			)
		})
		idx := p.turnIdx(pid, group, s)
		out = append(out, group[idx])
	}

	paneLatest := make(map[string]time.Time, len(paneOrder))
	for _, pid := range paneOrder {
		ts := s.PaneLatestTurn(pid)
		for _, tr := range byPane[pid] {
			if tr.CreatedAt.After(ts) {
				ts = tr.CreatedAt
			}
		}
		paneLatest[pid] = ts
	}
	paneCreated := func(tr domain.Record) time.Time {
		if pid := tr.StringProp("paneId"); pid != "" {
			if ts, ok := paneLatest[pid]; ok && !ts.IsZero() {
				return ts
			}
		}
		return tr.CreatedAt
	}
	slices.SortStableFunc(out, func(x, y domain.Record) int {
		return cmp.Or(
			paneCreated(y).Compare(paneCreated(x)),
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.StringProp("paneId"), y.StringProp("paneId")),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return out
}

func (p *Page) signalRecords(s page.Snapshot) []domain.Record {
	taskID := p.composer.Task()
	matchTask := func(r domain.Record) bool {
		if !p.taskOnly || taskID == "" {
			return true
		}
		return r.StringProp("taskId") == taskID || slices.Contains(s.LinkedTasks(r.Ref()), taskID)
	}
	var out []domain.Record
	for _, kind := range []string{"decision", "question", "pr", "document", "snippet", "link"} {
		for rec := range s.Records(kind) {
			if matchTask(rec) && page.ScopeMatches(s, rec) {
				out = append(out, rec)
			}
		}
	}
	return out
}

func turnsForCard(tr domain.Record, s page.Snapshot) []domain.Record {
	pid := tr.StringProp("paneId")
	if pid == "" {
		return []domain.Record{tr}
	}
	var out []domain.Record
	for t := range s.Records("turn") {
		if t.StringProp("paneId") == pid {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return []domain.Record{tr}
	}
	slices.SortStableFunc(out, func(x, y domain.Record) int {
		return cmp.Or(
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return out
}

const (
	unflippedPromptMaxLines = 2
	unflippedRespMaxLines   = 6
)

func wrapCapped(text string, width, maxLines int) []string {
	text = strings.TrimSpace(text)
	if text == "" || maxLines <= 0 {
		return nil
	}
	w := max(width, 10)
	wrapped := render.Wrap(text, w)
	lines := wrapped[:0]
	for _, ln := range wrapped {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) > maxLines {
		lines = append([]string(nil), lines[:maxLines]...)
		last := lines[maxLines-1]
		if len([]rune(last)) >= w {
			lines[maxLines-1] = render.Truncate(last, max(w-1, 6))
		} else if !strings.HasSuffix(last, "…") {
			lines[maxLines-1] = last + "…"
		}
	}
	return lines
}

// The views that say what Feed shows of a turn: on a card, and in the first view of its modal.
const (
	turnFeedView = "turn.feed"
	turnOpenView = "turn.open"
)

// turnTail is what a place offers a turn's view as @tail: the last lines of its pane.
func turnTail(tr domain.Record, n int, s page.Snapshot) domain.Facts {
	var tail []string
	if pid := tr.StringProp("paneId"); pid != "" {
		tail = s.RecentLines(pid, n)
	}
	return view.Tail("feed", tail)
}

// cardPreviewLines is the text of a card as the turn's view says it (turn.feed): the lines
// of the slot named prompt, and the lines of every other slot as the answer.
func cardPreviewLines(tr domain.Record, width int, s page.Snapshot) (promptLines, respLines []string) {
	bound := view.Shaped(s, tr, "feed", turnFeedView, turnTail(tr, unflippedRespMaxLines, s))
	for _, l := range bound.Lines(max(width-2, 10)) {
		if l.Name() == "prompt" {
			promptLines = append(promptLines, l.Text())
		} else {
			respLines = append(respLines, l.Text())
		}
	}
	return promptLines, respLines
}

// cardView is the ID of the view that says what a card shows, "" while the card shows its
// conversation, its terminal or, in the stacked layout, everything.
func (p *Page) cardView(tr domain.Record, s page.Snapshot) string {
	if columns := feedLayoutMode(s) == "columns"; columns && p.cardViewMode(tr) != viewSummary || !columns && p.expanded[tr.ID] {
		return ""
	}
	return view.ShapedID(s, tr.Kind, "feed", turnFeedView)
}

// exchangeLines is the whole turn as its view says it (turn.open), for the modal.
func exchangeLines(tr domain.Record, width int, s page.Snapshot) []string {
	if shown, ok := s.Record(tr.Ref()); ok && tr.Kind == "turn" {
		tr = shown // the copy for pages: the whole text, or the note that it could not be read
	}
	bound := view.Shaped(s, tr, "open", turnOpenView, turnTail(tr, unflippedRespMaxLines, s))
	return view.Said(bound.Lines(max(width, 10)))
}

type turnViewLine struct {
	prefix string
	text   string
	fg     vt.Color
	attrs  vt.Attr
	isSep  bool
}

func buildConversationLines(turns []domain.Record, width int, pal render.Palette, s page.Snapshot) []turnViewLine {
	w := max(width, 12)
	var out []turnViewLine
	for ti, t := range turns {
		if ti > 0 {
			out = append(out, turnViewLine{isSep: true})
			out = append(out, turnViewLine{
				text:  strings.Repeat("─", min(w, 48)),
				fg:    pal.Border,
				isSep: true,
			})
			out = append(out, turnViewLine{isSep: true})
		}
		st := strings.ToUpper(cmp.Or(t.StringProp("status"), "turn"))
		ts := ""
		if !t.UpdatedAt.IsZero() {
			ts = t.UpdatedAt.Local().Format("15:04")
		}
		hdr := fmt.Sprintf("● %s  %s", st, ts)
		out = append(out, turnViewLine{text: hdr, fg: pal.SemanticColor(t.StringProp("status")), attrs: vt.AttrBold})

		promptLines := render.Wrap(strings.TrimSpace(t.StringProp("prompt")), max(w-6, 10))
		if len(promptLines) == 0 {
			promptLines = []string{"(empty prompt)"}
		}
		for pi, pl := range promptLines {
			pref := "      "
			if pi == 0 {
				pref = "[You] "
			}
			out = append(out, turnViewLine{prefix: pref, text: pl, fg: pal.Text, attrs: vt.AttrBold})
		}

		resp := strings.TrimSpace(domain.AnswerWithNote(t))
		if resp == "" && ti == 0 {
			if pid := t.StringProp("paneId"); pid != "" {
				if tail := s.RecentLines(pid, 8); len(tail) > 0 {
					resp = strings.Join(tail, "\n")
				}
			}
		}
		if resp != "" {
			out = append(out, turnViewLine{isSep: true})
			for ri, rl := range view.Markdown(resp, max(w-4, 10), pal, pal.TextDim) {
				ln := turnViewLine{prefix: "    ", text: rl.Text, fg: rl.FG}
				if ri == 0 {
					ln.prefix = "  └ "
				}
				if rl.Bold {
					ln.attrs = vt.AttrBold
				}
				out = append(out, ln)
			}
		}
	}
	return out
}

func openAgentQuestionCount(s page.Snapshot) int {
	return questions.UnreadDecisionCount(s)
}

func inlineDotRows(rec domain.Record, s page.Snapshot) int {
	dots, opts := s.Dots(rec)
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" {
		return 0
	}
	if opts.FocusIdx >= 0 {
		return 2
	}
	if len(dots) == 0 && !opts.Loading {
		return 0
	}
	return 1
}

func drawInlineDots(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) {
	if rows == 0 {
		return
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	render.DrawDotStrip(scr, x, y, w, dots, pal, opts)
	if rows == 2 {
		if dot, ok := s.FocusedDot(); ok {
			render.DrawDotDetail(scr, x, y+1, w, dot, pal, bg)
		}
	}
}

func drawTagChips(scr *render.Screen, x, y, maxX int, tags []string, pal render.Palette, s page.Snapshot) int {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		col := tagColor(tg, pal, s)
		x = scr.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, col, true) + 1
	}
	return x
}

func tagColor(name string, pal render.Palette, s page.Snapshot) vt.Color {
	want := strings.ToLower(domain.NormalizeTagName(name))
	for tg := range s.Records("tag") {
		if strings.ToLower(tg.StringProp("name")) == want {
			colName := tg.StringProp("color")
			if colName == "" {
				colName = "pink"
			}
			return pal.SemanticColor(colName)
		}
	}
	return pal.Pink
}

func statusShortCode(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "working", "running", "in_progress":
		return "WRK"
	case "needs_input":
		return "ASK"
	case "answered":
		return "ANS"
	case "done":
		return "OK"
	case "failed":
		return "ERR"
	case "queued":
		return "QUE"
	case "idle":
		return "IDL"
	case "exited":
		return "END"
	default:
		return "···"
	}
}

func wrapText(s string, width int) []string {
	if width < 8 || len(s) <= width {
		return []string{s}
	}
	var out []string
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) <= width {
			cur += " " + w
		} else {
			out = append(out, cur)
			cur = w
		}
	}
	out = append(out, cur)
	return out
}

func splitNonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, "\n")
	var out []string
	for _, line := range raw {
		if strings.TrimSpace(line) != "" {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

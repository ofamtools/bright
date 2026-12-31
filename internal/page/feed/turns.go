package feed

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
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

func savedPane(id string, s paneSource) (domain.Record, bool) {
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

func paneLiveStatus(paneID string, s paneSource) (string, bool) {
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

func effectiveCardStatus(tr domain.Record, s paneSource) string {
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

func skipClosedPaneView(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.PaneCardSkipClosedViewSetting, true)
}

// isClosedPane reports whether rec belongs to a pane that is closed/exited and has no live PTY.
func isClosedPane(rec domain.Record, s page.Snapshot) bool {
	pid := cardPaneID(rec)
	if pid == "" || s == nil {
		return false
	}
	if s.PaneAlive(pid) {
		return false
	}
	isClosedStatus := func(st string) bool {
		st = strings.ToLower(strings.TrimSpace(st))
		return st == "exited" || st == "closed"
	}
	hasLive := false
	for lp := range s.LivePanes() {
		hasLive = true
		if lp.ID == pid {
			return isClosedStatus(lp.StringProp("runStatus"))
		}
	}
	if !hasLive {
		if reads, ok := s.(TurnReads); ok && len(reads.AlivePanes()) > 0 {
			hasLive = true
		}
	}
	checkPane := func(p domain.Record) bool {
		if isClosedStatus(p.StringProp("runStatus")) || isClosedStatus(p.StringProp("status")) {
			return true
		}
		if strings.TrimSpace(p.StringProp("exitedAt")) != "" {
			return true
		}
		if v, ok := p.Props["alive"]; ok && v == false {
			return true
		}
		return hasLive
	}
	if rec.Kind == "pane" && checkPane(rec) {
		return true
	}
	if saved, ok := savedPane(pid, s); ok {
		return checkPane(saved)
	}
	return false
}

func effectiveTurnTaskID(tr domain.Record, s paneSource) string {
	if pid := cardPaneID(tr); pid != "" {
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

func isTurnOrPaneStarred(tr domain.Record, s paneSource) bool {
	if tr.BoolProp("starred") {
		return true
	}
	if pid := cardPaneID(tr); pid != "" {
		if saved, ok := savedPane(pid, s); ok && saved.BoolProp("starred") {
			return true
		}
	}
	return false
}

func turnRecordForScope(tr domain.Record, s paneSource) domain.Record {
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

// turnGroups is the turns of s that Feed lists, by pane.
func (p *Page) turnGroups(s page.Snapshot) *turnGroups {
	if _, ok := page.Background(s); !ok {
		p.groups.update(p.filterFor(s), s)
	}
	return p.groups
}

func (p *Page) filterFor(s page.Snapshot) turnFilter {
	task := ""
	if p.taskOnly {
		task = p.composer.Task()
	}
	return turnFilter{
		unread: p.unreadOnly, starred: p.starredOnly, active: p.activeOnly, live: p.isLiveOnly(s),
		task: task, shown: p.shown,
	}
}

func (p *Page) turnIdx(pid string, group []domain.Record, s page.Snapshot) int {
	if rep, open := s.Replying(); open {
		if i := slices.IndexFunc(group, func(tr domain.Record) bool { return tr.Ref() == rep }); i >= 0 {
			return i
		}
	}
	return clamp(p.paneTurnIdx[pid], len(group))
}

// paneTurns is the listed turns of the pane of tr, and which of them its card shows. The
// turns are shared: do not change the slice.
func (p *Page) paneTurns(tr domain.Record, s page.Snapshot) ([]domain.Record, int) {
	pid := tr.StringProp("paneId")
	if pid == "" {
		return []domain.Record{tr}, 0
	}
	group := p.turnGroups(s).of(pid)
	if len(group) == 0 {
		return []domain.Record{tr}, 0
	}
	return group, p.turnIdx(pid, group, s)
}

// Expanded cards page through the whole pane, even if Feed has only a
// filtered subset or has not been opened yet. Refresh before painting.
func (m *Card) refreshTurns(rec domain.Record, s page.Snapshot) {
	pid := cardPaneID(rec)
	if pid == "" || (rec.Kind != "turn" && rec.Kind != "pane") {
		m.turnPane, m.history = "", nil
		return
	}
	reads, ok := s.(TurnReads)
	if !ok {
		reads = coarseReads{s}
	}
	version := reads.RecordsVersion("turn")
	if m.turnPane != pid || m.turnVersion != version {
		m.turnPane, m.turnVersion = pid, version
		m.history = turnsForCard(rec, s)
	}
}

func turnOffset(turns []domain.Record, rec domain.Record) int {
	return slices.IndexFunc(turns, func(t domain.Record) bool { return t.ID == rec.ID })
}

// filteredTurns is the turn of each card, in order.
func (p *Page) filteredTurns(s page.Snapshot) []domain.Record {
	reply, open := s.Replying()
	if !open {
		reply = domain.Ref{}
	}
	return p.turnGroups(s).cards(p.paneTurnIdx, reply, func(pid string, group []domain.Record) int { return p.turnIdx(pid, group, s) })
}

// signalNouns are those of the signals, and what says to which task, project and scope they belong.
var signalNouns = append([]string{"decision", "question", "pr", "document", "snippet", "link", "scope", "tag"}, page.ProjectNouns...)

// The filter bar counts these even when the signals list is closed.
func (p *Page) signalStamp(s page.Snapshot) string {
	if _, ok := page.Background(s); ok {
		return p.signalKey
	}
	return fmt.Sprintf("%d %q %t %q %q %t %t", page.Version(s, signalNouns...), p.signalSettings.Stamp(s, "scope.active"), p.taskOnly, p.composer.Task(), s.Search(),
		s.Flag("ui.scope_enabled", true), s.Flag("ui.project_filter_keep_unassigned", true))
}

func (p *Page) signalRecords(s page.Snapshot) []domain.Record {
	key := p.signalStamp(s)
	if key == p.signalKey {
		return p.cachedSignals
	}
	sc, scoped := page.ActiveScope(s)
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
			if matchTask(rec) && (!scoped || sc.IsEmpty() || page.ScopeMatches(s, rec)) {
				out = append(out, rec)
			}
		}
	}
	p.signalKey, p.cachedSignals = key, out
	return out
}

// turnsForCard is all turns of the pane of a card, newest first. A turn without others stands
// alone; any other record, such as a pane that was never asked anything, has none.
func turnsForCard(tr domain.Record, s page.Snapshot) []domain.Record {
	var out []domain.Record
	if pid := cardPaneID(tr); pid != "" {
		for t := range s.Records("turn") {
			if t.StringProp("paneId") == pid {
				out = append(out, t)
			}
		}
	}
	if len(out) == 0 && tr.Kind == "turn" {
		return []domain.Record{tr}
	}
	slices.SortStableFunc(out, newestFirst)
	return out
}

const unflippedRespMaxLines = 6

// The views that say what Feed shows of a turn: on a card, and in the first view of its modal.
const (
	turnFeedView = "turn.feed"
	turnOpenView = "turn.open"
)

// turnTail is what a place offers a turn's view as @tail: the last lines of its pane.
func turnTail(tr domain.Record, n int, s page.Snapshot) domain.Facts {
	var tail []string
	if pid := cardPaneID(tr); pid != "" {
		tail = s.RecentLines(pid, n)
	}
	return view.Tail("feed", tail)
}

// cardPreviewLines is the text of a card as the turn's view says it (turn.feed): the lines
// of the slot named prompt, and the lines of every other slot as the answer.
func cardPreviewLines(tr domain.Record, width int, s page.Snapshot) (promptLines, respLines []string) {
	return previewWithTail(tr, width, s, turnTail(tr, unflippedRespMaxLines, s))
}

func previewWithTail(tr domain.Record, width int, s page.Snapshot, tail domain.Facts) (promptLines, respLines []string) {
	bound := view.Shaped(s, tr, "feed", turnFeedView, tail)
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
	if columns := feedLayoutMode(s) == "columns"; columns && p.cardViewMode(tr, s) != viewSummary || !columns && p.expanded[tr.ID] {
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
	md     *view.MarkdownLine
}

func (l turnViewLine) draw(scr *render.Screen, x, y, w int, bg vt.Color, pal render.Palette) {
	if l.isSep && l.text == "" {
		return
	}
	if l.md == nil {
		scr.DrawTruncated(x, y, w, l.prefix+l.text, l.fg, bg, l.attrs)
		return
	}
	at := scr.DrawTruncated(x, y, w, l.prefix, l.fg, bg, l.attrs)
	l.md.Draw(scr, at, y, x+w-at, bg, pal)
}

func buildConversationLines(turns []domain.Record, width int, pal render.Palette, s page.Snapshot) []turnViewLine {
	w := max(width, 12)
	pills, style := refpill.For(s), view.StyleOf(s)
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
		strippedPrompt, continued := domain.StripContinuedPrefix(t.StringProp("prompt"))
		phase := domain.TurnPhase(t)
		phaseTag := ""
		switch {
		case continued || strings.TrimSpace(t.StringProp(domain.TurnParentIDProp)) != "":
			if phase != "" && phase != domain.TurnPhaseSingle {
				phaseTag = fmt.Sprintf("  [CONTINUED · %s]", phase)
			} else {
				phaseTag = "  [CONTINUED]"
			}
		case phase == domain.TurnPhaseStart || phase == domain.TurnPhaseUpdate || phase == domain.TurnPhaseEnd:
			phaseTag = fmt.Sprintf("  [%s]", phase)
		}
		hdr := fmt.Sprintf("● %s%s  %s", st, phaseTag, ts)
		out = append(out, turnViewLine{text: hdr, fg: pal.SemanticColor(t.StringProp("status")), attrs: vt.AttrBold})

		prompt := cmp.Or(strings.TrimSpace(strippedPrompt), "(empty prompt)")
		promptLines := view.Written(style, pills, prompt, max(w-6, 10), pal, pal.Text)
		for pi, pl := range promptLines {
			pref := "      "
			if pi == 0 {
				pref = "[You] "
			}
			pl.Bold = pl.Bold || style == view.AsWritten
			out = append(out, turnViewLine{prefix: pref, text: pl.Text, fg: pal.Text, attrs: vt.AttrBold, md: &pl})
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
			for ri, rl := range view.Written(style, pills, resp, max(w-4, 10), pal, pal.TextDim) {
				pref := "    "
				if ri == 0 {
					pref = "  └ "
				}
				var attrs vt.Attr
				if rl.Bold {
					attrs = vt.AttrBold
				}
				out = append(out, turnViewLine{prefix: pref, text: rl.Text, fg: rl.FG, attrs: attrs, md: &rl})
			}
		}
	}
	return out
}

func drawTagChips(scr *render.Screen, x, y, maxX int, tags []string, pal render.Palette, s page.Snapshot) int {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		x = scr.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, tagColor(tg, pal, s), true) + 1
	}
	return x
}

func tagColor(name string, pal render.Palette, s page.Snapshot) vt.Color {
	want := strings.ToLower(domain.NormalizeTagName(name))
	for tg := range s.Records("tag") {
		if strings.ToLower(tg.StringProp("name")) == want {
			return pal.SemanticColor(cmp.Or(tg.StringProp("color"), "pink"))
		}
	}
	return pal.Pink
}

var shortCodes = map[string]string{
	"working": "WRK", "running": "WRK", "in_progress": "WRK", "needs_input": "ASK",
	"answered": "ANS", "done": "OK", "failed": "ERR", "queued": "QUE", "idle": "IDL", "exited": "END",
}

func statusShortCode(status string) string {
	return cmp.Or(shortCodes[strings.ToLower(strings.TrimSpace(status))], "···")
}

func wrapText(s string, width int) []string {
	if width < 8 || len(s) <= width {
		return []string{s}
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	out, cur := []string(nil), words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) <= width {
			cur += " " + w
		} else {
			out, cur = append(out, cur), w
		}
	}
	return append(out, cur)
}

func splitNonEmpty(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

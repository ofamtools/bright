package dashboard

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/codeform"
)

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		p.settle(in, s)
	case page.ShowHelpers:
		p.calls = in
	case page.Show:
		p.reveal(in.Record)
	case page.Reveal:
		p.reveal(in.Record)
	case page.Select:
		if p.cardOpen {
			p.cardScroll = max(0, min(in.Index, p.cardMaxScroll))
			return nil
		}
		if stops, _ := p.view.Stops(p.view.Column()); len(stops) > 0 {
			p.moveTo(stops[max(0, min(in.Index, len(stops)-1))])
		}
	case page.JumpRoot:
		if p.cardOpen {
			return nil
		}
		p.jump(in.Delta)
	case page.Column:
		if p.cardOpen {
			return nil
		}
		p.across(in.Step)
	case page.Window:
		if p.cardOpen {
			return nil
		}
		if !in.Vertical {
			p.across(in.Step)
		}
	case page.Wheel:
		p.wheel(in)
	case page.Click:
		return p.click(in, s)
	case page.Type:
		if p.codedFormActive() && p.codedSession.Mode() == codeform.SessionEdit {
			return p.codedFormType(in.Rune, s)
		}
		if ed := p.activeEditor(); ed != nil {
			ed.TypeRune(in.Rune)
			if p.composerEditing {
				p.wheeling = false
				p.syncComposerRoute(s)
			}
		}
	case page.Edit:
		if handled, eff := p.codedFormEditOp(in.Op, s); handled {
			return eff
		}
		if ed := p.activeEditor(); ed != nil {
			ed.ApplyReadline(in.Op)
			if p.composerEditing {
				p.wheeling = false
				p.syncComposerRoute(s)
			}
		}
	case page.ReplaceText:
		if ed := p.activeEditor(); ed != nil {
			ed.ReplaceBeforeCaret(in.Back, in.Text)
			if p.composerEditing {
				p.wheeling = false
				p.syncComposerRoute(s)
			}
		}
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) reveal(rec domain.Record) {
	if rec.ID != "" {
		p.show = rec.Ref()
	}
}

// settle fits the page to its size, takes a board that is ready, and scrolls on.
func (p *Page) settle(in page.Settle, s page.Snapshot) {
	p.view.W, p.view.H, p.smooth = in.W, in.H, s.Flag(domain.DashboardSmoothSetting, true)
	p.view.Gap = number(s, domain.DashboardRowGapSetting, 1, 0, 3)
	p.view.Bars = s.Flag(domain.DashboardChecklistBarsSetting, true)
	p.view.BigDigits = s.Flag(domain.DashboardBigDigitsSetting, true)
	p.view.ScoreboardSideBySide = !s.Flag(domain.DashboardScoreboardCenteredSetting, true)
	p.view.ShowActiveFlows = s.Flag(domain.DashboardActivePipelinesStripSetting, true)
	p.view.ActiveFlowsMax = number(s, domain.DashboardActivePipelinesMaxSetting, 4, 1, 12)
	p.view.ShowUpdateBadge = s.Flag(domain.DashboardUpdateBadgeSetting, true)
	p.view.ShowComposer = s.Flag(domain.DashboardOmniComposerSetting, true)
	p.view.ComposerLines = number(s, domain.DashboardOmniComposerLinesSetting, 4, 1, 12)
	p.view.CodedFormsEnabled = s.Flag(domain.DashboardOmniCodedFormsSetting, true)
	p.view.VisibleSections = settingString(s, domain.DashboardVisibleSectionsSetting)
	p.view.SectionOrder = settingString(s, domain.DashboardSectionOrderSetting)
	if !p.view.ShowComposer {
		p.view.OnComposer = false
		p.composerEditing = false
		p.codedSession, p.codedFormID, p.codedPrefix = nil, "", ""
	}
	if !p.view.CodedFormsEnabled {
		p.codedSession, p.codedFormID, p.codedPrefix = nil, "", ""
	}
	p.expandEnabled = p.expandedCardEnabled(s)
	p.view.Expandable = p.expandEnabled
	p.view.RowMenuBadge = s.Flag(domain.RowMenuBadgeSetting, true)
	if !p.expandEnabled {
		p.closeExpandedCard()
	}
	p.view.Update = page.PendingUpdateOf(s)
	p.prepare(s)
	p.syncComposerRoute(s)
	if p.composer != nil {
		p.view.ComposerText, p.view.ComposerCursor = p.composer.String(), p.composer.Cursor()
	}
	p.view.ComposerEditing = p.composerEditing
	if !p.view.HasUpdateButton() {
		p.view.OnUpdate = false
		p.view.UpdateExpanded = false
	}
	if p.view.OnActiveFlows {
		if shown, _ := p.view.ShownActiveFlows(); len(shown) == 0 {
			p.view.OnActiveFlows = false
		} else {
			p.view.ActiveFlowIdx = max(0, min(p.view.ActiveFlowIdx, len(shown)-1))
		}
	}
	p.clampSection()
	p.view = p.view.Arranged()
	p.syncExpandedScroll(s)
	view := p.view.ViewHeight()
	if !p.wheeling {
		p.scrollToFocus(in.Scrolloff, view, s.Flag(domain.DashboardFitCardsSetting, true))
	}
	if p.pending == nil {
		p.frameCard = false
	}
	p.target = max(0, min(p.target, p.view.Height-view))
	p.wake = time.Time{}
	if _, live := page.Background(s); !live || !p.smooth {
		p.view.Scroll = p.target
		return
	}
	if gap := p.target - p.view.Scroll; gap != 0 {
		step := gap * 2 / 5
		if step == 0 {
			step = max(-1, min(gap, 1))
		}
		if p.view.Scroll += step; p.view.Scroll != p.target {
			p.wake = s.Now().Add(frame)
		}
	}
}

func (p *Page) scrollToFocus(scrolloff, view int, fitCards bool) {
	if fitCards && !p.view.OnStrip() {
		if c, ok := p.view.FocusedCard(); ok {
			if c.H <= view {
				topPad := min(1, max(0, view-c.H))
				if p.frameCard || c.Y < p.target {
					p.target = max(c.Y+c.H-view, max(0, c.Y-topPad))
				} else if c.Y+c.H > p.target+view {
					p.target = c.Y + c.H - view
				}
				return
			}
			if p.frameCard {
				p.target = max(0, c.Y-1)
				return
			}
		}
	}
	stops, at := p.view.Stops(p.view.Column())
	if at < len(stops) {
		margin := min(2+scrolloff, max(0, view/4))
		if fitCards && !p.view.OnStrip() {
			margin = min(1, max(0, view/4))
		}
		p.target = min(p.target, max(0, stops[at].Top-margin))
		p.target = max(p.target, stops[at].Bottom+margin-view)
	}
}

func (p *Page) moveTo(to sheet.Stop) {
	p.closeExpandedCard()
	p.wheeling, p.frameCard, p.view.Inspect, p.show = false, false, 0, domain.Ref{}
	p.view.OnGauges = to.Section == sheet.StopGauge
	p.view.OnUpdate = to.Section == sheet.StopUpdate
	p.view.OnActiveFlows = to.Section == sheet.StopActiveFlow
	p.view.OnComposer = to.Section == sheet.StopComposer
	if p.view.OnGauges || p.view.OnUpdate || p.view.OnComposer {
		return
	}
	if p.view.OnActiveFlows {
		p.view.ActiveFlowIdx = max(0, to.Row)
		return
	}
	secs := p.view.Sections()
	if to.Section < 0 || to.Section >= len(secs) {
		return
	}
	p.view.Section = secs[to.Section].ID
	at := p.view.Places[p.view.Section]
	at.Row = to.Row
	p.view.Places[p.view.Section] = at
}

// jump goes to the next card of the same column.
func (p *Page) jump(by int) {
	stops, at := p.view.Stops(p.view.Column())
	for ; by != 0 && len(stops) > 0; by -= sign(by) {
		i := at + sign(by)
		for i > 0 && i < len(stops) && (stops[i].Section == stops[at].Section || by < 0 && stops[i].Row > 0) {
			i += sign(by)
		}
		if i < 0 || i >= len(stops) {
			break
		}
		at = i
	}
	if at < len(stops) {
		p.moveTo(stops[at])
	}
}

func sign(n int) int { return max(-1, min(n, 1)) }

// across goes to the next gauge, or to what is level with the cursor in the next column.
// Inside an opened checklist, stepping right on a collapsed subtree unfolds it in place first.
func (p *Page) across(by int) {
	if p.view.OnGauges {
		if p.view.Board != nil {
			p.view.Gauge = max(0, min(p.view.Gauge+by, len(p.view.Board.Gauges)-1))
		}
		return
	}
	if p.view.OnUpdate || p.view.OnActiveFlows || p.view.OnComposer {
		return
	}
	if p.inTasks() && p.openList != "" && by > 0 {
		if row, ok := p.view.Row(); ok && row.Branch.Folds && !row.Branch.Open {
			p.fold("expand", row.Record.ID)
			return
		}
	}
	here, at := p.view.Stops(p.view.Column())
	there, _ := p.view.Stops(p.view.Column() + sign(by))
	var cards []sheet.Stop
	for _, to := range there {
		if to.Section >= 0 {
			cards = append(cards, to)
		}
	}
	if len(cards) == 0 || at >= len(here) { // only the top strips: there is no such column
		return
	}
	level, best := (here[at].Top+here[at].Bottom)/2, cards[0]
	for _, to := range cards[1:] {
		if away(to, level) < away(best, level) {
			best = to
		}
	}
	p.moveTo(best)
}

func away(s sheet.Stop, y int) int { return max(s.Top-y, y-s.Bottom+1, 0) }

func (p *Page) wheel(in page.Wheel) {
	if p.cardOpen {
		p.scrollExpandedCard(in.Delta)
		return
	}
	if in.Kind == sheet.ZoneInspector {
		p.view.Inspect = max(0, p.view.Inspect+in.Delta)
		return
	}
	p.wheeling, p.frameCard = true, false
	p.target = max(0, min(p.target+in.Delta, p.view.Height-p.view.ViewHeight()))
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	row, _ := p.view.Row()
	switch in.Name {
	case "activate":
		p.closeExpandedCard()
		if g, ok := p.view.GaugeAt(p.view.Gauge); ok && p.view.OnGauges {
			return p.openGauge(g)
		}
		if p.view.OnUpdate && p.view.HasUpdateButton() {
			return []page.Effect{page.Bound{Action: "app.upgrade"}}
		}
		if p.view.OnActiveFlows {
			return p.openActiveFlow(p.view.ActiveFlowIdx)
		}
		if p.view.OnComposer {
			return p.enterComposer()
		}
		return p.open(row)
	case "compose":
		return p.enterComposer()
	case "codeform_toggle_mode":
		if p.codedFormActive() {
			p.codedSession.ToggleMode()
		}
		return nil
	case "open":
		p.closeExpandedCard()
		if g, ok := p.view.GaugeAt(p.view.Gauge); ok && p.view.OnGauges {
			return p.openGauge(g)
		}
		if p.view.OnUpdate && p.view.HasUpdateButton() {
			return []page.Effect{page.Bound{Action: "app.upgrade"}}
		}
		if p.view.OnActiveFlows {
			return p.openActiveFlow(p.view.ActiveFlowIdx)
		}
		if p.view.OnComposer {
			return p.enterComposer()
		}
		return p.open(row)
	case "expand_card":
		p.openExpandedCard(s)
	case "collapse_card":
		p.closeExpandedCard()
	case "edit_record":
		if r, _, ok := p.expandedCardRow(s); ok && r.Record.ID != "" {
			return []page.Effect{page.Bound{Action: "record.set"}}
		}
	case "star_record":
		if r, _, ok := p.expandedCardRow(s); ok && r.Record.ID != "" {
			return []page.Effect{page.Run{Action: "record.toggle_star", Args: map[string]any{"kind": r.Record.Kind, "id": r.Record.ID}}}
		}
	case "esc":
		if p.cardOpen {
			p.closeExpandedCard()
			return nil
		}
		if p.inTasks() && !p.view.Peek {
			p.leaveChecklist()
		}
		p.view.Peek = false
	case "checklist":
		return p.showChecklist(in.Arg, s)
	case "tick":
		return p.tick(row, s)
	case "list":
		p.nextList(in.N)
	case "focus_list":
		if _, ok := p.view.SectionOf(in.Arg); !ok {
			return refuse("There is no list " + in.Arg + " on the Dashboard now")
		}
		p.view.Section, p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling, p.view.Inspect = in.Arg, false, false, false, false, false, 0
	case "next_filter":
		p.nextFilter(in.N)
	case "filter":
		if sec, ok := p.view.Focused(); !ok || !slices.ContainsFunc(sec.Filters, func(f board.Filter) bool { return f.ID == in.Arg }) {
			return refuse("This list has no filter " + in.Arg)
		}
		p.filterBy(p.view.Section, in.Arg)
	case "turn":
		p.turn(p.view.Section, in.N)
	case "inspector":
		if where := p.view.Inspector(true); where.W == 0 || p.view.Small() {
			p.view.Peek = !p.view.Peek
		} else {
			p.view.Hidden = !p.view.Hidden
		}
		p.view.Inspect = 0
	case "inspect_scroll":
		p.view.Inspect = max(0, p.view.Inspect+in.N)
	case "fold":
		return p.fold(foldArgs(in.Arg))
	case "add":
		return p.add(s)
	case "leave":
		return p.leave()
	case "paste_space":
		if p.composerEditing && p.composer != nil {
			p.composer.TypeRune('\n')
			p.syncComposerRoute(s)
		} else if p.edit != nil {
			p.edit.TypeRune(' ')
		}
	case "save":
		return p.save(s)
	case "noise":
		on := !s.Flag(domain.DashboardShowNoiseSetting, false)
		return []page.Effect{page.Patch{Ref: domain.Ref{Kind: "setting", ID: domain.DashboardShowNoiseSetting}, Props: map[string]any{"value": on}, Status: true}}
	case "search":
		return []page.Effect{page.Bound{Action: "ui.search.open"}}
	case "read":
		return p.toggleRead(row, s)
	case "prompt":
		if row.Pane == "" {
			return refuse("No pane belongs to this")
		}
		pane, ok := s.Current(domain.Ref{Kind: "pane", ID: row.Pane})
		if !ok {
			return refuse("The pane of this is gone")
		}
		return []page.Effect{page.Reply{Record: pane}}
	case "cancel":
		if p.view.OnActiveFlows {
			if flow, ok := p.view.ActiveFlowAt(p.view.ActiveFlowIdx); ok && flow.Record.Kind == "run" {
				return []page.Effect{page.Bound{Action: "pipeline.cancel", Args: map[string]any{"runId": flow.Record.ID}}}
			}
		}
		return cancel(row, s)
	case "retry":
		if p.view.OnActiveFlows {
			if flow, ok := p.view.ActiveFlowAt(p.view.ActiveFlowIdx); ok && flow.Record.Kind == "run" {
				return []page.Effect{page.Bound{Action: "run.retry_failed", Args: map[string]any{"id": flow.Record.ID}}}
			}
		}
		return retry(row, s)
	}
	return nil
}

func refuse(why string) []page.Effect { return []page.Effect{page.Status{Text: why, IsErr: true}} }

func (p *Page) openGauge(g board.Gauge) []page.Effect {
	if g.Section != "" {
		if _, ok := p.view.SectionOf(g.Section); ok && (g.Page == "" || g.Section == board.Unread) {
			p.filterBy(g.Section, cmp.Or(g.Filter, board.All))
			return nil
		}
	}
	if g.Page != "" {
		return []page.Effect{page.GoTo{Page: g.Page}}
	}
	if g.Section != "" {
		p.filterBy(g.Section, g.Filter)
	}
	return nil
}

func (p *Page) open(row board.Row) []page.Effect {
	switch {
	case row.Call != 0:
		return []page.Effect{page.GoTo{Page: "helpers"}}
	case row.Record.ID == "":
		return nil
	}
	return []page.Effect{page.Open{Ref: row.Record.Ref()}}
}

func (p *Page) openActiveFlow(i int) []page.Effect {
	flow, ok := p.view.ActiveFlowAt(i)
	if !ok || flow.Record.ID == "" {
		return nil
	}
	return []page.Effect{page.Open{Ref: flow.Record.Ref()}}
}

func (p *Page) nextList(by int) {
	p.closeExpandedCard()
	secs := p.view.Sections()
	n := len(secs)
	if n == 0 {
		return
	}
	if at, ok := p.view.SectionOf(p.view.Section); ok {
		p.view.Section = secs[((at+by)%n+n)%n].ID
	} else {
		p.view.Section = secs[0].ID
	}
	p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling, p.view.Inspect = false, false, false, false, false, 0
}

func (p *Page) nextFilter(by int) {
	sec, ok := p.view.Focused()
	if !ok || p.view.OnStrip() {
		return
	}
	n := len(sec.Filters)
	at := slices.IndexFunc(sec.Filters, func(f board.Filter) bool { return f.ID == p.view.FilterOf(sec) })
	p.filterBy(sec.ID, sec.Filters[((max(0, at)+by)%n+n)%n].ID)
}

func (p *Page) filterBy(section, filter string) {
	if p.view.Board != nil {
		if _, ok := p.view.SectionOf(section); !ok {
			return
		}
	}
	p.closeExpandedCard()
	p.view.Places[section] = sheet.Place{Filter: filter}
	if section == board.Tasks {
		p.forgetFolded()
	}
	p.view.Section, p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling, p.frameCard, p.view.Inspect = section, false, false, false, false, false, true, 0
}

func (p *Page) turn(section string, by int) {
	p.closeExpandedCard()
	secs := p.view.Sections()
	i, ok := p.view.SectionOf(section)
	if !ok {
		return
	}
	at := p.view.Places[section]
	at.Page, at.Row = max(0, min(at.Page+by, secs[i].Pages-1)), 0
	p.view.Places[section] = at
	p.view.Section, p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling, p.frameCard, p.view.Inspect = section, false, false, false, false, false, true, 0
}

// add starts something new in the list with the focus: a line to type on, or a form.
func (p *Page) add(s page.Snapshot) []page.Effect {
	p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling = false, false, false, false, false
	p.addTo = ""
	if p.inTasks() {
		if p.addTo = p.openList; p.addTo == "" {
			if row, _ := p.view.Row(); row.Record.Kind == "checklist" {
				p.addTo = row.Record.ID
			}
		}
	}
	switch p.view.Section {
	case board.Tasks, board.Questions:
		p.edit, p.view.DraftIn = textedit.New(""), p.view.Section
		return []page.Effect{page.Mode{Insert: true}}
	case board.Agents, board.Panes:
		return []page.Effect{page.Ask{Action: "pane.spawn", Args: map[string]any{}}}
	case board.Helpers, board.Noise, board.Unread:
		if _, ok := p.view.SectionOf(board.Tasks); ok {
			p.view.Section, p.edit, p.view.DraftIn = board.Tasks, textedit.New(""), board.Tasks
			return []page.Effect{page.Mode{Insert: true}}
		}
		return []page.Effect{page.Bound{Action: "record.create", Args: map[string]any{"kind": "task"}}}
	}
	sec, _ := p.view.Focused()
	return []page.Effect{page.Bound{Action: "record.create", Args: map[string]any{"kind": sec.NewKind}}}
}

func (p *Page) leave() []page.Effect {
	if p.composerEditing {
		if p.codedFormActive() && p.codedSession.Mode() == codeform.SessionEdit {
			p.codedSession.SetMode(codeform.SessionUse)
			return nil
		}
		p.composerEditing = false
		p.codedSession, p.codedFormID, p.codedPrefix = nil, "", ""
		return []page.Effect{page.Mode{}}
	}
	p.edit, p.view.DraftIn = nil, ""
	return []page.Effect{page.Mode{}}
}

func (p *Page) save(s page.Snapshot) []page.Effect {
	if p.composerEditing {
		return p.submitComposer(s)
	}
	if p.edit == nil {
		return p.leave()
	}
	text, in := strings.TrimSpace(p.edit.String()), p.view.DraftIn
	out := p.leave()
	if text == "" {
		return out
	}
	p.filterBy(in, board.All) // where the newest stands
	if in == board.Questions {
		return append(out, page.Run{Action: "question.ask", Args: map[string]any{"title": text, "questionKind": "my_question", "direction": "from_user"}})
	}
	p.show = domain.Ref{Kind: "task", ID: domain.NewID("task")}
	args := map[string]any{"title": text, "newId": p.show.ID}
	if project := page.DefaultProjectID(s); project != "" {
		args["projectId"] = project
	}
	if p.addTo != "" && p.addTo != domain.DefaultTasksChecklistID {
		args["checklistId"] = p.addTo
	}
	return append(out, page.Run{Action: "task.create", Args: args})
}

func (p *Page) toggleRead(row board.Row, s page.Snapshot) []page.Effect {
	props := map[string]any{"unread": !row.Unread}
	switch row.Record.Kind {
	case "turn", "pane": // all that its agent said counts
		news := row.News
		if len(news) == 0 && row.Record.Kind == "turn" {
			news = []string{row.Record.ID}
		}
		var out []page.Effect
		for _, id := range news {
			out = append(out, page.Run{Action: "turn.toggle_read", Args: map[string]any{"id": id, "unread": !row.Unread}})
		}
		if len(out) == 0 {
			return refuse("Its agent has said nothing yet")
		}
		return append(out, page.Status{Text: map[bool]string{true: "Marked read", false: "Marked unread"}[row.Unread]})
	case "question", "page", "agent_task", "topic":
	case "pr":
		props = map[string]any{"seenAt": s.Now().UTC().Format(time.RFC3339)}
	case "link", "document":
		props = map[string]any{"reviewStatus": "unreviewed"}
		if row.Unread {
			props = map[string]any{"reviewStatus": "reviewed", "unread": false}
		}
	default:
		return refuse("This is neither read nor unread")
	}
	return []page.Effect{page.Patch{Ref: row.Record.Ref(), Props: props, Status: true}}
}

func cancel(row board.Row, s page.Snapshot) []page.Effect {
	switch {
	case row.Call != 0 && row.Status == domain.AIRunning:
		return []page.Effect{page.Bound{Action: "helper.stop", Args: map[string]any{"number": strconv.FormatInt(row.Call, 10)}}}
	case row.Record.Kind == "run":
		return []page.Effect{page.Bound{Action: "pipeline.cancel", Args: map[string]any{"runId": row.Record.ID}}}
	case row.Pane != "" && s.PaneAlive(row.Pane):
		return []page.Effect{page.Bound{Action: "pane.interrupt", Args: map[string]any{"id": row.Pane}}}
	}
	return refuse("Nothing runs here that could be stopped")
}

func retry(row board.Row, s page.Snapshot) []page.Effect {
	switch {
	case row.Record.Kind == "run":
		return []page.Effect{page.Bound{Action: "run.retry_failed", Args: map[string]any{"id": row.Record.ID}}}
	case row.Record.Kind == "lane":
		return []page.Effect{page.Bound{Action: "lane.start_agent", Args: map[string]any{"id": row.Record.ID}}}
	case row.Prompt != "" && row.Pane != "" && s.PaneAlive(row.Pane):
		return []page.Effect{page.Prompt{Title: "Send this prompt again", Body: s.PaneTitle(row.Pane), Initial: row.Prompt,
			Action: "pane.send", Arg: "text", Args: map[string]any{"id": row.Pane, "submit": true}}}
	case row.Prompt != "":
		return []page.Effect{page.Ask{Action: "pane.spawn", Args: map[string]any{"prompt": row.Prompt}}}
	}
	return refuse("There is nothing here to run again")
}

// click has the zones that the page draws. The last one drawn wins, so a chip wins over its card.
func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	var out []page.Effect
	isCodedZone := in.Kind == sheet.ZoneCodedOption || in.Kind == sheet.ZoneCodedMode || in.Kind == sheet.ZoneCodedPrefix
	if (p.edit != nil || p.composerEditing) && in.Kind != sheet.ZoneComposer && !isCodedZone {
		out = p.leave()
	}
	if isCodedZone {
		return p.codedFormClick(in, s)
	}
	if in.Kind == sheet.ZoneRow || in.Kind == sheet.ZoneTick || in.Kind == sheet.ZoneFold || in.Kind == sheet.ZoneRowMenu {
		if at, ok := p.view.SectionOf(in.ID); ok {
			p.moveTo(sheet.Stop{Section: at, Row: in.Index})
		}
	}
	row, _ := p.view.Row()
	switch in.Kind {
	case sheet.ZoneRow:
		sec, _ := p.view.Focused()
		switch {
		case sec.Lists:
			if p.openList == "" { // else the board is a moment behind
				p.openChecklist(row.Record.ID, s)
			}
		case in.Double && s.Now().Sub(p.openedAt) > doubleClick:
			out = append(out, p.open(row)...)
		}
	case sheet.ZoneBack:
		p.leaveChecklist()
	case sheet.ZoneTick:
		out = append(out, p.tick(row, s)...)
	case sheet.ZoneFold:
		out = append(out, p.fold("toggle", row.Record.ID)...)
	case sheet.ZoneCard:
		out = append(out, p.command(page.Command{Name: "focus_list", Arg: in.ID}, s)...)
	case sheet.ZoneGauge:
		p.view.Gauge = in.Index
		if g, ok := p.view.GaugeAt(in.Index); ok {
			out = append(out, p.openGauge(g)...)
		}
	case sheet.ZoneComposer:
		if p.edit != nil {
			out = append(out, p.leave()...)
		}
		out = append(out, p.enterComposer()...)
	case sheet.ZoneUpdateButton:
		if p.view.HasUpdateButton() {
			p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling = false, true, false, false, false
			out = append(out, page.Bound{Action: "app.upgrade"})
		}
	case sheet.ZoneUpdateToggle:
		if p.view.HasUpdateButton() {
			p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling, p.view.Inspect = false, true, false, false, false, 0
			p.view.UpdateExpanded = !p.view.UpdateExpanded
		}
	case sheet.ZoneActiveFlow:
		if flow, ok := p.view.ActiveFlowAt(in.Index); ok {
			p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.view.ActiveFlowIdx, p.wheeling = false, false, true, false, in.Index, false
			if flow.Record.ID != "" {
				out = append(out, page.Open{Ref: flow.Record.Ref()})
			}
		}
	case sheet.ZoneFilter:
		secs := p.view.Sections()
		if at, ok := p.view.SectionOf(in.ID); ok && in.Index < len(secs[at].Filters) {
			p.filterBy(in.ID, secs[at].Filters[in.Index].ID)
		}
	case sheet.ZonePage:
		p.turn(in.ID, in.Index)
	case sheet.ZoneAdd:
		p.closeExpandedCard()
		p.view.Section = in.ID
		out = append(out, p.add(s)...)
	case sheet.ZoneDo:
		out = append(out, p.command(page.Command{Name: in.ID}, s)...)
	case sheet.ZoneExpand:
		if in.ID == "active_flow" {
			if _, ok := p.view.ActiveFlowAt(in.Index); ok {
				p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.ActiveFlowIdx, p.wheeling = false, false, true, in.Index, false
				p.openExpandedCard(s)
			}
		} else if at, ok := p.view.SectionOf(in.ID); ok {
			p.moveTo(sheet.Stop{Section: at, Row: in.Index})
			p.openExpandedCard(s)
		}
	case sheet.ZoneCardBackdrop:
		p.closeExpandedCard()
	case sheet.ZoneCardModal:
		// Absorb clicks inside the expanded card surface.
	}
	return out
}

// Found are the rows of the cursor that a search marks.
func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	secs := p.view.Sections()
	stops, _ := p.view.Stops(p.view.Column())
	var out []int
	for i, at := range stops {
		if at.Section < 0 || at.Section >= len(secs) || at.Row >= len(secs[at.Section].Rows) {
			continue
		}
		if searchbox.Matches(match, p.view.Search, secs[at.Section].Rows[at.Row].Title) {
			out = append(out, i)
		}
	}
	return out, true
}

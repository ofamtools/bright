package dashboard

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/reading"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

// The nouns that the lists read. What the dots read is stamped apart, by the board itself.
var readNouns = append([]string{"agent_task", "turn", "lane", "question", "decision", "pipeline", "run", "step", "queue", "queue_entry", "release",
	"link", "pr", "document", "prompt", "page", "topic", "noun", "scope", "checklist", "checklist_item", "tag", domain.CodedFormKind}, page.ProjectNouns...)

var readSettings = []string{"ui.dashboard_*", "ui.coded_forms_*", "ui.agent_context_*", "ui.row_menu_badge", "ui.checklists_*", "ui.tasks_done_strikethrough", "ui.tasks_focus_plain_title", "ui.dot_*", "ui.subagent_*", "ui.project_*", domain.ByPanePageSetting, domain.PanesReplacesAgentsSetting, domain.LanesOwnPageSetting, domain.ReleasesPageSetting, domain.HelpersPageSetting, domain.PullsSizesSetting, domain.ChromeKeyHintsSetting, "scope.active"}

const frame = 16 * time.Millisecond

// controlsNow is what the owner chose, and dataNow the state of what the lists read.
func (p *Page) controlsNow(s page.Snapshot) string {
	filters, pages := p.controls()
	return fmt.Sprint(filters, pages, p.sizes, p.unfolded, p.byList, " ", p.openList, " ", searchbox.Mode(s, "*"), " ", s.Search(), " ", p.show)
}

func (p *Page) dataNow(s page.Snapshot) string {
	var revision string
	if host, ok := page.Background(s); ok {
		revision = host.ProjectionRevision()
	}
	var subVer uint64
	if roster, ok := s.(page.SubagentRoster); ok {
		subVer = roster.SubagentVersion()
	}
	return fmt.Sprint(page.Version(s, readNouns...), " ", revision, " ", subVer, " ", p.read.Stamp(s, readSettings...), " ", callStamp(p.calls))
}

func callStamp(calls page.ShowHelpers) string {
	var b strings.Builder
	fmt.Fprint(&b, calls.Err)
	for _, c := range calls.View.Calls {
		fmt.Fprint(&b, " ", c.ID, c.State)
	}
	return b.String()
}

// prepare takes a board that is ready and asks for a new one when the data or a choice is another.
// The page goes on with the board it has meanwhile, so no key ever waits.
func (p *Page) prepare(s page.Snapshot) {
	if now := s.Search(); now != p.view.Search {
		p.view.Search = now
		for id, at := range p.view.Places {
			at.Page, at.Row = 0, 0
			p.view.Places[id] = at
		}
		p.forgetFolded()
	}
	p.sizes, p.byList = p.sizesFor(s), byChecklist(s)
	if p.pending != nil {
		select {
		case done := <-p.pending:
			p.pending = nil
			if p.askedFor == p.controlsNow(s) {
				p.adopt(done, p.askedFor, p.askedData, s)
			}
		default:
			return
		}
	}
	controls, data := p.controlsNow(s), p.dataNow(s)
	if p.view.Board != nil && p.madeFor == controls && p.madeData == data && p.view.Board.DotStamp == page.Version(s, p.view.Board.DotNouns...) {
		return
	}
	filters, pages := p.controls()
	query := board.Query{Filters: filters, Pages: pages, Sizes: p.sizes, Open: maps.Clone(p.unfolded), Noise: s.Flag(domain.DashboardShowNoiseSetting, false),
		Checklists: p.byList, Checklist: p.openList, Response: number(s, domain.DashboardPaneResponseLinesSetting, 3, 0, 20),
		AgentTasks: fromAgentTasks(s), Show: p.show, Calls: p.calls.View.Calls}
	if p.calls.Err != nil {
		query.CallErr = p.calls.Err.Error()
	}
	if host, ok := page.Background(s); ok {
		ready := make(chan *board.Board, 1)
		if host.BackgroundProjection(func(frozen page.Snapshot) { ready <- reading.Read(frozen, query) }) {
			p.pending, p.askedFor, p.askedData = ready, controls, data
			return
		}
	}
	p.adopt(reading.Read(s, query), controls, data, s)
}

// adopt shows a new board and keeps the cursor on the same record. A list can have fewer pages than
// before, or have turned to the record to show, so the choices follow the board.
func (p *Page) adopt(done *board.Board, controls, data string, s page.Snapshot) {
	was, had := p.view.Row()
	had = had && p.madeFor == controls // another filter or page begins at its first row
	p.view.Board = done
	p.followChecklist(done.Checklist)
	for _, sec := range done.Sections {
		at := p.view.Places[sec.ID]
		at.Filter, at.Page = sec.Filter, sec.Page
		for i, row := range sec.Rows {
			if had && sec.ID == p.view.Section && row.Call == was.Call && row.Record.Ref() == was.Record.Ref() {
				at.Row = i
			}
		}
		at.Row = max(0, min(at.Row, len(sec.Rows)-1))
		if sec.At >= 0 {
			p.show = domain.Ref{}
			for _, id := range done.Opened {
				p.unfolded[id] = true
			}
			at.Row, p.view.Section, p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.view.OnComposer, p.wheeling = sec.At, sec.ID, false, false, false, false, false
		}
		p.view.Places[sec.ID] = at
	}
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
	p.madeFor, p.madeData = p.controlsNow(s), data
}

func (p *Page) clampSection() {
	if _, ok := p.view.SectionOf(p.view.Section); ok {
		return
	}
	if secs := p.view.Sections(); len(secs) > 0 {
		p.view.Section = secs[0].ID
		return
	}
	p.view.Section = board.Agents
}

func settingString(s page.Snapshot, id string) string {
	if s == nil {
		return ""
	}
	setting, ok := s.Record(domain.Ref{Kind: "setting", ID: id})
	if !ok {
		return ""
	}
	return strings.TrimSpace(domain.FormatValue(setting.Props["value"]))
}

// fromAgentTasks is false when the Agent tasks box lists the newest exchange of each pane instead.
func fromAgentTasks(s page.Snapshot) bool {
	setting, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.DashboardAgentTasksSourceSetting})
	return strings.TrimSpace(domain.FormatValue(setting.Props["value"])) != domain.DashboardTurns
}

func (p *Page) sizesFor(s page.Snapshot) board.Sizes {
	sizes := sizesOf(s)
	if !s.Flag(domain.DashboardFitCardsSetting, true) || p.view.H <= 0 {
		return sizes
	}
	fit := p.view.FitRows(1)
	sizes.List = min(sizes.List, fit)
	sizes.Helpers = min(sizes.Helpers, fit)
	if tall := p.view.FitRows(2); tall < sizes.List {
		sizes.Tall = tall
	}
	if tall := p.view.FitRows(2); tall < sizes.List && dotstrip.SubagentRows(page.PaneRef("any"), s) > 0 {
		sizes.Lined = tall
	}
	return sizes
}

func sizesOf(s page.Snapshot) board.Sizes {
	return board.Sizes{
		List:    number(s, domain.DashboardPageSizeSetting, 6, 1, 50),
		Helpers: number(s, domain.DashboardHelpersPageSizeSetting, 3, 1, 50),
		Tree:    number(s, domain.DashboardTasksOpenRowsSetting, 40, 1, 200),
	}
}

func number(s page.Snapshot, id string, fallback, least, most int) int {
	setting, _ := s.Record(domain.Ref{Kind: "setting", ID: id})
	n, err := strconv.Atoi(strings.TrimSpace(domain.FormatValue(setting.Props["value"])))
	if err != nil {
		n = fallback
	}
	return max(least, min(n, most))
}

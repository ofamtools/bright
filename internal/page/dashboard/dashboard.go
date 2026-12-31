// Package dashboard is the page that shows everything at once: gauges on top, and below them the
// agents, questions, tasks, pipelines, panes, links, helpers, prompts and the noise as cards in columns.
package dashboard

import (
	"cmp"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/codeform"
)

// Page is the Dashboard. It shows a board that a worker made, and moves only its own cursor.
type Page struct {
	view    sheet.View
	pending chan *board.Board
	read    page.SettingsRead
	show    domain.Ref
	// What the pending and the shown board were asked for: the choices, and the state of the data.
	askedFor, askedData, madeFor, madeData string

	sizes                       board.Sizes
	unfolded                    map[string]bool // the tasks that the owner unfolded or folded; "" stands for all
	target                      int             // the line that the view scrolls to
	smooth, wheeling, frameCard bool
	wake                        time.Time
	calls                       page.ShowHelpers
	edit                        *textedit.Buffer // a new task or question that is being typed
	addTo                       string           // the checklist that a new task goes to
	composer                    *textedit.Buffer // centered One-Prompt Omni-Composer buffer
	composerEditing             bool
	codedSession                *codeform.Session
	codedFormID                 string
	codedPrefix                 string
	routeCacheValid             bool
	routeCacheText              string
	routeCacheBoard             *board.Board
	routeCache                  domain.OmniRoute

	byList   bool        // the tasks are shown by checklist
	openList string      // the checklist that is open; "" shows all of them
	outer    sheet.Place // where the owner was among them
	openedAt time.Time

	pageHost, inspectHost *declarative.Host
	sheetArea             render.Rect
	inspectArea           render.Rect

	cardOpen      bool
	cardScroll    int
	cardMaxScroll int
	expandEnabled bool
}

// Spec registers the page with the keys that stay in Go (f is claimed by minor.pane/minor.turn;
// insert keys handle inline quick-add). Normal-mode page keys live in minor.page.dashboard* and
// checklist_item folding lives in minor.checklist_item.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "list")),
		Keys: []page.Key{
			{Name: "f", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "next_filter", N: 1}},
			{Name: "esc", Mode: "insert", Intent: Act("leave", "")},
			{Name: "tab", Mode: "insert", When: "codedFormActive", Intent: Act("codeform_toggle_mode", "")},
		},
	}
}

func newPage() *Page {
	return (&Page{
		view: sheet.View{
			BigDigits: true, ShowActiveFlows: true, ShowUpdateBadge: true, ShowComposer: true, ComposerLines: 4, CodedFormsEnabled: true, Expandable: true,
			ActiveFlowsMax: 4, Places: map[string]sheet.Place{}, Section: board.Agents,
		},
		unfolded:      map[string]bool{},
		composer:      textedit.New(""),
		expandEnabled: true,
	}).withHosts()
}

// ComposerRect returns the last rendered screen rectangle of the centered Dashboard Omni-Composer.
func (p *Page) ComposerRect() render.Rect {
	return p.view.ComposerScreenRect(p.sheetArea)
}

// WakeAt asks for the next picture while the page scrolls.
func (p *Page) WakeAt() time.Time { return p.wake }

// Draw paints the board that is there. It reads nothing.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.pageHost.Draw(c, s)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	stops, at := p.view.Stops(p.view.Column())
	f := page.Facts{
		Cursor: page.Cursor{At: at, Size: len(stops), Chrome: sheet.HeaderRows, RowHeight: 2},
		Badge:  page.Badge{Text: "Dashboard", Color: "teal"}, ModeFor: "*",
		Extra:  map[string]string{"section": p.view.Section, "wheel": "text"},
		Guards: map[string]string{},
	}
	f.SetAcross(p.view.Column())
	if ed := p.activeEditor(); ed != nil {
		f.Editing, f.Caret, f.TextLen, f.EditText = true, ed.Cursor(), ed.Len(), ed.String()
	}
	if p.composerEditing {
		f.Extra["composerEditing"] = "true"
	}
	if p.codedFormActive() {
		f.Guards["codedFormActive"] = "true"
		f.Extra["codedFormActive"] = "true"
	}
	if p.view.Peek {
		f.Extra["nestedNav"] = "true"
	}
	p.checklistFacts(&f)
	switch {
	case p.view.OnGauges:
		f.SetAcross(100 + p.view.Gauge)
		if g, ok := p.view.GaugeAt(p.view.Gauge); ok {
			f.About = &page.About{Title: g.Figure + " " + g.Label, Line: g.Detail, Color: g.Tone}
		}
	case p.view.OnUpdate:
		if p.view.HasUpdateButton() {
			f.Guards["dashUpdate"] = "true"
		}
		f.About = updateAbout(p.view.Update, s)
	case p.view.OnActiveFlows:
		if flow, ok := p.view.ActiveFlowAt(p.view.ActiveFlowIdx); ok {
			f.Focused, f.HasFocused = flow.Record, flow.Record.ID != ""
			f.About = &page.About{Title: flow.Title, Line: flow.Step, Color: flow.Tone}
		}
	case p.view.OnComposer:
		f.Guards["dashComposer"] = "true"
		f.About = p.composerAbout(s)
	default:
		if sec, ok := p.view.Focused(); ok {
			f.NewKind = sec.NewKind
		}
		if row, ok := p.view.Row(); ok {
			if row.Pane != "" {
				f.Guards["rowPane"] = "true"
			}
			if f.Focused, f.HasFocused = row.Record, row.Record.ID != ""; !f.HasFocused {
				f.About = &page.About{Title: row.Title, Line: row.Detail, Color: row.Tone, Facts: [][2]string{{"State", row.Status}}}
			}
		}
	}
	if p.view.ShowComposer && !p.cardOpen && !p.view.OnUpdate && (!f.HasFocused || (f.Focused.Kind != "pane" && f.Focused.Kind != "file")) {
		f.Guards["dashComposer"] = "true"
	}
	p.applyExpandedCardFacts(&f, s)
	return f
}

// InSight are the records that the page has on its cards now.
func (p *Page) InSight(page.Snapshot) []domain.Record {
	var out []domain.Record
	if shown, _ := p.view.ShownActiveFlows(); len(shown) > 0 {
		for _, flow := range shown {
			if flow.Record.ID != "" {
				out = append(out, flow.Record)
			}
		}
	}
	for _, sec := range p.view.Sections() {
		for _, row := range sec.Rows {
			if row.Record.ID != "" {
				out = append(out, row.Record)
			}
		}
	}
	return out
}

// kept is what survives an update of the app.
type kept struct {
	Section string            `json:"section"`
	Filters map[string]string `json:"filters"`
	Pages   map[string]int    `json:"pages"`
	Open    map[string]bool   `json:"open,omitempty"`
	Hidden  bool              `json:"inspectorHidden"`
	List    string            `json:"checklist,omitempty"`
}

func (p *Page) Keep(page.Snapshot) any {
	filters, pages := p.controls()
	return kept{Section: p.view.Section, Filters: filters, Pages: pages, Open: maps.Clone(p.unfolded), Hidden: p.view.Hidden, List: p.openList}
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var was kept
	if !page.ReadKept(raw, &was) {
		return
	}
	if was.Section != "" {
		p.view.Section = was.Section
	}
	for id, filter := range was.Filters {
		p.view.Places[id] = sheet.Place{Filter: filter}
	}
	for id, n := range was.Pages {
		p.view.Places[id] = sheet.Place{Filter: was.Filters[id], Page: max(0, n)}
	}
	if was.Open != nil {
		p.unfolded = was.Open
	}
	p.view.Hidden, p.openList = was.Hidden, was.List
}

// controls are the filter and the page of each list that is not at its start.
func (p *Page) controls() (filters map[string]string, pages map[string]int) {
	filters, pages = map[string]string{}, map[string]int{}
	for id, at := range p.view.Places {
		if at.Filter != "" && at.Filter != board.All {
			filters[id] = at.Filter
		}
		if at.Page > 0 {
			pages[id] = at.Page
		}
	}
	return filters, pages
}

// Act is a command to this page, for the shell and its actions.
func Act(name, arg string) page.Intent { return page.Command{Name: name, Arg: arg} }

// Turn goes on or back by pages in the list with the focus.
func Turn(by int) page.Intent { return page.Command{Name: "turn", N: by} }

// Fold folds or unfolds a task: toggle, expand, collapse, expand_all or collapse_all. Without an ID
// it is the one at the cursor.
func Fold(state, taskID string) page.Intent {
	return page.Command{Name: "fold", Arg: state + ":" + taskID}
}

// ScrollInspector moves the text in the inspector.
func ScrollInspector(lines int) page.Intent { return page.Command{Name: "inspect_scroll", N: lines} }

func updateAbout(u page.PendingUpdate, s page.Snapshot) *page.About {
	title := "Update Mabuchii"
	if u.InstalledVersion != "" {
		title = "Update to " + u.InstalledVersion
	}
	line := u.Summary
	if line == "" && u.RunningVersion != "" && u.InstalledVersion != "" {
		line = u.RunningVersion + " → " + u.InstalledVersion
	}
	var facts [][2]string
	if u.RunningVersion != "" {
		facts = append(facts, [2]string{"Running", u.RunningVersion})
	}
	if u.InstalledVersion != "" {
		facts = append(facts, [2]string{"Installed", u.InstalledVersion})
	}
	if len(u.Versions) > 0 {
		facts = append(facts, [2]string{"Pulls in", strings.Join(u.Versions, ", ")})
	}
	if u.DaemonOutdated && u.DaemonVersion != "" {
		facts = append(facts, [2]string{"Daemon", u.DaemonVersion})
	}
	for _, rel := range u.Releases {
		var parts []string
		for _, ch := range rel.Changes {
			t := strings.TrimSpace(ch.Title)
			d := strings.TrimSpace(ch.Text)
			switch {
			case t != "" && d != "" && d != t:
				parts = append(parts, t+" — "+d)
			default:
				if v := cmp.Or(t, d); v != "" {
					parts = append(parts, v)
				}
			}
		}
		desc := strings.Join(parts, "\n")
		if desc == "" {
			desc = "Release details pending"
		}
		facts = append(facts, [2]string{rel.Version, desc})
	}
	var keys [][2]string
	if k := page.CompactKey(page.KeyFor(s, "app.upgrade")); k != "" {
		keys = append(keys, [2]string{k, "upgrade"})
	}
	return &page.About{Title: title, Line: line, Color: "emerald", Facts: facts, Keys: keys}
}

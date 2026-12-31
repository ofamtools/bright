// Package dashboard is the page that shows everything at once: gauges on top, and below them the
// agents, questions, tasks, panes, pipelines, links, helpers and the noise as cards in columns.
package dashboard

import (
	"encoding/json"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
	"ofam.dev/o-edit/textedit"
)

// Page is the Dashboard. It shows a board that a worker made, and moves only its own cursor.
type Page struct {
	view    sheet.View
	pending chan *board.Board
	read    page.SettingsRead
	show    domain.Ref
	// What the pending and the shown board were asked for: the choices, and the state of the data.
	askedFor, askedData, madeFor, madeData string

	size, target     int // the rows of a list on one page, and the line that the view scrolls to
	smooth, wheeling bool
	wake             time.Time
	calls            page.ShowHelpers
	edit             *textedit.Buffer // a new task or question that is being typed
}

// Spec registers the page with the keys that belong to it alone.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	typing := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "insert", When: when, Intent: in}
	}
	return page.Spec{
		New: func() page.Page { return newPage() },
		Keys: []page.Key{
			key("enter", Act("enter", "")),
			key("tab", page.Command{Name: "list", N: 1}),
			key("backtab", page.Command{Name: "list", N: -1}),
			key("f", page.Command{Name: "next_filter", N: 1}),
			typing("esc", "", Act("leave", "")),
			typing("enter", "pasting", page.Type{Rune: ' '}),
			typing("enter", "!pasting", Act("save", "")),
		},
	}
}

func newPage() *Page {
	return &Page{view: sheet.View{Places: map[string]sheet.Place{}, Section: board.Agents}, size: 6}
}

// WakeAt asks for the next picture while the page scrolls.
func (p *Page) WakeAt() time.Time { return p.wake }

// Draw paints the board that is there. It reads nothing.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	v := p.view
	if p.edit != nil {
		v.Draft, v.Caret = p.edit.String(), p.edit.Cursor()
	}
	v.Draw(c, s)
}

func (p *Page) Facts(page.Snapshot) page.Facts {
	stops, at := p.view.Stops(p.view.Column())
	f := page.Facts{
		Cursor: page.Cursor{At: at, Size: len(stops), Chrome: sheet.HeaderRows, RowHeight: 2},
		Badge:  page.Badge{Text: "Dashboard", Color: "teal"}, ModeFor: "*",
		Extra: map[string]string{"section": p.view.Section, "wheel": "text"},
	}
	f.SetAcross(p.view.Column())
	if p.edit != nil {
		f.Editing, f.Caret, f.TextLen, f.EditText = true, p.edit.Cursor(), p.edit.Len(), p.edit.String()
	}
	if p.view.Peek {
		f.Extra["nestedNav"] = "true"
	}
	if p.view.OnGauges {
		f.SetAcross(100 + p.view.Gauge)
		if g, ok := p.view.GaugeAt(p.view.Gauge); ok {
			f.About = &page.About{Title: g.Figure + " " + g.Label, Line: g.Detail, Color: g.Tone}
		}
		return f
	}
	if sec, ok := p.view.Focused(); ok {
		f.NewKind = sec.NewKind
	}
	if row, ok := p.view.Row(); ok {
		if f.Focused, f.HasFocused = row.Record, row.Record.ID != ""; !f.HasFocused {
			f.About = &page.About{Title: row.Title, Line: row.Detail, Color: row.Tone, Facts: [][2]string{{"State", row.Status}}}
		}
	}
	return f
}

// InSight are the records that the page has on its cards now.
func (p *Page) InSight(page.Snapshot) []domain.Record {
	var out []domain.Record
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
	Hidden  bool              `json:"inspectorHidden"`
}

func (p *Page) Keep(page.Snapshot) any {
	filters, pages := p.controls()
	return kept{Section: p.view.Section, Filters: filters, Pages: pages, Hidden: p.view.Hidden}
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
	p.view.Hidden = was.Hidden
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

// ScrollInspector moves the text in the inspector.
func ScrollInspector(lines int) page.Intent { return page.Command{Name: "inspect_scroll", N: lines} }

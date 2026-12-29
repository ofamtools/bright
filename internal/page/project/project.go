// Package project implements the dedicated Project Show & Review page outside Data,
// letting the owner triage unreviewed captures, curated context, tracked items, and ignore rules.
package project

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

// Page holds the private state of the Project Show & Review page.
type Page struct {
	host      *declarative.Host
	projectID string
	project   domain.Record
	tab       string
	rows      []itemRow
	counts    tabCounts
	reloadSeq int
}

// Spec registers the Project Show & Review page with page-local triage keys and sub-tab cycling.
func Spec() page.Spec {
	// A focused dot takes the keys first. The guard goes on each side of an "||", which binds weaker.
	key := func(name, when string, in page.Intent) page.Key {
		sides := strings.Split(when, " || ")
		for i, side := range sides {
			sides[i] = strings.TrimSuffix("!dotFocused && "+side, " && ")
		}
		return page.Key{Name: name, Mode: "normal", When: strings.Join(sides, " || "), EndsCount: true, Intent: in}
	}
	tri := "tab==review || tab==context || tab==tracked"
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "tab")),
		Keys: []page.Key{
			key("a", tri, page.Command{Name: "triage_add"}), key("p", tri, page.Command{Name: "triage_pin"}),
			key("s", tri, page.Command{Name: "triage_star"}), key("c", tri, page.Command{Name: "triage_context"}),
			key("x", tri, page.Command{Name: "triage_dismiss"}), key("I", tri, page.Command{Name: "triage_ignore"}),
			key("r", "tab==overview", page.Command{Name: "triage_restore"}),
			key("space", "tab==rules", page.Command{Name: "toggle_rule"}),
			key("n", "tab==rules", page.Command{Name: "new_rule"}),
			key("enter", "", page.Command{Name: "open"}), key("esc", "!counting && !searching", page.Command{Name: "back"}),
			key("tab", "", page.Command{Name: "tab", N: 1}), key("backtab", "", page.Command{Name: "tab", N: -1}),
			key("l", "", page.Command{Name: "tab", N: 1}), key("right", "", page.Command{Name: "tab", N: 1}),
			key("h", "", page.Command{Name: "tab", N: -1}), key("left", "", page.Command{Name: "tab", N: -1}),
		},
		KeysFirst: true,
	}
}

func newPage() *Page {
	p := &Page{tab: tabReview}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 36, MinH: 12, Chrome: 6, Margin: true,
		Read: p.read, Do: p.do, Stamp: p.stamp,
	})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	if s != nil {
		p.host.Refresh(s)
	}
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "◈ " + cmp.Or(p.project.Title(), "Project Review"), Color: cmp.Or(p.project.StringProp("color"), "cyan")}
	f.Extra = map[string]string{"tab": p.tab, "shown": p.projectID}
	if s != nil {
		if strings.TrimSpace(s.Search()) != "" {
			f.Extra["searching"] = "true"
		}
		if _, on := s.FocusedDot(); on {
			f.Extra["dotFocused"] = "true"
		}
	}
	if row, ok := p.selected(); ok {
		f.Focused, f.HasFocused, f.ModeFor = row.Record, true, row.Record.Kind
	} else if p.project.ID != "" {
		f.Focused, f.HasFocused, f.ModeFor = p.project, true, "project"
	}
	if p.tab == tabRules {
		f.NewKind = "ignore_rule"
	}
	return f
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s, declarative.Text("projectId", p.projectID), declarative.Text("tab", p.tab))
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		ProjectID string `json:"projectId"`
		Tab       string `json:"tab"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	if k.ProjectID != "" {
		p.projectID = k.ProjectID
	}
	if slices.Contains(tabOrder, k.Tab) {
		p.tab = k.Tab
	}
	p.reloadSeq++
	p.host.Resume(raw, s)
}

func (p *Page) stamp(s page.Snapshot) string {
	if s == nil {
		return fmt.Sprintf("%d %s %s", p.reloadSeq, p.projectID, p.tab)
	}
	return fmt.Sprintf("%d %d %d %s %s", p.reloadSeq, s.Epoch(), s.Version(), p.projectID, p.tab)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	proj, rows, counts := loadProjectItems(s, p.projectID, p.tab)
	if proj.ID != "" {
		p.project, p.projectID = proj, proj.ID
	}
	p.rows, p.counts = rows, counts
	return declarative.Reading{
		Lines: toDeclarativeLines(rows),
		Values: func() []value.Field {
			head := cmp.Or(p.project.StringProp("icon"), "◈") + " " + cmp.Or(p.project.Title(), "Project Review")
			stats := fmt.Sprintf("%d unreviewed · %d context · %d tracked · %d rules", p.counts.Review, p.counts.Context, p.counts.Tracked, p.counts.Rules)
			sel, hasSel := p.selected()
			return append([]value.Field{
				declarative.Text("projHead", head), declarative.Text("projStats", stats),
				declarative.Flag("tabReview", p.tab == tabReview), declarative.Flag("tabContext", p.tab == tabContext),
				declarative.Flag("tabTracked", p.tab == tabTracked), declarative.Flag("tabRules", p.tab == tabRules),
				declarative.Flag("tabOverview", p.tab == tabOverview),
				declarative.Text("tReview", fmt.Sprintf(" Review (%d) ", p.counts.Review)),
				declarative.Text("tContext", fmt.Sprintf(" Context (%d) ", p.counts.Context)),
				declarative.Text("tTracked", fmt.Sprintf(" Tracked (%d) ", p.counts.Tracked)),
				declarative.Text("tRules", fmt.Sprintf(" Ignore Rules (%d) ", p.counts.Rules)),
				declarative.Text("tOverview", fmt.Sprintf(" Overview (%d) ", p.counts.Overview)),
				declarative.Text("emptyMsg", emptyMessage(p.tab)), declarative.Text("hint", hintForTab(p.tab)),
			}, previewFields(sel, hasSel)...)
		},
	}
}

func (p *Page) selected() (itemRow, bool) {
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.rows) {
		return p.rows[i], true
	}
	if len(p.rows) > 0 {
		return p.rows[0], true
	}
	return itemRow{}, false
}

func (p *Page) setProject(id string, resetTab bool) {
	if id == "" {
		return
	}
	if p.projectID != id {
		p.projectID = id
		if resetTab {
			p.tab = tabReview
		}
		p.host.Reset()
	}
	p.reloadSeq++
}

func (p *Page) do(in page.Intent, _ page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.OpenRecord:
		if in.Ref.Kind == "project" {
			p.setProject(in.Ref.ID, !in.Restore)
		}
		return nil, true
	case page.Show:
		if in.Record.Kind == "project" {
			p.setProject(in.Record.ID, true)
		}
		return nil, true
	case page.Reveal:
		if in.Record.Kind == "project" {
			p.setProject(in.Record.ID, false)
			return nil, true
		}
		return nil, false
	case page.Click:
		if in.Kind == "tab" && slices.Contains(tabOrder, in.ID) {
			if p.tab != in.ID {
				p.tab = in.ID
				p.reloadSeq++
				p.host.Reset()
			}
			return nil, true
		}
		return nil, false
	case page.Command:
		return p.command(in), true
	case page.Finished:
		p.reloadSeq++
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Err.Error(), IsErr: true}}, true
		}
		return nil, true
	default:
		return nil, false
	}
}

func (p *Page) command(in page.Command) []page.Effect {
	switch in.Name {
	case "back":
		return []page.Effect{page.Back{}}
	case "tab":
		p.tab = stepTab(p.tab, cmp.Or(in.N, 1))
		p.reloadSeq++
		p.host.Reset()
	case "open":
		if row, ok := p.selected(); ok {
			return []page.Effect{page.Open{Ref: row.Record.Ref()}}
		}
	case "new_rule":
		args := map[string]any{"matchKind": "glob"}
		if p.projectID != "" {
			args["projectId"] = p.projectID
		}
		return []page.Effect{page.Ask{Action: "ignore_rule.create", Args: args}}
	case "toggle_rule":
		if row, ok := p.selected(); ok && row.IsRule {
			enabled := row.Record.Props["enabled"] == nil || row.Record.BoolProp("enabled")
			return []page.Effect{page.Patch{Ref: row.Record.Ref(), Props: map[string]any{"enabled": !enabled}, Status: true}}
		}
	case "triage_add":
		return p.reviewSelected(statusAdded, false, false)
	case "triage_pin":
		return p.reviewSelected(statusAdded, true, false)
	case "triage_star":
		return p.reviewSelected(statusAdded, false, true)
	case "triage_context":
		return p.reviewSelected(statusContext, false, false)
	case "triage_dismiss":
		return p.reviewSelected(statusDismissed, false, false)
	case "triage_ignore":
		return p.reviewSelected(statusIgnored, false, false)
	case "triage_restore":
		if row, ok := p.selected(); ok && row.Dismissed {
			return p.reviewSelected(statusUnreviewed, false, false)
		}
		return []page.Effect{page.Status{Text: "Select a dismissed or ignored item to restore it to Review"}}
	}
	return nil
}

func (p *Page) reviewSelected(status string, pin, star bool) []page.Effect {
	row, ok := p.selected()
	if !ok || !row.Reviewable {
		return nil
	}
	args := map[string]any{"kind": row.Record.Kind, "id": row.Record.ID, "status": status}
	if pin {
		args["pin"] = true
	}
	if star {
		args["star"] = true
	}
	if p.projectID != "" {
		args["projectId"] = p.projectID
	}
	return []page.Effect{page.Run{Action: "project.review_item", Args: args}}
}

// Package project implements the dedicated Project Show & Review page outside Data,
// letting the owner browse base/sparse directories, official & suggested context, styled
// open/done tasks, newest-to-oldest project dots, inline filters, and paginated ref-pill cards.
package project

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/project/board"
	"ofam.dev/mabuchii/internal/page/project/dirs"
	"ofam.dev/mabuchii/internal/page/project/model"
	"ofam.dev/mabuchii/internal/page/project/paint"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

// Page holds the private state of the Project Show & Review page.
type Page struct {
	host      *declarative.Host
	projectID string
	tab       string
	board     *board.Board
	snap      model.Snapshot
	reloadSeq int
}

// Spec registers the Project Show & Review page with page-local triage, directory,
// pagination, inline-strip, and sub-tab keys.
func Spec() page.Spec {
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
			key("O", "focusedContext", page.Command{Name: "promote_official"}),
			key("x", tri+" || focusedContext", page.Command{Name: "triage_dismiss"}),
			key("I", tri, page.Command{Name: "triage_ignore"}),
			key("r", "tab==overview || focusedDismissed", page.Command{Name: "triage_restore"}),
			key("b", "focusedDir", page.Command{Name: "toggle_dir"}),
			key("C", "focusedDir", page.Command{Name: "set_cwd"}),
			key("space", "inStrip || inPager || focusedDir || tab==rules", page.Command{Name: "space"}),
			key("n", "tab==rules", page.Command{Name: "new_rule"}),
			key("<", "", page.Command{Name: "page_prev"}), key(">", "", page.Command{Name: "page_next"}),
			key("j", "", page.Command{Name: "nav_down"}), key("down", "", page.Command{Name: "nav_down"}),
			key("k", "", page.Command{Name: "nav_up"}), key("up", "", page.Command{Name: "nav_up"}),
			key("enter", "", page.Command{Name: "open"}), key("esc", "!counting && !searching", page.Command{Name: "back"}),
			key("tab", "", page.Command{Name: "tab", N: 1}), key("backtab", "", page.Command{Name: "tab", N: -1}),
			key("l", "", page.Command{Name: "horiz", N: 1}), key("right", "", page.Command{Name: "horiz", N: 1}),
			key("h", "", page.Command{Name: "horiz", N: -1}), key("left", "", page.Command{Name: "horiz", N: -1}),
		},
		KeysFirst: true,
	}
}

func newPage() *Page {
	p := &Page{tab: tabReview, board: board.New()}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 36, MinH: 12, Chrome: 7, Margin: true,
		Read: p.read, Do: p.do, Stamp: p.stamp,
		Painters: map[string]declarative.Painter{
			"proj_strip": func(at declarative.Place) {
				paint.Strip(at.Canvas.Screen, at.Rect, p.board, p.snap, at.Canvas.Palette, at.Canvas.Live)
			},
			"board": func(at declarative.Place) {
				paint.Cards(at.Canvas.Screen, at.Rect, p.board, p.snap, at.Canvas.Palette, at.Canvas.Live, emptyMessage(p.tab))
			},
		},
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
	proj := p.snap.Project()
	f.Badge = page.Badge{Text: "◈ " + cmp.Or(proj.Title(), "Project Review"), Color: cmp.Or(proj.StringProp("color"), "cyan")}
	f.Extra = map[string]string{"tab": p.tab, "shown": p.projectID}
	p.board.ApplyFacts(&f, p.snap)
	if s != nil {
		if strings.TrimSpace(s.Search()) != "" {
			f.Extra["searching"] = "true"
		}
		if _, on := s.FocusedDot(); on {
			f.Extra["dotFocused"] = "true"
		}
	}
	if rec, ok := p.board.FocusedRecord(p.snap); ok {
		f.Focused, f.HasFocused, f.ModeFor = rec, true, rec.Kind
	}
	if p.tab == tabRules {
		f.NewKind = "ignore_rule"
	}
	return f
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s,
		declarative.Text("projectId", p.projectID),
		declarative.Text("tab", p.tab),
		declarative.Text("filterKind", p.board.FilterKind()),
		declarative.Text("groupMode", p.board.GroupMode()),
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		ProjectID  string `json:"projectId"`
		Tab        string `json:"tab"`
		FilterKind string `json:"filterKind"`
		GroupMode  string `json:"groupMode"`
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
	if k.FilterKind != "" {
		p.board.SetFilter(k.FilterKind)
	}
	if k.GroupMode != "" {
		p.board.SetGroup(k.GroupMode)
	}
	p.reloadSeq++
	p.host.Resume(raw, s)
}

func (p *Page) stamp(s page.Snapshot) string {
	search := ""
	if s != nil {
		search = s.Search()
		return fmt.Sprintf("%d %d %d %s %s %s %s %s", p.reloadSeq, s.Epoch(), s.Version(), p.projectID, p.tab, p.board.FilterKind(), p.board.GroupMode(), search)
	}
	return fmt.Sprintf("%d %s %s %s %s", p.reloadSeq, p.projectID, p.tab, p.board.FilterKind(), p.board.GroupMode())
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	search := ""
	if s != nil {
		search = s.Search()
	}
	p.snap = model.Build(s, p.projectID, p.tab, p.board.FilterKind(), p.board.GroupMode(), search, p.board.Pages())
	if proj := p.snap.Project(); proj.ID != "" {
		p.projectID = proj.ID
	}
	p.board.Clamp(p.snap)
	return declarative.Reading{
		Values: func() []value.Field {
			proj, c := p.snap.Project(), p.snap.Counts()
			head := cmp.Or(proj.StringProp("icon"), "◈") + " " + cmp.Or(proj.Title(), "Project Review")
			stats := fmt.Sprintf("%d official · %d suggested · %d open / %d done tasks · %d base / %d sparse dirs",
				c.Official(), c.Suggested(), c.OpenTasks(), c.DoneTasks(), c.BaseDirs(), c.SparseDirs())
			return []value.Field{
				declarative.Text("projHead", head), declarative.Text("projStats", stats),
				declarative.Flag("tabReview", p.tab == tabReview), declarative.Flag("tabContext", p.tab == tabContext),
				declarative.Flag("tabTracked", p.tab == tabTracked), declarative.Flag("tabRules", p.tab == tabRules),
				declarative.Flag("tabOverview", p.tab == tabOverview),
				declarative.Text("tReview", fmt.Sprintf(" Review (%d) ", c.Review())),
				declarative.Text("tContext", fmt.Sprintf(" Context (%d) ", c.Context())),
				declarative.Text("tTracked", fmt.Sprintf(" Tracked (%d) ", c.Tracked())),
				declarative.Text("tRules", fmt.Sprintf(" Ignore Rules (%d) ", c.Rules())),
				declarative.Text("tOverview", fmt.Sprintf(" Overview (%d) ", c.Overview())),
				declarative.Text("hint", hintForTab(p.tab)),
			}
		},
	}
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
		p.board.ResetForProject()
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
				p.board.ResetForTab()
				p.reloadSeq++
				p.host.Reset()
			}
			return nil, true
		}
		if eff, handled := p.board.Click(p.snap, in.Kind, in.ID, in.Index, in.Double); handled {
			p.reloadSeq++
			return eff, true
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
		if p.board.Escape() {
			return nil
		}
		return []page.Effect{page.Back{}}
	case "tab":
		p.tab = stepTab(p.tab, cmp.Or(in.N, 1))
		p.board.ResetForTab()
		p.reloadSeq++
		p.host.Reset()
	case "nav_down":
		p.board.MoveVert(p.snap, 1)
	case "nav_up":
		p.board.MoveVert(p.snap, -1)
	case "horiz":
		step := cmp.Or(in.N, 1)
		if !p.board.MoveHoriz(p.snap, step) {
			p.tab = stepTab(p.tab, step)
			p.board.ResetForTab()
			p.reloadSeq++
			p.host.Reset()
		}
	case "page_prev":
		if p.board.StepPage(p.snap, "", -1) {
			p.reloadSeq++
		}
	case "page_next":
		if p.board.StepPage(p.snap, "", 1) {
			p.reloadSeq++
		}
	case "open":
		eff, _ := p.board.Activate(p.snap)
		p.reloadSeq++
		return eff
	case "space":
		if p.board.InStrip() || p.board.OnPager() {
			eff, _ := p.board.Activate(p.snap)
			p.reloadSeq++
			return eff
		}
		if it, ok := p.board.FocusedItem(p.snap); ok {
			if it.IsDir() {
				return dirs.TogglePatch(p.snap.Project(), it.DirPath(), p.snap.BaseDirs(), p.snap.SparseDirs())
			}
			if it.IsRule() {
				enabled := it.Record().Props["enabled"] == nil || it.Record().BoolProp("enabled")
				return []page.Effect{page.Patch{Ref: it.Record().Ref(), Props: map[string]any{"enabled": !enabled}, Status: true}}
			}
		}
	case "toggle_dir":
		if it, ok := p.board.FocusedItem(p.snap); ok && it.IsDir() {
			return dirs.TogglePatch(p.snap.Project(), it.DirPath(), p.snap.BaseDirs(), p.snap.SparseDirs())
		}
	case "set_cwd":
		if it, ok := p.board.FocusedItem(p.snap); ok && it.IsDir() {
			return dirs.SetCWDPatch(p.snap.Project(), it.DirPath(), p.snap.BaseDirs(), p.snap.SparseDirs())
		}
	case "promote_official":
		if it, ok := p.board.FocusedItem(p.snap); ok {
			return dirs.ToggleOfficialPatch(p.snap.Project(), it.Record().Ref())
		}
	case "new_rule":
		args := map[string]any{"matchKind": "glob"}
		if p.projectID != "" {
			args["projectId"] = p.projectID
		}
		return []page.Effect{page.Ask{Action: "ignore_rule.create", Args: args}}
	case "triage_add":
		return p.reviewSelected(statusAdded, false, false)
	case "triage_pin":
		return p.reviewSelected(statusAdded, true, false)
	case "triage_star":
		return p.reviewSelected(statusAdded, false, true)
	case "triage_context":
		if p.tab == tabContext {
			if it, ok := p.board.FocusedItem(p.snap); ok {
				return dirs.ToggleOfficialPatch(p.snap.Project(), it.Record().Ref())
			}
		}
		return p.reviewSelected(statusContext, false, false)
	case "triage_dismiss":
		if it, ok := p.board.FocusedItem(p.snap); ok {
			eff := dirs.DismissContextPatch(p.snap.Project(), it.Record().Ref())
			if it.Reviewable() {
				eff = append(eff, p.reviewSelected(statusDismissed, false, false)...)
			}
			return eff
		}
	case "triage_ignore":
		return p.reviewSelected(statusIgnored, false, false)
	case "triage_restore":
		if it, ok := p.board.FocusedItem(p.snap); ok && it.IsDismissed() {
			eff := dirs.RestoreContextPatch(p.snap.Project(), it.Record().Ref())
			if it.Reviewable() {
				eff = append(eff, p.reviewSelected(statusUnreviewed, false, false)...)
			}
			return eff
		}
		return []page.Effect{page.Status{Text: "Select a dismissed or ignored item to restore it to Review"}}
	}
	return nil
}

func (p *Page) reviewSelected(status string, pin, star bool) []page.Effect {
	it, ok := p.board.FocusedItem(p.snap)
	if !ok || !it.Reviewable() {
		return nil
	}
	rec := it.Record()
	args := map[string]any{"kind": rec.Kind, "id": rec.ID, "status": status}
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

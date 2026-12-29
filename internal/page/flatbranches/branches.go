// Package flatbranches is the flat Branches page: an inspectable list of local and remote
// branches for the active repo, with Local, Remote, and Both filters. Pressing Enter opens the
// selected branch in Compare without modifying any worktrees on disk.
package flatbranches

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/branches"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	filterLocal = iota
	filterRemote
	filterBoth
	filterCount

	headLines = 3
	wakeEvery = 5 * time.Second
)

var filterNames = [filterCount]string{"local", "remote", "both"}

// Spec registers the flat Branches page and its normal-mode keys.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "tab"), cycles.Stepping(cycles.View, "filter")),
		Keys: []page.Key{
			key("f", page.Command{Name: "filter", N: 1}),
			key("F", page.Command{Name: "filter", N: -1}),
			key("L", page.Command{Name: "set_filter", Arg: "local"}),
			key("R", page.Command{Name: "set_filter", Arg: "remote"}),
			key("B", page.Command{Name: "set_filter", Arg: "both"}),
			key("tab", page.Command{Name: "tab", N: 1}),
			key("backtab", page.Command{Name: "tab", N: -1}),
			key("enter", page.Command{Name: "open"}),
			key("x", page.Command{Name: "only_reads"}),
			key("d", page.Command{Name: "only_reads"}),
		},
	}
}

type branchRow struct {
	branch   domain.GraphBranch
	head     bool
	dirty    bool
	ahead    int
	behind   int
	hasSync  bool
	commit   domain.Commit
	worktree domain.Record
	hasWT    bool
	linkText string
	linkTone string
}

// Page keeps the active repo's branch snapshot and the current Local/Remote/Both filter.
type Page struct {
	host   *declarative.Host
	in     page.ShowGraph
	filter int
	rows   []branchRow
	wake   time.Time
}

func newPage() *Page {
	p := &Page{filter: filterBoth}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 44, MinH: headLines + 2, Chrome: headLines,
		Margin: true, Read: p.read, Do: p.do,
	})
	return p
}

// WakeAt keeps relative commit ages current and lets background repo updates appear.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.host.Draw(c, s) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "⎇ Branches", Color: "cyan"}
	f.Extra = map[string]string{
		"filter": filterNames[p.filter],
		"repo":   p.in.RepoID,
	}
	if i, ok := p.host.Current(); ok && i < len(p.rows) {
		r := p.rows[i]
		f.Extra["branch"] = r.branch.Name
		if r.hasWT {
			f.Focused, f.HasFocused = r.worktree, true
			if dir := r.worktree.StringProp("path"); dir != "" {
				f.Places = []string{dir}
			}
			return f
		}
	}
	if p.in.RepoID != "" {
		if repo, ok := s.Record(domain.Ref{Kind: "repo", ID: p.in.RepoID}); ok {
			f.Focused, f.HasFocused = repo, true
			if dir := repo.StringProp("path"); dir != "" {
				f.Places = []string{dir}
			}
		}
	}
	return f
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ShowGraph:
		p.in = in
		return nil, true
	case page.Settle:
		if now := s.Now(); !now.Before(p.wake) {
			p.wake = now.Add(wakeEvery)
		}
		return nil, false
	case page.Command:
		return p.command(in), true
	}
	return nil, false
}

func (p *Page) command(in page.Command) []page.Effect {
	switch in.Name {
	case "filter":
		step := cmp.Or(in.N, 1)
		p.filter = ((p.filter+step)%filterCount + filterCount) % filterCount
	case "set_filter":
		if idx := slices.Index(filterNames[:], strings.ToLower(in.Arg)); idx >= 0 {
			p.filter = idx
		}
	case "tab":
		step := cmp.Or(in.N, 1)
		return []page.Effect{page.Run{Action: branches.StepRepo, Args: map[string]any{"step": step}}}
	case "open":
		i, ok := p.host.Current()
		if !ok || i >= len(p.rows) || p.in.RepoID == "" {
			return nil
		}
		return []page.Effect{page.Run{
			Action: "ui.page.branches",
			Args:   map[string]any{"repoId": p.in.RepoID, "branch": p.rows[i].branch.Name},
		}}
	case "only_reads":
		return []page.Effect{page.Status{Text: "This page only inspects branches: worktrees are left alone"}}
	}
	return nil
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	p.rows = nil
	localN, remoteN := 0, 0
	var lines []declarative.Line
	if g := p.in.Graph; g != nil {
		laneByWT, laneByBranch := indexLanes(s, p.in.RepoID)
		headBranch := g.Folder(p.in.Folder).Branch
		mainAt := g.MainAt()
		for _, b := range g.Branches() {
			if b.Remote {
				remoteN++
			} else {
				localN++
			}
			if !p.matchesFilter(b) {
				continue
			}
			r := p.buildRow(s, g, b, headBranch, mainAt, laneByWT, laneByBranch)
			scopeWord := "local"
			if b.Remote {
				scopeWord = "remote"
			}
			if !searchbox.Shared(s, b.Name, scopeWord, r.commit.Short(), r.commit.Subject, r.commit.Author, r.linkText) {
				continue
			}
			p.rows = append(p.rows, r)
			row := r
			lines = append(lines, declarative.Line{
				Key:    rowKey(b),
				Record: row.worktree,
				Values: func() []value.Field { return rowFields(row, s) },
			})
		}
	}
	totalN := localN + remoteN
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return p.pageValues(localN, remoteN, totalN)
		},
	}
}

func (p *Page) matchesFilter(b domain.GraphBranch) bool {
	switch p.filter {
	case filterLocal:
		return !b.Remote
	case filterRemote:
		return b.Remote
	default:
		return true
	}
}

func (p *Page) buildRow(
	s page.Snapshot, g *domain.CommitGraph, b domain.GraphBranch, headBranch string, mainAt int,
	laneByWT, laneByBranch map[string]string,
) branchRow {
	r := branchRow{branch: b, head: !b.Remote && headBranch != "" && b.Name == headBranch}
	if at := g.Find(b.Hash); at >= 0 {
		r.commit = g.Commit(at)
		if mainAt >= 0 {
			r.ahead, r.behind = g.AheadBehind(at, mainAt)
			r.hasSync = true
		}
	}
	if !b.Remote {
		if wtID := p.in.Trees[b.Name]; wtID != "" {
			if wt, ok := s.Record(domain.Ref{Kind: "worktree", ID: wtID}); ok {
				r.worktree, r.hasWT, r.dirty = wt, true, wt.BoolProp("dirty")
			}
			if title := laneByWT[wtID]; title != "" {
				r.linkText, r.linkTone = title, "cyan"
			}
		}
		if r.linkText == "" {
			if title := laneByBranch[b.Name]; title != "" {
				r.linkText, r.linkTone = title, "cyan"
			} else if who := p.in.AtWork[b.Name]; who != "" {
				r.linkText, r.linkTone = who, "violet"
			} else if dir := p.in.Folders[b.Name]; dir != "" {
				r.linkText, r.linkTone = filepath.Base(dir), "dim"
			}
		}
		if r.dirty && r.linkText != "" {
			r.linkText = "~ " + r.linkText
		}
	}
	return r
}

func indexLanes(s page.Snapshot, repoID string) (byWT, byBranch map[string]string) {
	byWT, byBranch = map[string]string{}, map[string]string{}
	for lane := range s.Records("lane") {
		if lane.BoolProp("archived") {
			continue
		}
		if r := lane.StringProp("repoId"); repoID != "" && r != "" && r != repoID {
			continue
		}
		title := strings.TrimSpace(lane.Title())
		if title == "" {
			continue
		}
		if wtID := lane.StringProp("worktreeId"); wtID != "" && byWT[wtID] == "" {
			byWT[wtID] = title
		}
		if br := lane.StringProp("branch"); br != "" && byBranch[br] == "" {
			byBranch[br] = title
		}
	}
	return byWT, byBranch
}

func rowKey(b domain.GraphBranch) string {
	if b.Remote {
		return "remote:" + b.Name
	}
	return "local:" + b.Name
}

func rowFields(r branchRow, s page.Snapshot) []value.Field {
	mark, markTone := "  ", "muted"
	switch {
	case r.head:
		mark, markTone = "* ", "emerald"
	case r.dirty:
		mark, markTone = "● ", "amber"
	}
	scopeText, scopeTone := "local", "emerald"
	nameTone := "text"
	if r.branch.Remote {
		scopeText, scopeTone, nameTone = "remote", "blue", "cyan"
	} else if r.head {
		nameTone = "emerald"
	}
	syncText, syncTone := formatSync(r.ahead, r.behind, r.hasSync)
	age := ""
	if !r.commit.At.IsZero() {
		age = domain.AgeSince(r.commit.At, s.Now())
	} else if !r.branch.At.IsZero() {
		age = domain.AgeSince(r.branch.At, s.Now())
	}
	return []value.Field{
		declarative.Flag("starred", r.hasWT && s.Starred(r.worktree)),
		declarative.Flag("isHead", r.head),
		declarative.Toned("mark", mark, markTone),
		declarative.Toned("name", r.branch.Name, nameTone),
		declarative.Toned("scope", scopeText, scopeTone),
		declarative.Toned("sync", syncText, syncTone),
		declarative.Text("commit", r.commit.Short()),
		declarative.Text("subject", domain.OthersText(r.commit.Subject)),
		declarative.Text("age", age),
		declarative.Toned("link", r.linkText, cmp.Or(r.linkTone, "dim")),
	}
}

func formatSync(ahead, behind int, ok bool) (string, string) {
	if !ok {
		return "", "muted"
	}
	switch {
	case ahead > 0 && behind > 0:
		return fmt.Sprintf("+%d -%d", ahead, behind), "amber"
	case ahead > 0:
		return fmt.Sprintf("+%d", ahead), "emerald"
	case behind > 0:
		return fmt.Sprintf("-%d", behind), "amber"
	default:
		return "=", "muted"
	}
}

func (p *Page) pageValues(localN, remoteN, totalN int) []value.Field {
	head := []declarative.Word{{Text: "Branches", Tone: "text", Bold: true}}
	if p.in.Repo != "" {
		head = append(head, declarative.Word{Text: " · " + p.in.Repo, Tone: "muted"})
	}
	if p.in.Repos > 1 {
		head = append(head,
			declarative.Word{Text: fmt.Sprintf("   %d of %d repos, ", p.in.Place, p.in.Repos), Tone: "muted"},
			declarative.Word{Text: "tab", Tone: "dim"},
			declarative.Word{Text: " next", Tone: "muted"},
		)
	}
	sub := []declarative.Word{
		{Text: "enter", Tone: "text", Bold: true}, {Text: " compare · ", Tone: "muted"},
		{Text: "f", Tone: "text", Bold: true}, {Text: " cycle · ", Tone: "muted"},
		{Text: "L", Tone: "text", Bold: true}, {Text: " local · ", Tone: "muted"},
		{Text: "R", Tone: "text", Bold: true}, {Text: " remote · ", Tone: "muted"},
		{Text: "B", Tone: "text", Bold: true}, {Text: " both · ", Tone: "muted"},
		{Text: "/", Tone: "text", Bold: true}, {Text: " search", Tone: "muted"},
	}
	if p.in.Problem != "" {
		sub = []declarative.Word{{Text: "Could not refresh branches: " + p.in.Problem, Tone: "amber"}}
	}
	empty := "No matching branches in this filter (press f or B for Both)."
	if p.in.Graph == nil {
		switch {
		case p.in.Problem != "":
			empty = "Could not read branches: " + p.in.Problem
		case p.in.RepoID == "":
			empty = "Bright knows no repo yet. Run bright repo sync in a repository folder."
		default:
			empty = "Reading branches…"
		}
	}
	return []value.Field{
		declarative.Words("head", head...),
		declarative.Words("sub", sub...),
		declarative.Text("filter", filterNames[p.filter]),
		declarative.Text("localTab", " Local "+strconv.Itoa(localN)+" "),
		declarative.Text("remoteTab", " Remote "+strconv.Itoa(remoteN)+" "),
		declarative.Text("bothTab", " Both "+strconv.Itoa(totalN)+" "),
		declarative.Text("empty", empty),
	}
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s, value.Field{Name: "filter", Value: value.TextOf(filterNames[p.filter])})
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Filter string `json:"filter"`
	}
	if page.ReadKept(raw, &k) {
		if idx := slices.Index(filterNames[:], strings.ToLower(k.Filter)); idx >= 0 {
			p.filter = idx
		}
	}
	p.host.Resume(raw, s)
}

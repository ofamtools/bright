// Package checkouts has the Worktrees, Repos, and Dirty pages: which branch and folder, who works
// in it, and what is not committed, not merged or not finished. How they look is in view.json.
package checkouts

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

var viewParts = func() map[string]json.RawMessage {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("checkouts view.json: " + err.Error())
	}
	return parts
}()

const (
	refreshEvery = 10 * time.Second
	minW, minH   = 40, 9
)

// Specs registers the Worktrees page and the Repos page.
func Specs() (trees, repos page.Spec) {
	trees = page.Spec{New: func() page.Page { return &Trees{} }, Cycles: cycles.All(cycles.Columns(cycles.View)), Keys: keys(
		key("tab", page.Column{Step: 1}),
		key("backtab", page.Column{Step: -1}),
	)}
	repos = page.Spec{New: func() page.Page { return &Repos{folded: map[string]bool{}} }, Keys: keys(
		key("tab", page.Command{Name: "repo", N: 1}),
		key("backtab", page.Command{Name: "repo", N: -1}),
		key("space", page.Command{Name: "fold"}),
	)}
	return trees, repos
}

func key(name string, in page.Intent) page.Key {
	return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
}

func keys(more ...page.Key) []page.Key {
	return append(more,
		key("enter", page.Command{Name: "open"}),
		key("a", page.Command{Name: "agent"}),
		key("t k", page.Command{Name: "task"}),
		key("v", page.Command{Name: "lane"}),
		key("o", page.Command{Name: "all_removed"}),
		key("r", page.Command{Name: "refresh"}),
		key("x", page.Command{Name: "only_reads"}),
		key("d", page.Command{Name: "only_reads"}),
	)
}

// source is what the shell read last.
type source struct {
	repos   []domain.WorkRepo
	problem string
	loaded  bool
	wake    time.Time
}

func (r *source) show(in page.ShowRepos, now time.Time) {
	r.wake, r.loaded, r.problem = now.Add(refreshEvery), true, ""
	if in.Err != nil {
		r.problem = in.Err.Error()
		return
	}
	r.repos = in.Repos
}

func (r *source) reread(now time.Time)   { r.wake = now }
func (r *source) reading()               { r.wake = time.Time{} }
func (r *source) wakeAt() time.Time      { return r.wake }
func (r *source) all() []domain.WorkRepo { return r.repos }
func (r *source) read() bool             { return r.loaded && r.problem == "" }
func (r *source) extra() map[string]string {
	if r.loaded {
		return map[string]string{"loaded": "true"}
	}
	return nil
}

func (r *source) trouble() string {
	switch {
	case r.problem != "":
		return "Could not read the repos: " + r.problem
	case !r.loaded:
		return "Reading the repos…"
	}
	return ""
}

func (r *source) trees() []domain.WorkTree {
	var out, gone []domain.WorkTree
	for _, repo := range r.repos {
		for _, t := range repo.Trees {
			if t.Removed {
				gone = append(gone, t)
			} else {
				out = append(out, t)
			}
		}
	}
	slices.SortStableFunc(gone, func(a, b domain.WorkTree) int { return b.ChangedAt.Compare(a.ChangedAt) })
	return append(out, gone...)
}

func treeMatches(s page.Snapshot, t domain.WorkTree) bool {
	if strings.TrimSpace(s.Search()) == "" {
		return true
	}
	texts := []string{t.Repo, t.Path}
	if t.TaskID != "" {
		texts = append(texts, s.TaskTitle(t.TaskID))
	}
	for _, p := range t.Panes {
		texts = append(texts, p.Name)
	}
	for _, l := range t.Lanes {
		texts = append(texts, l.Title)
	}
	return searchbox.Shared(s, t.Branch, texts...)
}

type links struct {
	ref   domain.Ref
	panes []domain.WorkPane
	lanes []domain.WorkLane
	tasks []string
}

func treeLinks(t domain.WorkTree) links {
	l := links{ref: domain.Ref{Kind: "worktree", ID: t.ID}, panes: t.Panes, lanes: t.Lanes}
	if t.TaskID != "" {
		l.tasks = []string{t.TaskID}
	}
	return l
}

func (l links) open(name string) []page.Effect {
	many := func(n int, what string) []page.Effect {
		if n == 0 {
			return []page.Effect{page.Status{Text: "No " + what + " here", IsErr: true}}
		}
		return []page.Effect{page.Status{Text: count(n, what) + ": go to a worktree first, or press enter for the list"}}
	}
	repo := l.ref.Kind == "repo"
	switch name {
	case "open":
		return []page.Effect{page.Open{Ref: l.ref}}
	case "agent":
		if len(l.panes) == 0 || repo && len(l.panes) > 1 {
			return many(len(l.panes), "agent")
		}
		return []page.Effect{page.Attach{Pane: l.panes[0].ID, OnAgents: true}}
	case "task":
		if len(l.tasks) == 0 || repo && len(l.tasks) > 1 {
			return many(len(l.tasks), "task")
		}
		return []page.Effect{page.Follow{Record: domain.Record{Kind: "task", ID: l.tasks[0]}}}
	case "lane":
		if len(l.lanes) == 0 || repo && len(l.lanes) > 1 {
			return many(len(l.lanes), "lane")
		}
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: "lane", ID: newestOpen(l.lanes).ID}}}
	case "only_reads":
		return []page.Effect{page.Status{Text: "This page only reads: it does not change or remove worktrees"}}
	}
	return nil
}

func newestOpen(lanes []domain.WorkLane) domain.WorkLane {
	for _, l := range slices.Backward(lanes) {
		if domain.OpenLaneStatus(l.Status) {
			return l
		}
	}
	return lanes[len(lanes)-1]
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func mergedInto(t domain.WorkTree) string {
	return cmp.Or(strings.TrimPrefix(t.MergedInto, "origin/"), "merged")
}

func emptyMsg(s page.Snapshot, trouble, fallback string) string {
	switch {
	case trouble != "":
		return trouble
	case strings.TrimSpace(s.Search()) != "":
		return "Nothing matches the search. esc clears it."
	}
	return fallback
}

func rightPad(text string, w int) string {
	if n := w - runewidth.StringWidth(text); n > 0 {
		return strings.Repeat(" ", n) + text
	}
	return text
}

func stripToken(mark page.ProjectMark, pal render.Palette) string {
	if mark.Assigned {
		return colorToken(mark.Color, pal)
	}
	return "border"
}

func colorToken(c vt.Color, pal render.Palette) string {
	switch c {
	case pal.Amber:
		return "amber"
	case pal.Orange, pal.NoProject:
		return "orange"
	case pal.Gold:
		return "gold"
	case pal.Emerald:
		return "emerald"
	case pal.Jade:
		return "jade"
	case pal.Teal:
		return "teal"
	case pal.Lime:
		return "lime"
	case pal.Cyan:
		return "cyan"
	case pal.Sky:
		return "sky"
	case pal.Rose:
		return "rose"
	case pal.Crimson:
		return "crimson"
	case pal.Magenta:
		return "magenta"
	case pal.Orchid:
		return "orchid"
	case pal.Pink:
		return "pink"
	case pal.Blue:
		return "blue"
	case pal.Indigo:
		return "indigo"
	case pal.Violet, pal.Accent:
		return "violet"
	case pal.Plum:
		return "plum"
	case pal.Slate:
		return "slate"
	case pal.Zinc:
		return "zinc"
	case pal.Muted:
		return "muted"
	case pal.Border:
		return "border"
	case pal.Text:
		return "text"
	}
	return "dim"
}

func statusGlyph(state string) string {
	if spec, ok := domain.LookupStatusIndicator(state); ok {
		return spec.Glyph
	}
	return "○"
}

func segmentWords(name string, states []string, maxW int) value.Field {
	if len(states) == 0 || maxW <= 0 {
		return declarative.Text(name, "")
	}
	fit := render.SegmentsThatFit(maxW, 3, true)
	more := ""
	if len(states) > fit {
		fit = max(0, render.SegmentsThatFit(maxW-4, 3, true))
		more = fmt.Sprintf("+%d", len(states)-fit)
		states = states[:fit]
	}
	var words []declarative.Word
	for i, state := range states {
		if i > 0 {
			words = append(words, declarative.Word{Text: " ", Tone: "dim"})
		}
		if state == "planned" || state == "idle" {
			words = append(words, declarative.Word{Text: "───", Tone: "muted", Cut: true})
		} else {
			words = append(words, declarative.Word{Text: "━━━", Tone: state, Bold: true, Cut: true})
		}
	}
	if more != "" {
		words = append(words, declarative.Word{Text: " " + more, Tone: "muted", Cut: true})
	}
	return declarative.Words(name, words...)
}

func agentWords(name string, panes []domain.WorkPane, maxW int) value.Field {
	if len(panes) == 0 || maxW <= 0 {
		return declarative.Text(name, "")
	}
	more, w := "", maxW
	if len(panes) > 1 {
		more = fmt.Sprintf("+%d", len(panes)-1)
		w -= len(more) + 1
	}
	head := runewidth.Truncate(panes[0].Name, max(0, w-2), "…")
	words := []declarative.Word{
		{Text: statusGlyph(panes[0].Status) + " ", Tone: panes[0].Status, Cut: true},
		{Text: head, Tone: "dim", Cut: true},
	}
	if more != "" {
		words = append(words, declarative.Word{Text: " " + more, Tone: "muted", Cut: true})
	}
	return declarative.Words(name, words...)
}

func chipFields(availW int, startX int, labels []string, active int) []value.Field {
	var out []value.Field
	x := startX
	for i, label := range labels {
		if x >= availW-6 {
			break
		}
		pill := " " + label + " "
		pw := runewidth.StringWidth(pill)
		if x+pw > availW {
			continue
		}
		k := "c" + strconv.Itoa(i)
		out = append(out, declarative.Text(k, pill), declarative.Flag(k+"on", i == active))
		x += pw + 1
	}
	return out
}

func tabIndex(in page.Click) int {
	if n, err := strconv.Atoi(in.ID); err == nil {
		return n
	}
	return in.Index
}

type badgeSpec struct {
	text, tone string
	on         bool
}

func detailFields(strip, title string, badges []badgeSpec, facts []string, lines [][3]string, hint string, dotRows int) []value.Field {
	facts = slices.DeleteFunc(facts, func(f string) bool { return f == "" })
	out := []value.Field{
		declarative.Toned("dStrip", "▎ ", strip),
		declarative.Text("dTitle", title),
		declarative.Text("dFacts", strings.Join(facts, " · ")),
		declarative.Flag("hasDetailDots", dotRows > 0),
		declarative.Text("dotsPad", dotstrip.PadLines(dotRows)),
		declarative.Text("hint", hint),
	}
	for i, b := range badges[:min(3, len(badges))] {
		k := "b" + strconv.Itoa(i)
		out = append(out, declarative.Text(k, " "+b.text+" "), declarative.Flag(k+"On", b.on), declarative.Text(k+"Tone", b.tone))
	}
	row := 0
	for _, l := range lines {
		if l[1] == "" || row >= 4 {
			continue
		}
		k := "d" + strconv.Itoa(row)
		out = append(out, declarative.Text(k+"L", l[0]), declarative.Toned(k+"V", strings.Join(strings.Fields(l[1]), " "), cmp.Or(l[2], "dim")))
		row++
	}
	return out
}

func detailDotsRows(s page.Snapshot, rec domain.Record) int {
	if rec.ID == "" {
		return 0
	}
	return dotstrip.RecordRows(rec, s)
}

func agentSummary(panes []domain.WorkPane) (string, string) {
	names := make([]string, len(panes))
	for i, p := range panes {
		names[i] = p.Name
	}
	label := "Agent"
	if len(panes) > 1 {
		label = "Agents"
	}
	return label, strings.Join(names, ", ")
}

func laneSummary(lanes []domain.WorkLane) (string, string) {
	var open, closed []string
	for _, l := range slices.Backward(lanes) {
		text := l.Title + " (" + l.Status + ")"
		if domain.OpenLaneStatus(l.Status) {
			open = append(open, text)
		} else {
			closed = append(closed, text)
		}
	}
	label := "Lane"
	if len(lanes) > 1 {
		label = "Lanes"
	}
	return label, strings.Join(append(open, closed...), " · ")
}

func treeDetailFields(s page.Snapshot, pal render.Palette, t domain.WorkTree, hint string) []value.Field {
	now := s.Now()
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.ID})
	path := domain.ShortCwd(t.Path)
	if t.Removed {
		path = "was at " + path
	}
	ahead := ""
	if t.Ahead > 0 && !t.Main {
		ahead = count(t.Ahead, "commit") + " ahead"
	}
	var badges []badgeSpec
	if t.Main {
		badges = append(badges, badgeSpec{text: "MAIN CHECKOUT", tone: "surfaceHi"})
	} else {
		if t.Done {
			badges = append(badges, badgeSpec{text: "✔ DONE", tone: "emerald", on: true})
		} else {
			badges = append(badges, badgeSpec{text: "NOT DONE", tone: "surfaceHi"})
		}
		if t.Merged {
			badges = append(badges, badgeSpec{text: "◆ MERGED", tone: "teal", on: true})
		} else {
			badges = append(badges, badgeSpec{text: "NOT MERGED", tone: "surfaceHi"})
		}
		if t.Removed {
			badges = append(badges, badgeSpec{text: "REMOVED FROM DISK", tone: "surfaceHi"})
		}
	}
	var lines [][3]string
	if t.TaskID != "" {
		lines = append(lines, [3]string{"Task", s.TaskTitle(t.TaskID), "text"})
	}
	al, av := agentSummary(t.Panes)
	lines = append(lines, [3]string{al, av, "dim"})
	ll, lv := laneSummary(t.Lanes)
	lines = append(lines, [3]string{ll, lv, "dim"})
	when := "known for " + domain.AgeSince(t.Since, now) + " · last change " + domain.AgeSince(t.ChangedAt, now)
	if t.Merged && !t.MergedAt.IsZero() {
		when += " · merged into " + t.MergedInto + " " + domain.AgeSince(t.MergedAt, now)
	}
	lines = append(lines, [3]string{"Age", when, "dim"})
	return detailFields(stripToken(s.ProjectMark(rec), pal), t.Branch, badges, []string{t.Repo, t.EditsText(), ahead, path}, lines, hint, detailDotsRows(s, rec))
}

func repoDetailFields(s page.Snapshot, pal render.Palette, repo domain.WorkRepo, hint string) []value.Field {
	now := s.Now()
	rec, _ := s.Record(domain.Ref{Kind: "repo", ID: repo.ID})
	mark := s.ProjectMark(rec)
	col := "dim"
	if repo.Release.Freeable(now) {
		col = "orange"
	} else if repo.Release.Held() {
		col = "emerald"
	}
	al, av := agentSummary(repo.Panes())
	ll, lv := laneSummary(repo.Lanes)
	lines := [][3]string{
		{"Release", repo.Release.Text(now), col},
		{al, av, "dim"},
		{ll, lv, "dim"},
	}
	return detailFields(stripToken(mark, pal), repo.Name, []badgeSpec{{text: "⑂ " + repo.Branch, tone: "surfaceHi"}}, []string{domain.ShortCwd(repo.Path), rec.StringProp("remote"), mark.Title}, lines, hint, detailDotsRows(s, rec))
}

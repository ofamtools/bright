// Package checkouts has the Worktrees page and the Repos page: which branch and folder, who works
// in it, and what is not committed, not merged or not finished. The shell reads git in the
// background. Both pages only read.
package checkouts

import (
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

// refreshEvery is how old the lists get while a page is on the screen. Each read asks git about
// every worktree on disk.
const refreshEvery = 10 * time.Second

// Specs registers the Worktrees page and the Repos page.
func Specs() (trees, repos page.Spec) {
	trees = page.Spec{New: func() page.Page { return &Trees{} }, Keys: keys(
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

// keys are the keys of both pages, and more. x and d change a worktree elsewhere in Bright.
func keys(more ...page.Key) []page.Key {
	return append(more,
		key("enter", page.Command{Name: "open"}),
		key("a", page.Command{Name: "agent"}),
		key("t", page.Command{Name: "task"}),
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

// trouble is why there is nothing to show, or nothing when all is well.
func (r *source) trouble() string {
	switch {
	case r.problem != "":
		return "Could not read the repos: " + r.problem
	case !r.loaded:
		return "Reading the repos…"
	}
	return ""
}

// trees are all worktrees: those on disk repo by repo, then the removed ones, the last one first.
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

// matches reports whether every word of the search is in one of the texts.
func matches(search string, texts ...string) bool {
	all := strings.ToLower(strings.Join(texts, "\n"))
	for _, word := range strings.Fields(strings.ToLower(search)) {
		if !strings.Contains(all, word) {
			return false
		}
	}
	return true
}

func treeMatches(s page.Snapshot, t domain.WorkTree) bool {
	search := s.Search()
	if strings.TrimSpace(search) == "" {
		return true
	}
	texts := []string{t.Branch, t.Repo, t.Path}
	if t.TaskID != "" {
		texts = append(texts, s.TaskTitle(t.TaskID))
	}
	for _, p := range t.Panes {
		texts = append(texts, p.Name)
	}
	for _, l := range t.Lanes {
		texts = append(texts, l.Title)
	}
	return matches(search, texts...)
}

// links are what the keys of a row go to.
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

// open carries out a key that goes somewhere.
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

// newestOpen is the lane that is worked on, or else the last one.
func newestOpen(lanes []domain.WorkLane) domain.WorkLane {
	for _, l := range slices.Backward(lanes) {
		if domain.OpenLaneStatus(l.Status) {
			return l
		}
	}
	return lanes[len(lanes)-1]
}

package coordination

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/o-agentkit/transcript"
)

const (
	// StillThere is how long an agent counts as at work after its last call in a worktree.
	StillThere = 10 * time.Minute
	// longestCall is how long a call counts of which no end was seen: it runs, or it was cut off.
	longestCall = 10 * time.Minute
)

// Whereabouts knows where agents work. It goes by the tool calls in their saved conversations,
// also in those of their subagents, and keeps no text. Only new lines are read each time.
type Whereabouts struct {
	mu    sync.Mutex
	talks map[string]*talk // by the path of the conversation
	real  map[string]string
}

func NewWhereabouts() *Whereabouts {
	return &Whereabouts{talks: map[string]*talk{}, real: map[string]string{}}
}

// talk is one conversation: that of a pane, or of one of its subagents.
type talk struct {
	reader *transcript.Reader
	helper string // the name of the subagent
	ok     bool
	steps  []transcript.Step
}

func (t *talk) read() {
	if t.reader == nil {
		return
	}
	if t.ok = t.reader.Read(0) == nil; t.ok {
		t.steps = t.reader.Steps()
	}
}

func (t *talk) known() bool              { return t.ok }
func (t *talk) name() string             { return t.helper }
func (t *talk) calls() []transcript.Step { return t.steps }

func newTalk(tool, path, name string, isHelper bool) *talk {
	r, _ := transcript.OpenSteps(tool, path, isHelper)
	return &talk{reader: r, helper: name}
}

// conversation is what the turns say about one: which pane had it, and since when.
type conversation struct {
	tool, path string
	panes      []paneSince
}

type paneSince struct {
	id string
	at time.Time
}

func newConversation(tool, path string) *conversation { return &conversation{tool: tool, path: path} }

func (c *conversation) in(pane string, since time.Time) {
	c.panes = append(c.panes, paneSince{pane, since})
	slices.SortFunc(c.panes, func(a, b paneSince) int { return a.at.Compare(b.at) })
}

// from is the tool that saved it, and the file.
func (c *conversation) from() (tool, path string) { return c.tool, c.path }

// paneAt is the pane that had the conversation at a time. One can go on in another pane.
func (c *conversation) paneAt(at time.Time) string {
	id := c.panes[0].id
	for _, p := range c.panes {
		if p.at.After(at) {
			break
		}
		id = p.id
	}
	return id
}

// conversations are those that the turns of all panes belong to.
func conversations(turns []domain.Record) map[string]*conversation {
	out := map[string]*conversation{}
	for _, turn := range turns {
		path, pane := turn.StringProp("transcriptPath"), turn.StringProp("paneId")
		if path == "" || pane == "" {
			continue
		}
		if out[path] == nil {
			out[path] = newConversation(turn.StringProp("harness"), path)
		}
		out[path].in(pane, turn.CreatedAt)
	}
	return out
}

// visit is one call of an agent in a worktree.
type visit struct {
	pane, helper string
	start, end   time.Time
	files        []string // that its edit tool wrote
}

func newVisit(pane, helper string, start, end time.Time, files []string) visit {
	if end.IsZero() {
		end = start.Add(longestCall)
	}
	return visit{pane: pane, helper: helper, start: start, end: end, files: files}
}

func (v visit) who() domain.WorkPane { return domain.WorkPane{ID: v.pane, Helper: v.helper} }
func (v visit) since() time.Time     { return v.start }
func (v visit) until() time.Time     { return v.end }

// has allows two seconds after the end, for a program that writes as it stops.
func (v visit) has(at time.Time) bool {
	return !at.Before(v.start) && !at.After(v.end.Add(2*time.Second))
}

func (v visit) wrote(file string) bool { return slices.Contains(v.files, file) }

// visits reads what is new and says who worked in which worktree. trees has the path of each
// worktree. read holds the conversations that could be read.
func (w *Whereabouts) visits(talks map[string]*conversation, trees map[string]string) (byTree map[string][]visit, read map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	type job struct {
		of   *conversation
		talk *talk
	}
	var jobs []job
	for _, c := range talks {
		tool, path := c.from()
		jobs = append(jobs, job{c, w.follow(tool, path, "", false)})
		for path, name := range transcript.Helpers(tool, path) {
			jobs = append(jobs, job{c, w.follow(tool, path, cmp.Or(name, "a subagent"), true)})
		}
	}
	atOnce(len(jobs), func(i int) { jobs[i].talk.read() })
	folders := map[string]string{} // the real path of a worktree to its ID
	for id, path := range trees {
		folders[w.realPath(path)] = id
	}
	byTree, read = map[string][]visit{}, map[string]bool{}
	for _, j := range jobs {
		if j.talk.known() && j.talk.name() == "" {
			_, path := j.of.from()
			read[path] = true
		}
		for _, s := range j.talk.calls() {
			var files []string
			for _, file := range s.Files {
				files = append(files, w.realPath(file))
			}
			v := newVisit(j.of.paneAt(s.Start), j.talk.name(), s.Start, s.End, files)
			var there []string
			for _, path := range slices.Concat(s.Dirs, files) {
				if id := treeOf(folders, w.realPath(path)); id != "" && !slices.Contains(there, id) {
					there = append(there, id)
					byTree[id] = append(byTree[id], v)
				}
			}
		}
	}
	for _, list := range byTree {
		slices.SortStableFunc(list, func(a, b visit) int { return a.since().Compare(b.since()) })
	}
	return byTree, read
}

func (w *Whereabouts) follow(tool, path, name string, isHelper bool) *talk {
	t := w.talks[path]
	if t == nil {
		t = newTalk(tool, path, name, isHelper)
		w.talks[path] = t
	}
	return t
}

// realPath follows links once for each path: /tmp is a link on a Mac.
func (w *Whereabouts) realPath(path string) string {
	real, ok := w.real[path]
	if !ok {
		dir, name := filepath.Split(path)
		if real = gittrack.Canonical(path); real == path && name != "" {
			real = filepath.Join(gittrack.Canonical(filepath.Clean(dir)), name) // the file can be gone
		}
		w.real[path] = real
	}
	return real
}

// treeOf is the worktree that a path is in: the nearest one, as a worktree can be inside another.
func treeOf(folders map[string]string, path string) string {
	for {
		if id := folders[path]; id != "" {
			return id
		}
		up := filepath.Dir(path)
		if up == path || !strings.HasPrefix(path, "/") {
			return ""
		}
		path = up
	}
}

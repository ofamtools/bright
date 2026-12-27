package runs

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

type section string

const (
	needsYou section = "NEEDS YOU"
	atWork   section = "AT WORK"
	today    section = "DONE TODAY"
	canStart section = "YOU CAN START"
	earlier  section = "EARLIER"
)

var sections = []section{needsYou, atWork, today, canStart, earlier}

// line is one row of the list: a run, a pipeline to start, or the row that opens the earlier runs.
type line struct {
	in   section
	run  *run
	pipe *pipe
}

func (l line) section() section { return l.in }
func (l line) ofRun() (run, bool) {
	if l.run == nil {
		return run{}, false
	}
	return *l.run, true
}
func (l line) ofPipe() (pipe, bool) {
	if l.pipe == nil {
		return pipe{}, false
	}
	return *l.pipe, true
}

func (l line) id() string {
	switch {
	case l.run != nil:
		return "run:" + l.run.id()
	case l.pipe != nil:
		return "pipeline:" + l.pipe.id()
	}
	return string(earlier)
}

// pipe is a pipeline that can be started.
type pipe struct {
	rec  domain.Record
	plan []page.Step
	on   string // the task that it always works on
}

func (p pipe) record() domain.Record { return p.rec }
func (p pipe) id() string            { return p.rec.ID }
func (p pipe) name() string          { return p.rec.Title() }
func (p pipe) steps() []page.Step    { return p.plan }
func (p pipe) worksOn() string       { return p.on }

// board is every run and pipeline, sorted by what they need.
type board struct {
	runs    []run
	pipes   []pipe
	found   int // the first pipes are those that the search finds, the others belong to runs
	list    []line
	counts  map[section]int
	longest int // the most steps that a run in the list has
}

func (b board) rows() []line        { return b.list }
func (b board) all() []run          { return b.runs }
func (b board) pipelines() []pipe   { return b.pipes }
func (b board) count(s section) int { return b.counts[s] }
func (b board) segments() int       { return max(1, b.longest) }

func (b board) runByID(id string) (run, bool) {
	if i := slices.IndexFunc(b.runs, func(r run) bool { return r.id() == id }); i >= 0 {
		return b.runs[i], true
	}
	return run{}, false
}

func (b board) pipeByID(id string) (pipe, bool) {
	if i := slices.IndexFunc(b.pipes, func(p pipe) bool { return p.id() == id }); i >= 0 {
		return b.pipes[i], true
	}
	return pipe{}, false
}

func (b board) pipeAt(i int) (pipe, bool) {
	if i < 0 || i >= len(b.pipes) {
		return pipe{}, false
	}
	return b.pipes[i], true
}

// ticking is true while something in the list changes with time alone.
func (b board) ticking() bool {
	return slices.ContainsFunc(b.runs, func(r run) bool { return r.state() == working || r.state() == queued })
}

func (b board) index(id string) int {
	return slices.IndexFunc(b.list, func(l line) bool { return l.id() == id })
}

func newPipe(rec domain.Record, s page.Snapshot) pipe {
	p := pipe{rec: rec, plan: s.Steps(rec)}
	if id := rec.StringProp("taskId"); id != "" {
		p.on = cmp.Or(s.TaskTitle(id), "a task that is gone")
	}
	return p
}

// newest sorts the latest run first.
func (r run) newest(other run) int {
	return cmp.Or(other.rec.CreatedAt.Compare(r.rec.CreatedAt), cmp.Compare(r.id(), other.id()))
}

// behind notes whether a newer run took the place of this one.
func (r *run) behind(newer bool) { r.hidden = newer }

// NeedYou is how many runs stand under "needs you". It looks at no reasons and no steps of the
// pipelines, so that the number is cheap to keep in sight on other pages.
func NeedYou(s page.Snapshot) int {
	var b board
	b.readRuns(s, nil)
	n := 0
	for _, r := range b.all() {
		if r.section(s.Now()) == needsYou {
			n++
		}
	}
	return n
}

func readBoard(s page.Snapshot, known reasons, openEarlier bool) board {
	b := board{counts: map[section]int{}}
	for rec := range s.Records("pipeline") {
		b.pipes = append(b.pipes, newPipe(rec, s))
	}
	b.found = len(b.pipes)
	b.readRuns(s, known)
	b.sort(s, openEarlier)
	return b
}

// readRuns reads the runs of the pipelines, the newest first.
func (b *board) readRuns(s page.Snapshot, known reasons) {
	busy := askFollowed(s)
	for rec := range s.Records("run") {
		if rec.StringProp("pipelineId") == "" {
			continue // it belongs to no pipeline, and has no steps to show
		}
		p, ok := b.pipeByID(rec.StringProp("pipelineId"))
		if !ok && known != nil {
			if stored, ok := s.Record(domain.Ref{Kind: "pipeline", ID: rec.StringProp("pipelineId")}); ok {
				p = newPipe(stored, s)
				b.pipes = append(b.pipes, p)
			}
		}
		b.runs = append(b.runs, readRun(rec, p.record(), p.steps(), known, busy, s))
	}
	// A run that failed or went silent is settled by a newer one of the same.
	slices.SortStableFunc(b.runs, func(x, y run) int { return x.newest(y) })
	seen := map[string]bool{}
	for i := range b.runs {
		key := b.runs[i].pipelineID() + " " + b.runs[i].taskID()
		b.runs[i].behind(seen[key])
		seen[key] = true
	}
}

func (b *board) sort(s page.Snapshot, openEarlier bool) {
	in := map[section][]line{}
	search := domain.CompileFilterMode(s.FilterMode("*"), s.Search())
	hit := func(name string, more ...string) bool {
		_, ok := search.MatchFields(name, "", name+" "+strings.Join(more, " "))
		return search.IsEmpty() || ok
	}
	for i := range b.runs {
		if r := &b.runs[i]; hit(r.name(), r.pipeline(), r.sentence()) {
			where := r.section(s.Now())
			in[where] = append(in[where], line{in: where, run: r})
		}
	}
	slices.SortStableFunc(in[today], func(x, y line) int {
		a, _ := x.ofRun()
		b, _ := y.ofRun()
		return b.last().Compare(a.last())
	})
	for i := range b.found {
		in[canStart] = append(in[canStart], line{in: canStart, pipe: &b.pipes[i]})
	}
	for _, where := range sections {
		b.counts[where] = len(in[where])
		if where == earlier && len(in[where]) > 0 {
			b.list = append(b.list, line{in: earlier})
			if !openEarlier && search.IsEmpty() {
				continue
			}
		}
		b.list = append(b.list, in[where]...)
	}
	for _, l := range b.list {
		if r, ok := l.ofRun(); ok {
			b.longest = max(b.longest, len(r.parts()))
		}
	}
}

func (r run) section(now time.Time) section {
	switch r.st {
	case asking, stuck, paused:
		return needsYou
	case failed, lost:
		if r.hidden {
			return earlier
		}
		return needsYou
	case working, queued:
		return atWork
	}
	y, m, d := r.last().Local().Date()
	if ny, nm, nd := now.Local().Date(); y == ny && m == nm && d == nd {
		return today
	}
	return earlier
}

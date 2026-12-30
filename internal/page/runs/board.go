package runs

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
)

type section string

const (
	needsYou section = "NEEDS YOU"
	atWork   section = "AT WORK"
	today    section = "DONE TODAY"
	canStart section = "YOU CAN START"
	earlier  section = "EARLIER"

	stableAtWorkSetting = "ui.runs_stable_pane_order"
)

var sections = []section{needsYou, atWork, today, canStart, earlier}

// line is one row of the list: a run, a pipeline to start, what several runs worked for,
// an individual expanded step under a run/pipeline, or the row that opens the earlier ones.
type line struct {
	in      section
	run     *run
	pipe    *pipe
	bundle  *bundle
	set     bool   // it stands for all runs that made something ready for the bundle
	deep    int    // 0, or how far it is inside the bundle/run
	ends    bool   // the last one so deep
	bars    string // the lines of the rows around it that go on below
	hasStep bool   // true when this row is an individual step inside an expanded run or pipeline
	stepIdx int    // 0-based step index when hasStep is true
}

func (l line) section() section { return l.in }
func (l line) ofStep() (int, bool) {
	if !l.hasStep {
		return 0, false
	}
	return l.stepIdx, true
}
func (l line) stepOwnerRun() (run, bool) {
	if !l.hasStep || l.run == nil {
		return run{}, false
	}
	return *l.run, true
}
func (l line) stepOwnerPipe() (pipe, bool) {
	if !l.hasStep || l.pipe == nil {
		return pipe{}, false
	}
	return *l.pipe, true
}
func (l line) ofRun() (run, bool) {
	if l.run == nil || l.hasStep {
		return run{}, false
	}
	return *l.run, true
}
func (l line) ofPipe() (pipe, bool) {
	if l.pipe == nil || l.hasStep {
		return pipe{}, false
	}
	return *l.pipe, true
}

// ofBundle is the bundle that the row itself is, and not what is in it.
func (l line) ofBundle() (*bundle, bool) {
	return l.bundle, l.bundle != nil && l.deep == 0 && !l.hasStep
}

// within is the bundle that the row is or belongs to, or nil.
func (l line) within() *bundle { return l.bundle }
func (l line) depth() int      { return l.deep }
func (l line) isSet() bool     { return l.set }

// arms are the lines of the tree in front of the row.
func (l line) arms() string {
	if l.ends {
		return l.bars + "└─"
	}
	return l.bars + "├─"
}

// below is what stands in front of the arms of the rows inside this one: a bar for each row
// around them that has another one after it.
func (l line) below() string {
	switch {
	case l.deep == 0:
		return ""
	case l.ends:
		return l.bars + "   "
	}
	return l.bars + "│  "
}

// stepLines is a row for each step of the run or the pipeline that this row is.
func (l line) stepLines() []line {
	n := 0
	if r, ok := l.ofRun(); ok {
		n = len(r.parts())
	} else if target, ok := l.ofPipe(); ok {
		n = len(target.steps())
	}
	out := make([]line, n)
	for i := range out {
		out[i] = line{
			in: l.in, run: l.run, pipe: l.pipe, bundle: l.bundle,
			deep: l.deep + 1, ends: i == n-1, bars: l.below(), hasStep: true, stepIdx: i,
		}
	}
	return out
}

// parent is the row that this one is folded into, or "".
func (l line) parent() string {
	if l.hasStep {
		if l.run != nil {
			return "run:" + l.run.id()
		}
		if l.pipe != nil {
			return "pipeline:" + l.pipe.id()
		}
	}
	switch {
	case l.deep == 0:
		return ""
	case l.deep == 1:
		return l.bundle.ID()
	}
	return l.bundle.setID()
}

func (l line) id() string {
	if l.hasStep {
		return l.parent() + ":step:" + strconv.Itoa(l.stepIdx)
	}
	switch {
	case l.set:
		return l.bundle.setID()
	case l.bundle != nil && l.deep == 0:
		return l.bundle.ID()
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

	// Only while the runs for the same thing are one row.
	book    *releasebook.Book
	bundles []*bundle
	loose   []run // the runs that are in no bundle
	usual   map[string]releasebook.Usual
	folded  [2]int // the bundles that are whole, and the others, among the earlier ones
}

func (b board) grouped() bool { return b.book != nil }

// lastOf is the run that has the work of another one now.
func (b board) lastOf(runID string) string { return b.book.Last(runID) }

// away says what is among the earlier ones.
func (b board) away() string { return releasebook.Count(b.folded[0], b.folded[1]) }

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
	if s.Flag(domain.PipelinesGroupSetting, true) {
		b.readBundles(s)
	}
	n := 0
	for _, l := range b.top(s.Now()) {
		if l.section() == needsYou {
			n++
		}
	}
	return n
}

// top is a row for each bundle and for each run that is in none, unsorted.
func (b *board) top(now time.Time) []line {
	runs := b.runs
	if b.grouped() {
		runs = b.loose
	}
	out := make([]line, 0, len(b.bundles)+len(runs))
	for _, g := range b.bundles {
		out = append(out, line{in: g.section(now), bundle: g})
	}
	for i := range runs {
		out = append(out, line{in: runs[i].section(now), run: &runs[i]})
	}
	return out
}

func readBoard(s page.Snapshot, known reasons, open map[string]bool) board {
	b := board{counts: map[section]int{}}
	for rec := range s.Records("pipeline") {
		b.pipes = append(b.pipes, newPipe(rec, s))
	}
	b.found = len(b.pipes)
	b.readRuns(s, known)
	if s.Flag(domain.PipelinesGroupSetting, true) {
		b.readBundles(s)
	}
	b.sort(s, open)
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

func (b *board) sort(s page.Snapshot, open map[string]bool) {
	in := map[section][]line{}
	search := domain.CompileFilterMode(s.FilterMode("*"), s.Search())
	hit := func(name, all string) bool {
		_, ok := search.MatchFields(name, "", all)
		return search.IsEmpty() || ok
	}
	for _, l := range b.top(s.Now()) {
		if hit(l.finds()) {
			in[l.section()] = append(in[l.section()], l)
		}
	}
	stableAtWork := s.Flag(stableAtWorkSetting, true)
	sorted := []section{today}
	if b.grouped() {
		sorted = sections
	}
	for _, where := range sorted {
		if where == atWork && stableAtWork {
			continue
		}
		slices.SortStableFunc(in[where], func(x, y line) int {
			return cmp.Or(y.last().Compare(x.last()), cmp.Compare(x.id(), y.id()))
		})
	}
	if stableAtWork {
		slices.SortStableFunc(in[atWork], compareStableAtWork)
	}
	for i := range b.found {
		in[canStart] = append(in[canStart], line{in: canStart, pipe: &b.pipes[i]})
	}
	for _, where := range sections {
		b.counts[where] = len(in[where])
		if where == earlier && len(in[where]) > 0 {
			b.list = append(b.list, line{in: earlier})
			for _, l := range in[where] {
				if g, ok := l.ofBundle(); ok && g.whole() {
					b.folded[0]++
				} else {
					b.folded[1]++
				}
			}
			if !open[string(earlier)] && search.IsEmpty() {
				continue
			}
		}
		show := func(row line) {
			b.list = append(b.list, row)
			if open[row.id()] {
				b.list = append(b.list, row.stepLines()...)
			}
		}
		for _, l := range in[where] {
			if g, ok := l.ofBundle(); ok {
				b.list = append(b.list, l)
				for _, inner := range g.innerLines(where, open) {
					show(inner)
				}
			} else {
				show(l)
			}
		}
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
	return doneSection(r.last(), now)
}

// finds is the name of a row, and everything that a search looks through.
func (l line) finds() (name, all string) {
	if l.bundle != nil {
		m := l.bundle.meta()
		return m.Name, strings.Join([]string{m.Name, m.Label, m.Kind, m.Finds}, " ")
	}
	r := *l.run
	return r.name(), strings.Join([]string{r.name(), r.pipeline(), r.sentence()}, " ")
}

func (l line) last() time.Time {
	switch {
	case l.bundle != nil:
		return l.bundle.last()
	case l.run != nil:
		return l.run.last()
	}
	return time.Time{}
}

func (l line) createdAt() time.Time {
	switch {
	case l.bundle != nil:
		return l.bundle.createdAt()
	case l.run != nil:
		return l.run.record().CreatedAt
	}
	return time.Time{}
}

func compareStableAtWork(x, y line) int {
	xt, yt := x.createdAt(), y.createdAt()
	switch {
	case !xt.IsZero() && !yt.IsZero():
		if d := xt.Compare(yt); d != 0 {
			return d
		}
	case !xt.IsZero():
		return -1
	case !yt.IsZero():
		return 1
	}
	return cmp.Compare(x.id(), y.id())
}

func doneSection(at, now time.Time) section {
	y, m, d := at.Local().Date()
	if ny, nm, nd := now.Local().Date(); y == ny && m == nm && d == nd {
		return today
	}
	return earlier
}

package queues

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// The groups of a queue on the page. The names are the keys of `groups` and `notes` in the field
// `page` of a queue.
const (
	groupTaken   = "taken"
	groupNext    = "next"
	groupWaits   = "waits_for_you"
	groupBack    = "given_back"
	groupStopped = "stopped"
)

// storedOutput is how much of the output of a step stands in the run itself.
const storedOutput = 2000

// wording is the field `page` of a queue: what it calls its things. All of it can be left out.
type wording struct {
	Run    string            `json:"run"`
	Entry  string            `json:"entry"`
	Groups map[string]string `json:"groups"`
	Notes  map[string]string `json:"notes"`
	Makes  string            `json:"makes"`

	// Results are by the ID of a step what stands beside it when it gave something, with the
	// same places as Run.
	Results map[string]string `json:"results"`
}

// try is one try to find out what is wrong with an entry.
type try struct {
	What    string  `json:"what"`
	OK      bool    `json:"ok"`
	Result  string  `json:"result"`
	Seconds float64 `json:"seconds"`
}

// board is what was found, sorted for the page.
type board struct {
	queues  []domain.Record
	entries []domain.Record
	answers []domain.Record
	made    []domain.Record
	told    []domain.Record
	runs    []run
	problem string
}

// run is one run with the steps that it has, and pipe what it is a run of.
type run struct {
	rec     domain.Record
	pipe    domain.Record
	steps   []page.StepResult
	changed bool // the pipeline has other steps now
	title   string
	words   wording  // of its queue
	said    []string // beside each step what it gave
}

func (r run) id() string                { return r.rec.ID }
func (r run) state() string             { return r.rec.StringProp("status") }
func (r run) name() string              { return r.title }
func (r run) parts() []page.StepResult  { return r.steps }
func (r run) result(i int) string       { return r.said[i] }
func (r run) makes() string             { return r.words.Makes }
func (r run) record() domain.Record     { return r.rec }
func (r run) pipeRecord() domain.Record { return r.pipe }
func (r run) of() string                { return r.rec.StringProp("pipelineId") }
func (r run) stepsChanged() bool        { return r.changed }
func (r run) oneAtATime() bool          { return r.pipe.StringProp("runs") == domain.RunsOne }

// pipeline is its name.
func (r run) pipeline() string {
	if t := r.pipe.StringProp("title"); t != "" {
		return t
	}
	name, _, _ := strings.Cut(r.rec.Title(), " · ")
	return name
}

func (r run) live() bool {
	return slices.Contains([]string{"queued", "running", "needs_input", "paused"}, r.state())
}

// at is the step that it works on or stopped at, or -1.
func (r run) at() int {
	for _, want := range []string{"running", "needs_input", "failed", "cancelled", "pending"} {
		if i := slices.IndexFunc(r.steps, func(p page.StepResult) bool { return p.Status == want }); i >= 0 {
			return i
		}
	}
	return -1
}

// ended is when its last step ended.
func (r run) ended() time.Time {
	var end time.Time
	for _, p := range r.steps {
		if t := p.Started.Add(time.Duration(p.DurationMs) * time.Millisecond); !p.Started.IsZero() && t.After(end) {
			end = t
		}
	}
	if end.IsZero() {
		return r.rec.UpdatedAt
	}
	return end
}

// startedBy is the run that started it. Empty means that a person or a queue did.
func (r run) startedBy() string { return r.rec.StringProp("startedByRunId") }

func readJSON(rec domain.Record, name string, into any) {
	raw := rec.Props[name]
	if text, ok := raw.(string); ok {
		_ = json.Unmarshal([]byte(text), into)
	} else if raw != nil {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, into)
	}
}

func wordsOf(queue domain.Record) (w wording) {
	readJSON(queue, "page", &w)
	return w
}

func triesOf(entry domain.Record) (out []try) {
	readJSON(entry, "tries", &out)
	return out
}

// queueOf is the queue that a run took its entries from.
func queueOf(rec domain.Record) string {
	var values map[string]any
	readJSON(rec, "values", &values)
	id, _ := values["queueId"].(string)
	return id
}

// readBoard sorts what was found. It is the only place that asks for more records, so it runs
// when something changed and not at each key.
func readBoard(f Found, s page.Snapshot) *board {
	b := &board{answers: f.Answers, told: f.Told, made: f.Made, problem: f.Problem}
	b.queues = slices.Clone(f.Queues)
	slices.SortStableFunc(b.queues, func(x, y domain.Record) int {
		return cmp.Compare(strings.ToLower(x.Title()), strings.ToLower(y.Title()))
	})
	b.entries = slices.Clone(f.Entries)
	slices.SortStableFunc(b.entries, func(x, y domain.Record) int { return x.CreatedAt.Compare(y.CreatedAt) })
	for _, rec := range f.Runs {
		r := newRun(rec, wordsOf(b.queueOfRun(rec, f.Runs)), f.Made, s)
		b.runs = append(b.runs, r)
	}
	slices.SortStableFunc(b.runs, func(x, y run) int { return y.record().CreatedAt.Compare(x.record().CreatedAt) })
	return b
}

// nameIn is the name of the record that a run made, or what its queue calls it, or its pipeline.
func (r run) nameIn(made []domain.Record, s page.Snapshot) string {
	for _, m := range made {
		if m.StringProp("runId") == r.id() {
			return m.Title()
		}
	}
	name, ok := fill(r.words.Run, r.outputs(s))
	if !ok {
		return r.pipeline()
	}
	return name
}

// newRun reads the steps of a run, with what each of them gave in the words of its queue.
func newRun(rec domain.Record, w wording, made []domain.Record, s page.Snapshot) run {
	r := run{rec: rec, words: w, steps: s.Run(rec).Results}
	names := fieldNames(s, w.Makes, rec.Kind, onEntry, onQueue)
	for i, p := range r.steps {
		text, ok := fill(w.Results[p.ID], r.outputs(s))
		if !ok && p.Status != "pending" {
			text = gave(r.whole(i, s), names)
		}
		r.said = append(r.said, text)
	}
	r.pipe, _ = s.Record(domain.Ref{Kind: "pipeline", ID: r.of()})
	if plan := s.Steps(r.pipe); len(plan) > 0 {
		r.changed = !slices.EqualFunc(plan, r.steps, func(p page.Step, q page.StepResult) bool { return p.ID == q.ID })
	}
	r.title = r.nameIn(made, s)
	return r
}

// outputs finds what a step of the run gave, by the ID of the step.
func (r run) outputs(s page.Snapshot) func(step string) string {
	return func(step string) string {
		return r.whole(slices.IndexFunc(r.steps, func(p page.StepResult) bool { return p.ID == step }), s)
	}
}

// fieldNames gives a field the name that the first of these nouns declares for it, or its own.
func fieldNames(s page.Snapshot, kinds ...string) func(string) string {
	schemas := s.Schemas()
	return func(name string) string {
		for _, kind := range kinds {
			for _, n := range schemas {
				if spec, ok := n.PropertySpec(name); ok && n.Kind == kind && spec.Label != "" {
					return spec.Label
				}
			}
		}
		return name
	}
}

// queueOfRun is the queue that a run belongs to: the one it took its entries from, the one with
// the entry that it makes ready, the one that has its pipeline, or that of the run that started it.
func (b *board) queueOfRun(rec domain.Record, all []domain.Record) domain.Record {
	for range len(all) + 1 {
		id, pipe := queueOf(rec), rec.StringProp("pipelineId")
		if i := slices.IndexFunc(b.entries, func(e domain.Record) bool { return e.StringProp("readyRunId") == rec.ID }); id == "" && i >= 0 {
			id = b.entries[i].StringProp("queueId")
		}
		if i := slices.IndexFunc(b.queues, func(q domain.Record) bool {
			return pipe != "" && (q.StringProp("runPipelineId") == pipe || q.StringProp("readyPipelineId") == pipe)
		}); id == "" && i >= 0 {
			id = b.queues[i].ID
		}
		by := rec.StringProp("startedByRunId")
		if id != "" || by == "" {
			return b.queueByID(id)
		}
		rec = byID(all, by)
	}
	return domain.Record{}
}

// Near leaves out the runs that have nothing to do with the queues, and those long ago.
func Near(queues, entries, runs []domain.Record) []domain.Record {
	const kept = 40 // of each pipeline
	runs = slices.Clone(runs)
	slices.SortStableFunc(runs, func(x, y domain.Record) int { return y.CreatedAt.Compare(x.CreatedAt) })
	in, pipes, count := map[string]bool{}, map[string]bool{}, map[string]int{}
	for _, q := range queues {
		pipes[q.StringProp("runPipelineId")], pipes[q.StringProp("readyPipelineId")] = true, true
	}
	delete(pipes, "")
	for _, e := range entries {
		in[e.StringProp("runId")], in[e.StringProp("readyRunId")] = true, true
	}
	for _, r := range runs {
		if p := r.StringProp("pipelineId"); (pipes[p] || queueOf(r) != "") && count[p] < kept {
			count[p]++
			in[r.ID] = true
		}
	}
	for i := len(runs) - 1; i >= 0; i-- { // the oldest first: a run is started before those that it starts
		in[runs[i].ID] = in[runs[i].ID] || runs[i].StringProp("startedByRunId") != "" && in[runs[i].StringProp("startedByRunId")]
	}
	return slices.DeleteFunc(runs, func(r domain.Record) bool { return !in[r.ID] })
}

// Makes is the noun whose records the runs of a queue make, when the queue names one.
func Makes(queue domain.Record) string { return wordsOf(queue).Makes }

// whole is what step i gave, from the file of the run when the run keeps only its start.
func (r run) whole(i int, s page.Snapshot) string {
	if i < 0 {
		return ""
	}
	if text := r.steps[i].Output; len(text) < storedOutput {
		return text
	}
	if kept, ok := s.(page.StepOutputs); ok {
		if text := kept.StepOutput(r.rec, i); text != "" {
			return text
		}
	}
	return r.steps[i].Output
}

func (b *board) allQueues() []domain.Record  { return b.queues }
func (b *board) allEntries() []domain.Record { return b.entries }
func (b *board) messages() []domain.Record   { return b.told }
func (b *board) records() []domain.Record    { return b.made } // of the nouns that queues name
func (b *board) trouble() string             { return b.problem }

func (b *board) queueByID(id string) domain.Record {
	return byID(b.queues, id)
}

func (b *board) entry(id string) domain.Record { return byID(b.entries, id) }

func byID(all []domain.Record, id string) domain.Record {
	if i := slices.IndexFunc(all, func(r domain.Record) bool { return r.ID == id }); i >= 0 && id != "" {
		return all[i]
	}
	return domain.Record{}
}

// run is the run with an ID, or the one that goes on from it after a restart.
func (b *board) run(id string) (run, bool) {
	at := func(id string) int { return slices.IndexFunc(b.runs, func(r run) bool { return r.id() == id }) }
	i := at(id)
	if i < 0 || id == "" {
		return run{}, false
	}
	now := domain.RunNow(b.runs[i].record(), func(id string) (domain.Record, bool) {
		if i := at(id); i >= 0 {
			return b.runs[i].record(), true
		}
		return domain.Record{}, false
	})
	return b.runs[at(now.ID)], true
}

// turnOf is the run that a pipeline has to wait for, when it does one at a time.
func (b *board) turnOf(pipelineID string) (run, bool) {
	i := slices.IndexFunc(b.runs, func(r run) bool {
		return pipelineID != "" && r.of() == pipelineID && r.live() && r.oneAtATime()
	})
	if i < 0 {
		return run{}, false
	}
	return b.runs[i], true
}

// goesOnIn says of an entry of the queue that is getting ready whether that goes on by itself, with the
// same rule as the one that starts the queue.
func (b *board) goesOnIn(queue domain.Record) func(entry domain.Record) bool {
	pipe := queue.StringProp("readyPipelineId")
	return func(e domain.Record) bool {
		if r, ok := b.run(e.StringProp("readyRunId")); ok || pipe == "" {
			return r.state() == "running"
		}
		ahead, taken := b.turnOf(pipe)
		return !taken || ahead.state() == "running"
	}
}

// goesOn is true for a run that a restart cut off and that goes on as another one here.
func (b *board) goesOn(r run) bool {
	now, _ := b.run(r.id())
	return now.id() != r.id()
}

// next is the hand-in of the same branch after this one.
func (b *board) next(e domain.Record) (domain.Record, bool) {
	i := slices.IndexFunc(b.entries, func(o domain.Record) bool { return e.ID != "" && o.StringProp("replacesId") == e.ID })
	if i < 0 {
		return domain.Record{}, false
	}
	return b.entries[i], true
}

// group is where an entry stands. One that came back and was handed in again stands there once.
func (b *board) group(e domain.Record) string {
	if _, again := b.next(e); again && groupOf(e) != groupTaken {
		return ""
	}
	return groupOf(e)
}

// timeOf is a time that an entry keeps, or else the one that every record has.
func timeOf(e domain.Record, prop string, or time.Time) time.Time {
	if at := domain.EntryTime(e, prop); !at.IsZero() {
		return at
	}
	return or
}

func handedIn(e domain.Record) time.Time { return timeOf(e, "handedInAt", e.CreatedAt) }
func since(e domain.Record) time.Time    { return timeOf(e, "stateSince", e.UpdatedAt) }

// runsOf are the runs with the entries of a queue, the newest first. Those that make one entry
// ready stand at that entry.
func (b *board) runsOf(queue domain.Record) []run {
	pipe, ready := queue.StringProp("runPipelineId"), queue.StringProp("readyPipelineId")
	var out []run
	for _, r := range b.runs {
		if b.goesOn(r) || r.of() == ready && ready != pipe {
			continue
		}
		if from := queueOf(r.record()); from == queue.ID || from == "" && pipe != "" && r.of() == pipe {
			out = append(out, r)
		}
	}
	return out
}

// entriesOf are the entries that a run has, or had when it ended.
func (b *board) entriesOf(runID string) []domain.Record {
	var out []domain.Record
	for _, e := range b.entries {
		if st := e.StringProp("state"); e.StringProp("runId") == runID && (st == domain.EntryTaken || st == domain.EntryDone) {
			out = append(out, e)
		}
	}
	return out
}

// startedFrom are the runs that a run started, and those that they started, in that order.
func (b *board) startedFrom(id string) []run {
	var out []run
	seen := map[string]bool{id: true}
	for from := []string{id}; len(from) > 0; from = from[1:] {
		for i := len(b.runs) - 1; i >= 0; i-- {
			if r := b.runs[i]; r.startedBy() == from[0] && !seen[r.id()] {
				seen[r.id()] = true
				out, from = append(out, r), append(from, r.id())
			}
		}
	}
	return out
}

// answersOn are the answers about an entry, the oldest first: those of the run that makes it
// ready, and those about its commit.
func (b *board) answersOn(e domain.Record) []domain.Record {
	var out []domain.Record
	runID, commit := e.StringProp("readyRunId"), e.StringProp("commit")
	for _, a := range b.answers {
		if runID != "" && a.StringProp("runId") == runID || commit != "" && a.StringProp("commit") == commit {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(x, y domain.Record) int { return x.CreatedAt.Compare(y.CreatedAt) })
	return out
}

func groupOf(e domain.Record) string {
	switch e.StringProp("state") {
	case domain.EntryTaken:
		return groupTaken
	case domain.EntryGettingReady, domain.EntryReady, "":
		return groupNext
	case domain.EntryWaitsForYou:
		return groupWaits
	case domain.EntryGivenBack:
		return groupBack
	case domain.EntryStopped:
		return groupStopped
	}
	return ""
}

// before is how long a step took the last time that it went through.
func (b *board) before(r run, step string) time.Duration {
	for _, o := range b.runs {
		if o.id() == r.id() || o.of() != r.of() || o.live() {
			continue
		}
		for _, p := range o.parts() {
			if p.ID == step && p.Status == "passed" && p.DurationMs > 0 {
				return time.Duration(p.DurationMs) * time.Millisecond
			}
		}
	}
	return 0
}

// ticking is true while the time of something goes on.
func (b *board) ticking() bool {
	return slices.ContainsFunc(b.runs, run.live)
}

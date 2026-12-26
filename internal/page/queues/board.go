package queues

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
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
}

func (r run) id() string               { return r.rec.ID }
func (r run) state() string            { return r.rec.StringProp("status") }
func (r run) name() string             { return r.title }
func (r run) parts() []page.StepResult { return r.steps }
func (r run) record() domain.Record    { return r.rec }
func (r run) stepsChanged() bool       { return r.changed }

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
		r := run{rec: rec, steps: s.Run(rec).Results}
		r.pipe, _ = s.Record(domain.Ref{Kind: "pipeline", ID: rec.StringProp("pipelineId")})
		if plan := s.Steps(r.pipe); len(plan) > 0 {
			r.changed = !slices.EqualFunc(plan, r.steps, func(p page.Step, q page.StepResult) bool { return p.ID == q.ID })
		}
		r.title = b.nameOf(r, s)
		b.runs = append(b.runs, r)
	}
	slices.SortStableFunc(b.runs, func(x, y run) int { return y.rec.CreatedAt.Compare(x.rec.CreatedAt) })
	return b
}

// nameOf is the name of the record that a run made, or what its queue calls it, or its pipeline.
func (b *board) nameOf(r run, s page.Snapshot) string {
	for _, m := range b.made {
		if m.StringProp("runId") == r.id() {
			return m.Title()
		}
	}
	w := wordsOf(b.queueByID(queueOf(r.rec)))
	name, ok := fill(w.Run, func(step string) string {
		i := slices.IndexFunc(r.steps, func(p page.StepResult) bool { return p.ID == step })
		return wholeOutput(r, i, s)
	})
	if !ok {
		return r.pipeline()
	}
	return name
}

// wholeOutput is what step i gave, from the file of the run when the run keeps only its start.
func wholeOutput(r run, i int, s page.Snapshot) string {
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

func (b *board) run(id string) (run, bool) {
	if i := slices.IndexFunc(b.runs, func(r run) bool { return r.id() == id }); i >= 0 && id != "" {
		return b.runs[i], true
	}
	return run{}, false
}

// runsOf are the runs with the entries of a queue, the newest first.
func (b *board) runsOf(queue domain.Record) []run {
	pipe := queue.StringProp("runPipelineId")
	var out []run
	for _, r := range b.runs {
		if from := queueOf(r.rec); from == queue.ID || from == "" && pipe != "" && r.rec.StringProp("pipelineId") == pipe {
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
		if o.id() == r.id() || o.rec.StringProp("pipelineId") != r.rec.StringProp("pipelineId") || o.live() {
			continue
		}
		for _, p := range o.steps {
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

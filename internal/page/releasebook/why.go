package releasebook

import (
	"encoding/json"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Cause is why a try brought nothing out, as far as its steps know it. The record of a try names only the
// step that failed.
type Cause struct {
	says      string
	blameless bool     // no branch is to blame
	breaking  []string // the branches that are
}

func (c Cause) known() bool   { return c.says != "" }
func (c Cause) words() string { return c.says }
func (c Cause) nobody() bool  { return c.blameless }

// of is the cause as it is for one branch.
func (c Cause) of(branch string) string {
	if len(c.breaking) > 0 && slices.Contains(c.breaking, branch) {
		return "the test fails with it"
	}
	return c.says
}

// findings are what the step answered that looks for the branch with which a test fails
// (branch.find_breaking). Older answers have no failsOn, but the first try is always the one without any
// branch.
type findings struct {
	looked   bool
	breaking []string
	failsOn  struct{ Name string }
	onTop    string
	tries    []struct {
		OK     bool
		Result string
	}
	whole bool
}

// readFindings reads the fields one by one, since a run keeps only the beginning of a long answer.
func readFindings(output string) findings {
	var f findings
	dec := json.NewDecoder(strings.NewReader(output))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return f
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return f
		}
		into := map[any]any{"breaking": &f.breaking, "failsOn": &f.failsOn, "onTop": &f.onTop, "tries": &f.tries}[name]
		if into == nil {
			into = new(json.RawMessage)
		}
		if dec.Decode(into) != nil {
			return f
		}
		f.looked = f.looked || name == "breaking"
	}
	f.whole = true
	return f
}

// known is true when the step looked for the branch.
func (f findings) known() bool { return f.looked }

// enough is false when more of the answer has to be read to know the cause.
func (f findings) enough() bool {
	return f.whole || len(f.breaking) > 0 || f.failsOn.Name != "" || f.onTop != ""
}

func (f findings) cause() Cause {
	none := func(says string) Cause { return Cause{says: says, blameless: true} }
	failed := func(result string) int {
		for i, t := range f.tries {
			if !t.OK && (t.Result == result || t.Result == "" && result == "failed") {
				return i
			}
		}
		return -1
	}
	switch {
	case !f.looked:
		return Cause{}
	case len(f.breaking) > 0:
		return Cause{says: "the test fails with another branch", breaking: f.breaking}
	case f.onTop != "":
		return none("the test failed over the news")
	case f.failsOn.Name != "":
		return none("a test fails on " + strings.TrimPrefix(f.failsOn.Name, "origin/") + " too")
	case failed("failed") == 0:
		return none("a test fails on main too")
	case failed("took too long") >= 0:
		return Cause{says: "a test took too long"}
	case failed("failed") > 0:
		return Cause{says: "the test fails with all of them together"}
	case len(f.tries) > 0:
		return none("the test failed, but not over a branch")
	}
	return Cause{}
}

// readCauses asks the runs of the tries that ended without bringing out what they had.
func (b *Book) readCauses(s Source) {
	for _, r := range b.releases {
		if domain.ReleaseOpen(r.Record()) && r.State() != domain.ReleaseAtWork || r.Tries() > 1 {
			b.readCause(s, r.prop("runId"))
		}
		for _, p := range r.all() {
			if p.Outcome() == domain.PartStopped {
				b.readCause(s, p.runID())
			}
		}
	}
}

func (b *Book) readCause(s Source, runID string) {
	run, ok := b.runs[b.Last(runID)]
	if _, done := b.causes[run.ID]; !ok || done || !domain.RunEnded(run) {
		return
	}
	steps := s.Run(run).Results
	at := slices.IndexFunc(steps, func(st page.StepResult) bool { return st.Status == "failed" || st.Status == "cancelled" })
	for at > 0 && (steps[at].Kind == "gate" || steps[at].Status == "pending") {
		at-- // somebody was asked, and the step before it knows about what
	}
	if at < 0 {
		at = slices.IndexFunc(steps, func(st page.StepResult) bool { return readFindings(st.Output).known() })
	}
	if at < 0 {
		return
	}
	found := readFindings(steps[at].Output)
	if saved, can := s.(page.StepOutputs); can && found.known() && !found.enough() {
		if all := readFindings(saved.StepOutput(run, at)); all.known() {
			found = all
		}
	}
	b.causes[run.ID] = found.cause()
}

func (b *Book) causeOf(runID string) Cause { return b.causes[b.Last(runID)] }

// Why says why a branch did not go along with a try, in a few words. Where the steps of the try know
// nothing about it, it is what the record says.
func (b *Book) Why(p Part) string {
	if c := b.causeOf(p.runID()); p.Outcome() == domain.PartStopped && c.known() {
		return c.of(p.branch())
	}
	return ofTry(p.Reason())
}

// ofTry is the reason of a try to stand behind its number: "failed at ...".
func ofTry(reason string) string {
	if rest, ok := strings.CutPrefix(reason, "The try "); ok {
		return rest
	}
	return reason
}

// NoBlame is true when it is known that a try ended through no fault of a branch.
func (b *Book) NoBlame(p Part) bool {
	return p.Outcome() == domain.PartStopped && b.causeOf(p.runID()).nobody()
}

// WhyWaits says why a release waits, or why it was given up.
func (b *Book) WhyWaits(r Release) string {
	if c := b.causeOf(r.prop("runId")); r.State() == domain.ReleaseWaits && c.known() {
		return c.words()
	}
	return r.Reason()
}

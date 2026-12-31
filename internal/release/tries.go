package release

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gitwork"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/tries"
)

// triesRead is the mark that all runs of before were read. After that only those of entries without a
// release are looked at, which is what is left when something could not be written.
const triesRead = "release-tries-v1"

// oldTries makes the releases and parts of runs that ended before anybody wrote them down. Each try gets
// its mark last, so one that was cut off is finished the next time, with the same IDs.
func (b *Book) oldTries(ctx context.Context) error {
	queues, err := b.queuesWithReleases(ctx)
	if err != nil || len(queues) == 0 {
		return err
	}
	entries, err := b.store.List(ctx, domain.Query{Kind: "queue_entry", IncludeArchived: true})
	if err != nil {
		return err
	}
	_, ever, err := b.done(ctx, triesRead)
	if err != nil {
		return err
	}
	runs, err := b.runsToRead(ctx, !ever, entries)
	if err != nil {
		return err
	}
	for _, q := range queues {
		tags, readable, err := b.tagsOf(ctx, q.StringProp("repoId"))
		if err != nil {
			return err
		}
		for _, t := range triesOf(q.ID, runs) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := b.oldTry(ctx, q, t, entries, tags, readable); err != nil {
				return err
			}
		}
	}
	return b.marked(ctx, triesRead, "The Tries of Old Releases", "1")
}

func (b *Book) runsToRead(ctx context.Context, all bool, entries []domain.Record) ([]domain.Record, error) {
	if all {
		return b.store.List(ctx, domain.Query{Kind: "run", IncludeArchived: true})
	}
	var runs []domain.Record
	seen := map[string]bool{"": true}
	for _, e := range entries {
		id := e.StringProp("runId")
		if e.StringProp("releaseId") != "" || seen[id] {
			continue
		}
		now, err := b.store.RunNow(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		before, err := b.store.RunAndBefore(ctx, now.ID)
		if err != nil {
			return nil, err
		}
		for _, run := range before {
			if !seen[run.ID] {
				seen[run.ID] = true
				runs = append(runs, run)
			}
		}
	}
	return runs, nil
}

// try is a run with those that it goes on from, the newest first.
type try struct{ runs []domain.Record }

func (t try) all() []domain.Record { return t.runs }
func (t try) last() domain.Record  { return t.runs[0] }
func (t try) first() string        { return t.runs[len(t.runs)-1].ID }
func (t try) began() time.Time     { return t.runs[len(t.runs)-1].CreatedAt }

// written is true when it stands on the run which release this was.
func (t try) written() bool {
	return slices.ContainsFunc(t.runs, func(r domain.Record) bool { return r.StringProp("releaseId") != "" })
}

// triesOf are the tries of a queue that are over, the oldest first.
func triesOf(queueID string, runs []domain.Record) []try {
	byID, next := map[string]domain.Record{}, map[string]bool{}
	for _, r := range runs {
		byID[r.ID] = r
	}
	for _, r := range runs {
		if from := r.StringProp("goesOnFrom"); from != "" {
			next[from] = true
		}
	}
	var out []try
	for _, r := range runs {
		values, _ := r.Props["values"].(map[string]any)
		if id, _ := values["queueId"].(string); id != queueID || next[r.ID] || !domain.RunEnded(r) {
			continue
		}
		var chain []domain.Record
		for seen := map[string]bool{}; r.ID != "" && !seen[r.ID]; r = byID[r.StringProp("goesOnFrom")] {
			seen[r.ID] = true
			chain = append(chain, r)
		}
		out = append(out, try{chain})
	}
	slices.SortFunc(out, func(a, b try) int { return a.began().Compare(b.began()) })
	return out
}

// did is what the steps of a run said. A step that was run twice has only its last answer, so what the
// entries say counts too.
type did struct {
	taken  struct{ EntryIDs, Titles, Branches, Commits []string }
	merged mergeAnswer
	number struct{ Tag string }
	pushed struct{ Tag, Commit, Program string }
	blamed struct{ Breaking []string }
}

type mergeAnswer struct {
	Base, Tag string
	Merged    []string
	Clashes   []struct {
		Branch, With, Why string
		Files             []string
	}
}

// answerOf is where the answer of a step belongs, or nil when it says nothing about a release.
func (d *did) answerOf(action, status string) any {
	switch action {
	case "queue.take":
		return &d.taken
	case "branch.merge_set":
		return &d.merged
	case "branch.next_tag":
		return &d.number
	case "branch.find_breaking":
		return &d.blamed
	case "branch.push":
		if status == "passed" {
			return &d.pushed
		}
	}
	return nil
}

// answerOfShell is the same for the steps prep and ship of a release that only runs commands.
func (d *did) answerOfShell(step, prep, ship string) any {
	switch step {
	case prep:
		return &d.merged
	case ship:
		return &d.pushed
	}
	return nil
}

// numberAsMerged is for a release that has its number from the merge and not from a step of its own.
func (d *did) numberAsMerged() { d.number.Tag = d.merged.Tag }

func (d did) base() string      { return d.merged.Base }
func (d did) tag() string       { return d.pushed.Tag }
func (d did) commit() string    { return d.pushed.Commit }
func (d did) program() string   { return d.pushed.Program }
func (d did) version() string   { return d.number.Tag }
func (d did) entries() []string { return d.taken.EntryIDs }

func (d did) branchOf(entryID string) (title, branch, commit string) {
	i, at := slices.Index(d.taken.EntryIDs, entryID), func(list []string, i int) string {
		if i < 0 || i >= len(list) {
			return ""
		}
		return list[i]
	}
	return at(d.taken.Titles, i), at(d.taken.Branches, i), at(d.taken.Commits, i)
}

func (d did) went(branch string) bool    { return slices.Contains(d.merged.Merged, branch) }
func (d did) toBlame(branch string) bool { return slices.Contains(d.blamed.Breaking, branch) }

func (d did) clash(branch string) (why string, left bool) {
	for _, c := range d.merged.Clashes {
		if c.Branch != branch {
			continue
		}
		switch {
		case c.With == "":
			return c.Why, true
		case len(c.Files) == 0:
			return "It clashes with " + c.With + ": " + c.Why, true
		}
		return "It clashes with " + c.With + " in " + strings.Join(c.Files, ", "), true
	}
	return "", false
}

func (b *Book) whatDid(ctx context.Context, run domain.Record) (d did, tries int, takes bool) {
	steps := pipeline.StepsOfRun(ctx, b.store, run)
	if !makesReleases(steps) {
		return d, 0, false
	}
	action := map[string]string{}
	for _, s := range steps {
		action[s.ID] = s.Action
	}
	prep, ship := shellRelease(steps)
	logs := pipeline.ParseStepLogs(run)
	for i, log := range logs {
		into := d.answerOf(action[log.ID], log.Status)
		if log.Status == "passed" && log.ID != "" {
			if shell := d.answerOfShell(log.ID, prep, ship); shell != nil {
				into = shell
			}
		}
		if into == nil {
			continue
		}
		if !pipeline.DecodeOutput(log.Output, into) { // the record keeps only the beginning
			pipeline.DecodeOutput(pipeline.ReadStepOutput(run.StringProp("artifactsDir"), i, log.ID, log.Name), into)
		}
	}
	if prep != "" {
		d.numberAsMerged()
	}
	return d, triesIn(steps, logs), true
}

// triesIn counts how many tries ran inside one run.
func triesIn(steps []pipeline.StepSpec, logs []pipeline.StepResult) int {
	try := make([]tries.Step, len(steps))
	for i, s := range steps {
		try[i] = tries.Step{ID: s.ID, Action: s.Action, Answers: s.Answers}
	}
	attempts := map[string]int{}
	for _, l := range logs {
		attempts[l.ID] = max(l.Attempts, len(l.History))
	}
	n, _ := tries.InRun(try, func(id string) int { return attempts[id] })
	return n
}

// chainNow is a run with those before and after a restart, the newest first. A run that was deleted has none.
func (b *Book) chainNow(ctx context.Context, runID string) ([]domain.Record, string, error) {
	run, err := b.store.RunNow(ctx, runID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return b.chain(ctx, run.ID)
}

// countRetries raises the tries of a release to what its runs made. A test that is run again takes
// nothing from the queue, so nobody counted it when it began.
func (b *Book) countRetries(ctx context.Context, rel domain.Record) error {
	parts, err := b.partsOf(ctx, rel, 0)
	if err != nil {
		return err
	}
	runs, _, err := b.chainNow(ctx, rel.StringProp("runId"))
	if err != nil || len(runs) == 0 {
		return err
	}
	var tally tries.Tally
	made := map[string]int{}
	add := func(runID string, try int) error {
		chain, first, err := b.chainNow(ctx, runID)
		if err != nil {
			return err
		}
		if _, counted := made[first]; !counted {
			for _, run := range chain {
				made[first] = max(made[first], triesIn(pipeline.StepsOfRun(ctx, b.store, run), pipeline.ParseStepLogs(run)))
			}
		}
		if first == "" {
			first = runID // it was deleted, and its parts still say that it was there
		}
		tally.Add(first, try)
		return nil
	}
	if err := add(runs[0].ID, 0); err != nil {
		return err
	}
	for _, p := range parts {
		if err := add(p.StringProp("runId"), max(1, p.IntProp("try"))); err != nil {
			return err
		}
	}
	total := tally.Total(func(chain string) int { return made[chain] })
	if total <= max(1, rel.IntProp("tries")) {
		return nil
	}
	if _, err = b.patch(ctx, rel, map[string]any{"tries": total}); err != nil {
		return err
	}
	// What this run brings out went along with its last try.
	failed := []error{}
	for _, p := range parts {
		out := p.StringProp("outcome") == domain.PartWentOut || p.StringProp("outcome") == domain.PartTaken
		if out && isIn(runs, p.StringProp("runId")) {
			_, err := b.patch(ctx, p, map[string]any{"try": total})
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

func (b *Book) oldTry(ctx context.Context, q domain.Record, t try, all []domain.Record, tags map[string]gitwork.Tag, readable bool) error {
	if t.written() {
		return nil
	}
	d, runTries, ok := b.whatDid(ctx, t.last())
	if !ok {
		return nil
	}
	had := map[string]domain.Record{} // as the entries are now; one can have gone on with a later run
	ids := d.entries()
	for _, e := range all {
		had[e.ID] = e
		if isIn(t.all(), e.StringProp("runId")) && !slices.Contains(ids, e.ID) {
			ids = append(slices.Clone(ids), e.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rel, known, err := b.ofChain(ctx, t.all())
	if err != nil {
		return err
	}
	tag := tags[d.tag()]
	out := d.tag() != "" && d.commit() != "" && (tag.Commit == d.commit() || !readable) // git knows it better than a run
	props := map[string]any{"runId": t.last().ID, "base": d.base()}
	if !known {
		there := false
		if out { // somebody can have made the release of that tag already
			if rel, there, err = b.ofTag(ctx, q.StringProp("repoId"), d.tag(), d.commit()); err != nil {
				return err
			}
		}
		if there {
			props["repoId"], props["queueId"] = q.StringProp("repoId"), q.ID
		} else if rel, err = b.nextFor(ctx, q, t.first(), t.began()); err != nil {
			return err
		}
		props["tries"] = rel.IntProp("tries") + max(1, runTries)
	}
	if d.version() != "" {
		for name, value := range (words{version: d.version()}).over(rel) {
			props[name] = value
		}
	}
	if rel, err = b.patch(ctx, rel, withoutEmpty(props)); err != nil {
		return err
	}
	why := endOf(t.last())
	for _, id := range ids {
		e, there := had[id]
		title, branch, commit := d.branchOf(id)
		if !there {
			e = domain.Record{Kind: "queue_entry", ID: id, Props: map[string]any{"title": title}}
		}
		if branch == "" {
			branch, commit = e.StringProp("branch"), e.StringProp("readyCommit")
		}
		here := isIn(t.all(), e.StringProp("runId"))
		more := map[string]any{"branch": branch, "commit": commit, "runId": t.last().ID, "createdAt": t.began()}
		if !there {
			more["entryId"] = nil
		}
		clash, left := d.clash(branch)
		switch {
		case left:
			more["outcome"], more["reason"] = domain.PartLeftOut, clash
		case out && (d.went(branch) || here && e.StringProp("state") == domain.EntryDone):
			more["outcome"] = domain.PartWentOut
		case d.toBlame(branch):
			more["outcome"], more["reason"] = domain.PartWentBack, "The test fails with it"
		case here && e.StringProp("state") == domain.EntryGivenBack:
			more["outcome"], more["reason"] = domain.PartWentBack, firstLine(e.StringProp("reason"))
		default:
			more["outcome"], more["reason"] = domain.PartStopped, why
		}
		if runTries > 1 && (more["outcome"] == domain.PartWentBack || more["outcome"] == domain.PartLeftOut) {
			more["try"] = max(1, rel.IntProp("tries")-runTries+1)
		}
		if err := b.takePart(ctx, rel, t.first(), e, more); err != nil {
			return err
		}
		if more["outcome"] == domain.PartWentOut { // it says more than the one made from the merge
			if err := b.dropMerged(ctx, rel.ID, branch, commit); err != nil {
				return err
			}
		}
	}
	if out {
		at := tag.Date
		if at.IsZero() {
			at = t.last().UpdatedAt
		}
		if err := b.isOut(ctx, rel, d.tag(), d.commit(), tag.Title, at); err != nil {
			return err
		}
	} else if domain.ReleaseOpen(rel) {
		if _, err := b.patch(ctx, rel, map[string]any{"state": domain.ReleaseWaits, "reason": why}); err != nil {
			return err
		}
	}
	for _, run := range slices.Backward(t.all()) { // the mark that this try is written down
		if err := b.link(ctx, run.Ref(), rel.ID); err != nil {
			return err
		}
	}
	return nil
}

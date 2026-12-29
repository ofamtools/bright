package release

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gitwork"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

const (
	lookAtLeast = time.Minute            // also when nothing was heard
	gather      = 200 * time.Millisecond // changes that come close together count as one
)

// Start takes over the old releases, and then looks after each run that makes one. It does so in the
// background. active says which runs the engine is busy with.
func (b *Book) Start(active func() ([]string, error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ctx, quit := context.WithCancel(store.Automatic(context.Background()))
	b.quit, b.ended = quit, make(chan struct{})
	b.turn <- struct{}{} // nothing new is written before the old ones are in their order
	go b.follow(ctx, active, b.ended)
}

// Stop returns when the piece that is at work is done. The next start goes on from there.
func (b *Book) Stop() {
	b.mu.Lock()
	quit, ended := b.quit, b.ended
	b.mu.Unlock()
	if quit != nil {
		quit()
		<-ended
	}
}

func (b *Book) follow(ctx context.Context, active func() ([]string, error), ended chan struct{}) {
	defer close(ended)
	defer b.store.Subscribe(func(ev domain.Event) {
		if ev.Ref.Kind == "run" {
			select {
			case b.wake <- struct{}{}:
			default:
			}
		}
	})()
	said := ""
	say := func(what string, err error) {
		if err == nil || ctx.Err() != nil || err.Error() == said {
			return
		}
		said = err.Error()
		b.tell(ctx, "", what, err)
	}
	if on := b.on(ctx); !on {
		<-b.turn
	} else { // Start took the turn for the tries. What follows takes it for itself, piece by piece
		err := unbroken(ctx, b.oldTries)
		<-b.turn
		say("the tries of before", err)
		say("the old releases", b.oldVersions(ctx, false))
		say("which version runs", b.holding(ctx, b.runsHere))
	}
	for {
		if b.on(ctx) {
			say("how a try ended", b.holding(ctx, func(ctx context.Context) error { return b.settle(ctx, active) }))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(lookAtLeast):
			continue
		case <-b.wake:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(gather):
		}
	}
}

// settle closes the tries whose run is over. A run that passed can have brought nothing out, so its word
// does not count: only the push makes a release be out.
func (b *Book) settle(ctx context.Context, active func() ([]string, error)) error {
	atWork, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true, Filters: map[string]string{"state": domain.ReleaseAtWork}})
	if err != nil || len(atWork) == 0 {
		return err
	}
	var followed []string
	knows := false
	if active != nil {
		followed, err = active()
		knows = err == nil
	}
	var failed []error
	for _, rel := range atWork {
		run, err := b.store.RunNow(ctx, rel.StringProp("runId"))
		if errors.Is(err, store.ErrNotFound) {
			continue // set by hand, or the run was deleted: nobody can say how it is
		}
		if err != nil {
			failed = append(failed, err)
			continue
		}
		lost := knows && domain.RunLeftBehind(run, slices.Contains(followed, run.ID), time.Now())
		if !lost && (!domain.RunEnded(run) || run.StringProp("goesOnAs") != "") { // the one that goes on has no record yet
			continue
		}
		why := endOf(run)
		if lost {
			why = "Bright stopped during the try, and nothing went on with it"
		}
		failed = append(failed, b.tryOver(ctx, rel, why))
	}
	return errors.Join(failed...)
}

// tryOver ends a try. The release is out, or waits for the next try with the number that it has.
func (b *Book) tryOver(ctx context.Context, rel domain.Record, why string) error {
	rel, err := b.askGit(ctx, rel)
	if err != nil {
		return err
	}
	if rel.StringProp("state") != domain.ReleaseOut {
		if rel, err = b.patch(ctx, rel, map[string]any{"state": domain.ReleaseWaits, "reason": why}); err != nil {
			return err
		}
	}
	if err := b.settleParts(ctx, rel, func(domain.Record) (string, string) { return domain.PartStopped, why }); err != nil {
		return err
	}
	_, err = b.syncRunTries(ctx, rel, rel.StringProp("runId"))
	return err
}

// endOf says how a run ended that brought nothing out. It names the step, and leaves out what the step
// said: that can be the text of an agent.
func endOf(run domain.Record) string {
	at := ""
	for _, log := range pipeline.ParseStepLogs(run) {
		if log.Status == "failed" || log.Status == "cancelled" {
			at = fmt.Sprintf(" at %q", log.Name)
			break
		}
	}
	switch run.StringProp("status") {
	case "passed":
		return "The try ended, and nothing went out"
	case "failed":
		return "The try failed" + at
	}
	return "The try was stopped" + at
}

// askGit makes a release be out when its tag is there at the commit that was to be pushed, for example
// because Bright ended right after the push.
func (b *Book) askGit(ctx context.Context, rel domain.Record) (domain.Record, error) {
	tag, commit := rel.StringProp("tag"), rel.StringProp("commit")
	if !domain.ReleaseOpen(rel) || tag == "" || commit == "" {
		return rel, nil
	}
	git, err := b.gitOf(ctx, rel.StringProp("repoId"))
	if err != nil || git == nil || !wasToPush(rel, git.TagAt(ctx, tag)) {
		return rel, err
	}
	if err := b.isOut(ctx, rel, tag, commit, "", time.Now()); err != nil {
		return rel, err
	}
	return b.release(ctx, rel.ID)
}

// gitOf is the git of a repo, or nil when its folder is not here.
func (b *Book) gitOf(ctx context.Context, repoID string) (*gitwork.Repo, error) {
	if repoID == "" {
		return nil, nil
	}
	repo, err := b.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID})
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	dir := domain.ResolveCwd(cmp.Or(repo.StringProp("path"), "/dev/null"))
	if info, serr := os.Stat(dir); err != nil || serr != nil || !info.IsDir() {
		return nil, err
	}
	return gitwork.In(dir, ""), nil
}

// queuesWithReleases are the queues of a repo whose pipeline gives out versions.
func (b *Book) queuesWithReleases(ctx context.Context) ([]domain.Record, error) {
	queues, err := b.store.List(ctx, domain.Query{Kind: "queue", IncludeArchived: true})
	return slices.DeleteFunc(queues, func(q domain.Record) bool {
		if q.StringProp("repoId") == "" || q.StringProp("runPipelineId") == "" {
			return true
		}
		return !makesReleases(pipeline.StepsOfRun(ctx, b.store, domain.Record{Kind: "run", Props: map[string]any{"pipelineId": q.StringProp("runPipelineId")}}))
	}), err
}

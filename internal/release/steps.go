package release

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// Took opens the release for what a run took from a queue, or goes on with the one that waits.
func (b *Book) Took(ctx context.Context, queueID, runID string, entryIDs []string) {
	if len(entryIDs) == 0 {
		return // a run that finds nothing makes no release, and is no try
	}
	b.note(ctx, runID, "what was taken", func(ctx context.Context) error {
		_, _, err := b.took(ctx, queueID, runID, entryIDs)
		return err
	})
}

func (b *Book) took(ctx context.Context, queueID, runID string, entryIDs []string) (rel domain.Record, ok bool, err error) {
	runs, first, err := b.chain(ctx, runID)
	if err != nil || len(runs) == 0 {
		return rel, false, err
	}
	steps := pipeline.StepsOfRun(ctx, b.store, runs[0])
	q, err := b.store.Get(ctx, domain.Ref{Kind: "queue", ID: queueID})
	_, ship := shellRelease(steps)
	if err != nil || q.StringProp("repoId") == "" || !makesReleases(steps) || ship != "" && q.StringProp("runPipelineId") != runs[0].StringProp("pipelineId") {
		return rel, false, err
	}
	rel, known, err := b.ofChain(ctx, runs)
	if err != nil {
		return rel, false, err
	}
	if !known {
		if rel, err = b.nextFor(ctx, q, first, time.Time{}); err != nil {
			return rel, false, err
		}
	}
	// A new run is a new try; so is the same run looping back to take again before anything went out.
	// A run with goesOnFrom (different ID in the same chain) continues the same try after a restart.
	inRunRetry := known && rel.StringProp("state") != domain.ReleaseOut && runs[0].ID == rel.StringProp("runId")
	newTry := !known || inRunRetry
	if inRunRetry {
		if err := b.settleBeforeRetry(ctx, rel); err != nil {
			return rel, false, err
		}
	}
	props := map[string]any{"runId": runs[0].ID, "state": domain.ReleaseAtWork, "reason": nil}
	if newTry {
		props["tries"] = rel.IntProp("tries") + 1
	}
	if rel.StringProp("state") == domain.ReleaseOut {
		delete(props, "state") // it pushed, a restart cut it off, and it begins again: that brings nothing back
	}
	if rel, err = b.patch(ctx, rel, props); err != nil {
		return rel, false, err
	}
	var taken []domain.Record
	for _, id := range entryIDs {
		e, err := b.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id})
		if err != nil {
			return rel, false, err
		}
		taken = append(taken, e)
		if err := b.takePart(ctx, rel, first, e, map[string]any{"outcome": domain.PartTaken, "reason": nil, "runId": runs[0].ID}); err != nil {
			return rel, false, err
		}
	}
	if rel, err = b.patch(ctx, rel, repairOf(taken)); err != nil {
		return rel, false, err
	}
	if ship != "" && len(taken) == 1 && rel.StringProp("state") != domain.ReleaseOut {
		if rel, err = b.patch(ctx, rel, words{summary: taken[0].Title()}.over(rel)); err != nil {
			return rel, false, err
		}
		if runs[0].StringProp("worktreeId") == "" && runs[0].StringProp("worktreePath") == "" && runs[0].StringProp("branch") == "" {
			if _, err = b.patch(ctx, runs[0], map[string]any{"branch": taken[0].StringProp("branch")}); err != nil {
				return rel, false, err
			}
		}
	}
	return rel, true, b.link(ctx, runs[0].Ref(), rel.ID)
}

// repairOf is what a release repairs: of what it takes, the repair that was tried most often. Nothing
// is said when nothing in it is a repair, also when an earlier try had one.
func repairOf(taken []domain.Record) map[string]any {
	props := map[string]any{"repairOf": nil, "repairRoot": nil, "repairAttempt": nil, "repairAlertId": nil}
	most := 0
	for _, e := range taken {
		if e.StringProp("repairOf") == "" || e.IntProp("repairAttempt") <= most {
			continue
		}
		most = e.IntProp("repairAttempt")
		for name := range props {
			props[name] = e.Props[name]
		}
	}
	return props
}

// settleBeforeRetry closes any still-taken parts of the current try before an in-run retry starts the next try.
func (b *Book) settleBeforeRetry(ctx context.Context, rel domain.Record) error {
	parts, err := b.partsOf(ctx, rel, rel.IntProp("tries"))
	if err != nil {
		return err
	}
	why := "The try began again"
	switch {
	case slices.ContainsFunc(parts, func(p domain.Record) bool { return p.StringProp("outcome") == domain.PartWentBack }):
		why = "Tried again after sending a branch back"
	case slices.ContainsFunc(parts, func(p domain.Record) bool { return p.StringProp("outcome") == domain.PartLeftOut }):
		why = "Tried again after a clash"
	}
	return b.settleParts(ctx, rel, func(domain.Record) (string, string) { return domain.PartStopped, why })
}

// nextFor is the release of a queue that is not out yet, or a new one. A queue has only one of them.
func (b *Book) nextFor(ctx context.Context, q domain.Record, firstRun string, at time.Time) (domain.Record, error) {
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true, Filters: map[string]string{"queueId": q.ID}})
	if err != nil {
		return domain.Record{}, err
	}
	if i := slices.IndexFunc(all, domain.ReleaseOpen); i >= 0 {
		return all[i], nil
	}
	props := words{}.wrote()
	props["state"], props["queueId"], props["repoId"], props["madeBy"], props["tries"] = domain.ReleasePlanned, q.ID, q.StringProp("repoId"), "queue", 0
	return b.make(ctx, kindRelease, idOf(kindRelease, firstRun), props, at)
}

// make makes a record, or gives the one that is there. at is when it really was, for an old one.
func (b *Book) make(ctx context.Context, kind, id string, props map[string]any, at time.Time) (domain.Record, error) {
	ref := domain.Ref{Kind: kind, ID: id}
	rec, err := b.store.Get(ctx, ref)
	if errors.Is(err, store.ErrNotFound) {
		if rec, err = b.store.Create(ctx, kind, id, withoutEmpty(props)); err != nil {
			if there, gerr := b.store.Get(ctx, ref); gerr == nil {
				rec, err = there, nil // another program was faster
			}
		}
	}
	if err != nil || at.IsZero() || rec.CreatedAt.Equal(at) {
		return rec, err
	}
	return b.patch(ctx, rec, map[string]any{"createdAt": at, "updatedAt": at})
}

func withoutEmpty(props map[string]any) map[string]any {
	out := map[string]any{}
	for name, value := range props {
		if value != nil && value != "" {
			out[name] = value
		}
	}
	return out
}

// takePart writes down that a try has an entry. What it links to is known now, and can be gone later.
func (b *Book) takePart(ctx context.Context, rel domain.Record, firstRun string, e domain.Record, more map[string]any) error {
	props := map[string]any{
		"title": e.Title(), "releaseId": rel.ID, "try": max(1, rel.IntProp("tries")), "entryId": e.ID,
		"branch": e.StringProp("branch"), "commit": cmp.Or(e.StringProp("readyCommit"), e.StringProp("commit")),
	}
	for _, name := range []string{"taskId", "laneId", "paneId"} {
		if id := e.StringProp(name); b.exists(ctx, strings.TrimSuffix(name, "Id"), id) {
			props[name] = id
		}
	}
	wt, err := b.worktreeOf(ctx, e.StringProp("path"), e.StringProp("branch"))
	if err != nil {
		return err
	}
	props["worktreeId"] = wt
	at, _ := more["createdAt"].(time.Time)
	if at.IsZero() { // of old ones linkParts takes care
		if err := b.linkNew(ctx, props); err != nil {
			return err
		}
	}
	for name, value := range more {
		props[name] = value
	}
	delete(props, "createdAt")
	tryNum, _ := props["try"].(int)
	if tryNum < 1 {
		tryNum = max(1, rel.IntProp("tries"))
	}
	partID := b.partID(ctx, firstRun, e.ID, tryNum)
	part, err := b.make(ctx, kindPart, partID, props, at)
	if err != nil {
		return err
	}
	if at.IsZero() { // it can be there from before a restart
		if rel.StringProp("state") == domain.ReleaseOut || part.StringProp("outcome") == domain.PartWentOut {
			more = map[string]any{"runId": more["runId"]} // what became of it is known already
		}
		if _, err = b.patch(ctx, part, more); err != nil {
			return err
		}
	}
	return b.link(ctx, e.Ref(), rel.ID)
}

// partID keeps try-1 IDs stable and gives in-run retries distinct IDs so earlier try parts are preserved.
func (b *Book) partID(ctx context.Context, firstRun, entryID string, tryNum int) string {
	legacy := idOf(kindPart, firstRun, entryID)
	if tryNum <= 1 {
		return legacy
	}
	if rec, err := b.store.Get(ctx, domain.Ref{Kind: kindPart, ID: legacy}); err == nil && rec.IntProp("try") == tryNum {
		return legacy
	}
	return idOf(kindPart, firstRun, strconv.Itoa(tryNum), entryID)
}

func (b *Book) exists(ctx context.Context, kind, id string) bool {
	if id == "" {
		return false
	}
	_, err := b.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
	return err == nil
}

// worktreeOf is the worktree with a folder, if it still has the branch.
func (b *Book) worktreeOf(ctx context.Context, path, branch string) (string, error) {
	if path == "" {
		return "", nil
	}
	all, err := b.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: true, Filters: map[string]string{"path": path}})
	i := slices.IndexFunc(all, func(wt domain.Record) bool { return wt.StringProp("branch") == branch })
	if err != nil || i < 0 {
		return "", err
	}
	return all[i].ID, nil
}

// at finds the release of a run. When nobody wrote down what the run took, for example because an older
// Mabuchii did it, that is done now.
func (b *Book) at(ctx context.Context, runID string) (rel domain.Record, ok bool, err error) {
	runs, _, err := b.chain(ctx, runID)
	if err != nil || len(runs) == 0 {
		return rel, false, err
	}
	if rel, ok, err = b.ofChain(ctx, runs); err != nil || ok {
		return rel, ok, err
	}
	entries, err := b.store.List(ctx, domain.Query{Kind: "queue_entry", IncludeArchived: true, Filters: map[string]string{"state": domain.EntryTaken}})
	if err != nil {
		return rel, false, err
	}
	var ids []string
	queueID := ""
	for _, e := range entries {
		if isIn(runs, e.StringProp("runId")) {
			ids, queueID = append(ids, e.ID), e.StringProp("queueId")
		}
	}
	if len(ids) == 0 {
		return rel, false, nil
	}
	return b.took(ctx, queueID, runID, ids)
}

// Merged says with which commit of main a try began, and which branches could not go along. leftOut has
// the reason for each of them.
func (b *Book) Merged(ctx context.Context, runID, base string, leftOut map[string]string) {
	b.note(ctx, runID, "what was merged", func(ctx context.Context) error {
		rel, ok, err := b.at(ctx, runID)
		if err != nil || !ok {
			return err
		}
		if rel.StringProp("state") != domain.ReleaseOut {
			if rel, err = b.patch(ctx, rel, map[string]any{"base": base}); err != nil {
				return err
			}
		}
		return b.settleParts(ctx, rel, func(p domain.Record) (string, string) {
			if why, left := leftOut[p.StringProp("branch")]; left {
				return domain.PartLeftOut, why
			}
			return "", ""
		})
	})
}

// settleParts says what became of the parts of the last try of which nobody said it yet.
func (b *Book) settleParts(ctx context.Context, rel domain.Record, say func(domain.Record) (outcome, reason string)) error {
	parts, err := b.partsOf(ctx, rel, rel.IntProp("tries"))
	if err != nil {
		return err
	}
	var failed []error
	var wentOut []domain.Record
	for _, p := range parts {
		if p.StringProp("outcome") != domain.PartTaken {
			continue
		}
		if outcome, reason := say(p); outcome != "" {
			updated, err := b.patch(ctx, p, map[string]any{"outcome": outcome, "reason": reason})
			failed = append(failed, err)
			if err == nil && outcome == domain.PartWentOut {
				wentOut = append(wentOut, updated)
			}
		}
	}
	if len(wentOut) > 0 && rel.StringProp("state") == domain.ReleaseOut {
		failed = append(failed, CompleteAgentTasksForRelease(ctx, b.store, rel, wentOut, time.Now()))
		failed = append(failed, b.finishShippedParts(ctx, rel, wentOut))
	}
	return errors.Join(failed...)
}

// Left says that entries left the try that had them, and why. An entry that no try has is not touched.
func (b *Book) Left(ctx context.Context, runID string, entryIDs []string, outcome, reason string) {
	b.note(ctx, runID, "what did not go along", func(ctx context.Context) error {
		if _, _, err := b.at(ctx, runID); err != nil {
			return err
		}
		var failed []error
		for _, id := range entryIDs {
			parts, err := b.store.List(ctx, domain.Query{Kind: kindPart, IncludeArchived: true, Filters: map[string]string{"entryId": id}})
			failed = append(failed, err)
			for _, p := range parts {
				was := p.StringProp("outcome")
				if was != domain.PartTaken && (was != domain.PartLeftOut || outcome != domain.PartWentBack) {
					continue
				}
				rel, err := b.release(ctx, p.StringProp("releaseId"))
				if err != nil || rel.StringProp("state") == domain.ReleaseOut || p.IntProp("try") != rel.IntProp("tries") {
					continue // an earlier try is over
				}
				_, err = b.patch(ctx, p, map[string]any{"outcome": outcome, "reason": firstLine(reason)})
				failed = append(failed, err)
			}
		}
		return errors.Join(failed...)
	})
}

// Numbered says which version it is to be. It can still change.
func (b *Book) Numbered(ctx context.Context, runID, tag string) {
	b.note(ctx, runID, "its number", func(ctx context.Context) error {
		rel, ok, err := b.at(ctx, runID)
		if err != nil || !ok || rel.StringProp("state") == domain.ReleaseOut {
			return err
		}
		_, err = b.patch(ctx, rel, words{version: tag}.over(rel))
		return err
	})
}

// Pushing says what is about to be pushed. The release is not out by that: if Mabuchii ends in the
// middle, git says later whether it is.
func (b *Book) Pushing(ctx context.Context, runID, tag, commit string) {
	b.note(ctx, runID, "what is to be pushed", func(ctx context.Context) error {
		rel, ok, err := b.at(ctx, runID)
		if err != nil || !ok || tag == "" || rel.StringProp("state") == domain.ReleaseOut {
			return err
		}
		props := words{version: tag}.over(rel)
		props["tag"], props["commit"] = tag, commit
		_, err = b.patch(ctx, rel, props)
		return err
	})
}

// Pushed says that main and the tag are pushed. Only that makes a release be out. repoID counts for a
// push that belongs to no run.
func (b *Book) Pushed(ctx context.Context, runID, repoID, tag, commit, message string) {
	if tag == "" {
		return
	}
	b.note(ctx, runID, "that it is out", func(ctx context.Context) error {
		rel, ok, err := b.at(ctx, runID)
		if err != nil {
			return err
		}
		if !ok {
			queues, err := b.queuesWithReleases(ctx)
			if err != nil || !slices.ContainsFunc(queues, func(q domain.Record) bool { return repoID != "" && q.StringProp("repoId") == repoID }) {
				return err
			}
			_, err = b.takeTag(ctx, repoID, tag, commit, message, "by_hand", time.Now())
			return err
		}
		return b.isOut(ctx, rel, tag, commit, message, time.Now())
	})
}

func (b *Book) isOut(ctx context.Context, rel domain.Record, tag, commit, message string, at time.Time) error {
	props := words{version: tag, summary: aboutIn(message, tag)}.over(rel)
	props["state"], props["reason"], props["tag"], props["commit"] = domain.ReleaseOut, nil, tag, commit
	if rel.StringProp("releasedAt") == "" {
		props["releasedAt"] = stamp(at)
	}
	rel, err := b.patch(ctx, rel, props)
	if err != nil {
		return err
	}
	// What the push took along was marked on the entries right before it.
	if err := b.settleParts(ctx, rel, func(p domain.Record) (string, string) {
		e, err := b.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: p.StringProp("entryId")})
		if err == nil && (e.StringProp("sendingAt") != "" || e.StringProp("state") == domain.EntryDone) {
			return domain.PartWentOut, ""
		}
		return "", ""
	}); err != nil {
		return err
	}
	if parts, perr := b.partsOf(ctx, rel, rel.IntProp("tries")); perr == nil {
		var outParts []domain.Record
		for _, p := range parts {
			if p.StringProp("outcome") == domain.PartWentOut {
				outParts = append(outParts, p)
			}
		}
		if len(outParts) > 0 {
			_ = CompleteAgentTasksForRelease(ctx, b.store, rel, outParts, at)
			_ = b.finishShippedParts(ctx, rel, outParts)
		}
	}
	return b.countRetries(ctx, rel)
}

// Done says which entries are in. They went out only when the release did. Else main had them before.
func (b *Book) Done(ctx context.Context, runID string, entryIDs []string) {
	b.note(ctx, runID, "what went out", func(ctx context.Context) error {
		rel, ok, err := b.at(ctx, runID)
		if err != nil || !ok {
			return err
		}
		if rel, err = b.askGit(ctx, rel); err != nil {
			return err
		}
		// The shipping command calls queue.done before it returns the pushed commit.
		// A queue.done during preparation still means main already had this branch.
		if rel.StringProp("state") != domain.ReleaseOut {
			run, err := b.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
			if err != nil {
				return err
			}
			_, ship := shellRelease(pipeline.StepsOfRun(ctx, b.store, run))
			if ship != "" && slices.ContainsFunc(pipeline.ParseStepLogs(run), func(log pipeline.StepResult) bool { return log.ID == ship && log.Status == "running" }) {
				return nil
			}
		}
		outcome, reason := domain.PartWentOut, ""
		if rel.StringProp("state") != domain.ReleaseOut {
			outcome, reason = domain.PartLeftOut, "Main had all of it already"
		}
		return b.settleParts(ctx, rel, func(p domain.Record) (string, string) {
			if slices.Contains(entryIDs, p.StringProp("entryId")) {
				return outcome, reason
			}
			return "", ""
		})
	})
	if b != nil && b.store != nil && len(entryIDs) > 0 && !b.HasRelease(ctx, runID) {
		var entries []domain.Record
		for _, id := range entryIDs {
			if e, gerr := b.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id}); gerr == nil {
				entries = append(entries, e)
			}
		}
		_ = CompleteAgentTasksForEntries(ctx, b.store, "", "", entries, domain.Ref{}, time.Now())
		_ = b.finishShippedEntries(ctx, "", entries)
	}
}

// Installed says that the program of a release is in its place on this machine.
func (b *Book) Installed(ctx context.Context, runID, program string) {
	if runID == "" {
		return
	}
	b.note(ctx, runID, "that it is installed", func(ctx context.Context) error {
		rel, ok, err := b.behind(ctx, runID)
		if err != nil || !ok {
			return err
		}
		sum, err := checksum(program)
		if err != nil {
			return err
		}
		_, err = b.patch(ctx, rel, map[string]any{"program": program, "checksum": sum, "installedAt": stamp(time.Now())})
		return err
	})
}

// behind is the release for which a run works: its own, that of a run which started it, or the one whose
// version it was started with.
func (b *Book) behind(ctx context.Context, runID string) (domain.Record, bool, error) {
	version := ""
	for id, n := runID, 0; id != "" && n < 5; n++ {
		runs, _, err := b.chain(ctx, id)
		if err != nil || len(runs) == 0 {
			break
		}
		if rel, ok, err := b.ofChain(ctx, runs); err != nil || ok {
			return rel, ok, err
		}
		values, _ := runs[0].Props["values"].(map[string]any)
		version = cmp.Or(version, versionIn(values))
		id = runs[len(runs)-1].StringProp("startedByRunId")
	}
	if version == "" {
		return domain.Record{}, false, nil
	}
	all, err := b.store.List(ctx, domain.Query{Kind: kindRelease, IncludeArchived: true, Filters: map[string]string{"tag": version}})
	if err != nil || len(all) != 1 { // two repos can have the same version
		return domain.Record{}, false, err
	}
	return all[0], true, nil
}

// versionIn is the only value that looks like a version.
func versionIn(values map[string]any) string {
	found := ""
	for _, v := range values {
		if text, _ := v.(string); isVersion.MatchString(text) {
			if found != "" && found != text {
				return ""
			}
			found = text
		}
	}
	return found
}

func checksum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("the checksum of %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

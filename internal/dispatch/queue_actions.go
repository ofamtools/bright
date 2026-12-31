package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue"
	"ofam.dev/mabuchii/internal/release"
	"ofam.dev/mabuchii/internal/workqueue"
)

// dispatchQueue gathers entries and starts a pipeline with them.
func (d *Dispatcher) dispatchQueue(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	id := strArg(args, "id")
	switch actionID {
	case "queue.add":
		return d.queueAdd(ctx, actionID, args)
	case "queue.take":
		runID := runArg(args)
		if runID == "" {
			return Result{}, errors.New("say for which run with runId")
		}
		got, err := queue.Take(ctx, d.store, id, runID, d.BranchHead)
		if err == nil {
			d.book.Took(ctx, id, runID, got.EntryIDs)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Took %d", len(got.EntryIDs)), Done: got}, err
	case "queue.use_commit":
		return d.queueUseCommit(ctx, actionID, id, strArg(args, "commit"))
	case "queue.hold":
		on := boolArg(args, "on", true)
		return Result{ActionID: actionID, Message: map[bool]string{true: "Held. Nothing starts until you let it go on", false: "It goes on"}[on]}, queue.Hold(ctx, d.store, id, on)
	case "queue.start":
		if q, gerr := d.store.Get(ctx, domain.Ref{Kind: "queue", ID: id}); gerr == nil && workqueue.IsTagWorkQueue(q) {
			sum, err := d.workQueueRunner().TickWorkQueues(ctx, time.Now().UTC(), id, true)
			if err != nil {
				return Result{}, err
			}
			msg := fmt.Sprintf("Checked %s: pulled %d item(s)", q.Title(), sum.Pulled)
			if len(sum.Outcomes) > 0 && sum.Outcomes[0].Status != "" {
				msg = fmt.Sprintf("%s: %s", q.Title(), sum.Outcomes[0].Status)
			}
			return Result{ActionID: actionID, Message: msg, Done: sum}, nil
		}
		return Result{ActionID: actionID, Message: "It starts as soon as nothing of this queue is at work" + d.queueNote(ctx, id)}, queue.StartNow(ctx, d.store, id)
	case "queue.tick_work":
		sum, err := d.workQueueRunner().TickWorkQueues(ctx, time.Now().UTC(), id, boolArg(args, "force", false))
		if err != nil {
			return Result{}, err
		}
		msg := fmt.Sprintf("Checked %d work queue(s): pulled %d item(s), spawned %d agent(s)", sum.Checked, sum.Pulled, sum.Spawned)
		if len(sum.Outcomes) == 1 && sum.Outcomes[0].Status != "" {
			msg = fmt.Sprintf("%s: %s", sum.Outcomes[0].Title, sum.Outcomes[0].Status)
		}
		return Result{ActionID: actionID, Message: msg, Done: sum}, nil
	case "queue.check_stalled":
		sum, err := d.workQueueRunner().CheckStalledQueues(ctx, time.Now().UTC(), id, boolArg(args, "force", false))
		if err != nil {
			return Result{}, err
		}
		msg := fmt.Sprintf("Checked %d queue(s): spawned %d drain agent(s)", sum.Checked, sum.Spawned)
		if len(sum.Outcomes) == 1 && sum.Outcomes[0].Status != "" {
			msg = fmt.Sprintf("%s: %s", sum.Outcomes[0].Title, sum.Outcomes[0].Status)
		}
		return Result{ActionID: actionID, Message: msg, Done: sum}, nil
	case "queue.close":
		return Result{ActionID: actionID, Message: "Closed"}, queue.Close(ctx, d.store, id)
	}
	return d.queueLeave(ctx, actionID, args)
}

func (d *Dispatcher) workQueueRunner() *workqueue.Runner {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.workQueues == nil {
		d.workQueues = workqueue.NewRunner(d.store, d.mux, func(ctx context.Context, args map[string]any) (domain.Record, error) {
			res, err := d.Execute(ctx, "pane.spawn", args)
			if err != nil {
				return domain.Record{}, err
			}
			if rec, ok := res.Done.(domain.Record); ok {
				return rec, nil
			}
			if rec, ok := res.Data.(domain.Record); ok {
				return rec, nil
			}
			return domain.Record{}, nil
		})
	}
	return d.workQueues
}

func (d *Dispatcher) queueNote(ctx context.Context, id string) string {
	if q, err := d.store.Get(ctx, domain.Ref{Kind: "queue", ID: id}); err == nil && q.BoolProp("held") {
		return ", and when it is not held any more"
	}
	return ""
}

func runArg(args map[string]any) string {
	return cmp.Or(strArg(args, "runId"), domain.Env("RUN_ID"))
}

// queueLeave gives back, puts back or finishes one entry, or those with some branches.
func (d *Dispatcher) queueLeave(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	reason := strArg(args, "reason")
	tries, err := queue.ParseTries(args["tries"])
	if err != nil {
		return Result{}, err
	}
	ids, branches, runID := []string{strArg(args, "id")}, branchNames(args["branches"]), runArg(args)
	if ids[0] == "" {
		if _, given := args["branches"]; !given && runID == "" {
			return Result{}, errors.New("say which entry with id, or which branches of a run with branches and runId")
		}
		if len(branches) > 0 && runID == "" {
			return Result{}, errors.New("say which run took these branches with runId")
		}
		if ids, err = queue.OfRun(ctx, d.store, runID, branches); err != nil {
			return Result{}, err
		}
	}
	// Only a person who names one entry and nothing else tries it again. A step of a run puts back.
	alone := runID == "" && len(branches) == 0 && reason == ""
	var failed []error
	var left []string
	word := map[string]string{"queue.give_back": "Given back", "queue.done": "In", "queue.put_back": "Put back for the next run"}[actionID]
	for _, id := range ids {
		retried := false
		switch actionID {
		case "queue.give_back":
			if e, gerr := d.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id}); gerr == nil && e.StringProp("state") == domain.EntryTaken && e.StringProp("runId") != runID {
				word = "Given back. The run that has it begins again without it before anything goes out"
			}
			err = queue.GiveBack(ctx, d.store, id, reason, tries...)
		case "queue.done":
			err = queue.WentOut(ctx, d.store, runID, id)
		default:
			if e, gerr := d.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id}); alone && gerr == nil && e.StringProp("state") == domain.EntryWaitsForYou {
				_, err = queue.RetryEntry(ctx, d.store, id, d.BranchHead)
				word, retried = "Retried in the queue", true
			} else {
				err = queue.PutBack(ctx, d.store, id, reason)
			}
		}
		if err == nil && !retried {
			left = append(left, id)
		}
		failed = append(failed, err) // one must not keep the others from it
	}
	switch actionID {
	case "queue.give_back":
		d.book.Left(ctx, runID, left, domain.PartWentBack, reason)
	case "queue.put_back":
		d.book.Left(ctx, runID, left, domain.PartLeftOut, reason)
	default:
		d.book.Done(ctx, runID, left)
		if len(left) > 0 && !d.book.HasRelease(ctx, runID) {
			var entries []domain.Record
			for _, id := range left {
				if e, gerr := d.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id}); gerr == nil {
					entries = append(entries, e)
				}
			}
			_ = release.CompleteAgentTasksForEntries(ctx, d.store, "", "", entries, domain.Ref{}, time.Now())
		}
	}
	if err := errors.Join(failed...); err != nil {
		return Result{}, err
	}
	if len(ids) == 0 {
		word = "Nothing named, so nothing changed"
	}
	return Result{ActionID: actionID, Message: word, Done: map[string]any{"entryIds": append([]string{}, ids...)}}, nil
}

// branchNames reads a list of branches: of names or of things with a branch, as Go values, as
// JSON text, or as names with commas or on lines of their own.
func branchNames(raw any) []string {
	text, isText := raw.(string)
	if !isText {
		b, _ := json.Marshal(raw)
		text = string(b)
	}
	var names []string
	var list []any
	if json.Unmarshal([]byte(text), &list) != nil {
		names = strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' })
	}
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			item = m["branch"]
		}
		names = append(names, domain.FormatValue(item))
	}
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(s string) bool { return s == "" })
}

func (d *Dispatcher) queueAdd(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	e := queue.Entry{
		QueueID: strArg(args, "queueId"), Title: strArg(args, "title"), Branch: strArg(args, "branch"), Text: strArg(args, "text"),
		PaneID: strArg(args, "paneId"), LaneID: strArg(args, "laneId"), TaskID: strArg(args, "taskId"),
		RepairOf: strArg(args, "repairOf"), RepairRoot: strArg(args, "repairRoot"), RepairAttempt: intArg(args, "repairAttempt"),
	}
	// One that is given and empty is gone. Then no other takes its place.
	missing := func(name string) bool { _, given := args[name]; return !given }
	if missing("paneId") {
		e.PaneID = d.currentStorePaneID(ctx)
	}
	if raw := args["values"]; raw != nil {
		if e.Values = jsonMapArg(args, "values"); len(e.Values) == 0 && strArg(args, "values") != "{}" {
			return Result{}, errors.New(`values has to be an object such as {"file": "a.txt"}`)
		}
	}
	if e.Handoff = strArg(args, "handoff"); e.Handoff != "" {
		dir, err := d.callerFolder(ctx, strArg(args, "path"), e.PaneID)
		if err != nil {
			return Result{}, err
		}
		if e.Handoff, err = textOrFile(e.Handoff, dir); err != nil {
			return Result{}, err
		}
	}
	pane := d.paneRecord(ctx, e.PaneID)
	if missing("laneId") {
		e.LaneID = pane.StringProp("laneId")
	}
	if missing("taskId") {
		e.TaskID = pane.StringProp("taskId")
	}
	q, err := d.store.Get(ctx, domain.Ref{Kind: "queue", ID: e.QueueID})
	if e.QueueID != "" && err != nil {
		return Result{}, err
	}
	var warnings []string
	// A queue without a repo gathers other things than branches, unless one is named.
	if e.QueueID == "" || q.StringProp("repoId") != "" || e.Branch != "" || strArg(args, "commit") != "" {
		w, err := d.workplaceOf(ctx, args, true)
		if err != nil {
			return Result{}, err
		}
		e.RepoID, e.Path = w.repoRecord().ID, cmp.Or(w.worktreeRecord().StringProp("path"), w.folder())
		if e.QueueID == "" {
			if e.QueueID, err = d.queueOfRepo(ctx, w.repoRecord()); err != nil {
				return Result{}, err
			}
		} else if of := q.StringProp("repoId"); of != "" && of != e.RepoID {
			return Result{}, fmt.Errorf("the queue %q is not for the repo %s", q.Title(), w.repoRecord().Title())
		}
		here, err := gitSays(ctx, w.folder(), "symbolic-ref", "--short", "-q", "HEAD")
		if e.Branch = cmp.Or(e.Branch, here); e.Branch == "" {
			return Result{}, errors.Join(errors.New("no branch is checked out here: name one with branch"), err)
		}
		if e.Branch == w.repoRecord().StringProp("defaultBranch") {
			return Result{}, fmt.Errorf("%s is the branch that all others go into, so it cannot be handed in: go to the folder of your own branch, or name it with branch", e.Branch)
		}
		head := "refs/heads/" + e.Branch
		if e.Commit, err = gitSays(ctx, w.folder(), "rev-parse", "--verify", cmp.Or(strArg(args, "commit"), head)+"^{commit}"); err != nil {
			return Result{}, err
		}
		if _, err := gitSays(ctx, w.folder(), "merge-base", "--is-ancestor", e.Commit, head); err != nil {
			return Result{}, fmt.Errorf("the commit %.8s is not on the branch %s", e.Commit, e.Branch)
		}
		if open, err := gitSays(ctx, w.folder(), "status", "--porcelain"); err == nil && open != "" && e.Branch == here {
			warnings = append(warnings, "some files here are not committed, and only what is committed goes along")
		}
		if e.RepairOf == "" && queue.RepairsIn(e.Title, e.Text, e.Handoff) == "" {
			if said, err := gitSays(ctx, w.folder(), "log", "-1", "--format=%B", e.Commit); err == nil {
				subject, body, _ := strings.Cut(said, "\n")
				e.RepairOf = queue.RepairsIn(subject, body)
			}
		}
	}
	rec, err := queue.Add(ctx, d.store, e)
	if err != nil {
		return Result{}, err
	}
	rec, err = d.alertRepeatedRepair(ctx, rec)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("the owner could not be told of repair attempt %d for %s: %v", rec.IntProp("repairAttempt"), rec.StringProp("repairRoot"), err))
	}
	state := rec.StringProp("state")
	done := map[string]any{"entryId": rec.ID, "state": state, "commit": rec.StringProp("commit"), "queueId": e.QueueID}
	for _, name := range repairNames {
		if v, there := rec.Prop(name); there && v != nil {
			done[name] = v
		}
	}
	return Result{
		ActionID: actionID, Warnings: warnings,
		Message: fmt.Sprintf("%s is in the queue: %s", rec.Title(), strings.ReplaceAll(state, "_", " ")),
		Done:    done,
	}, nil
}

// textOrFile is a text, or what stands in the file that it names, seen from dir. One word that
// looks like the name of a file has to be one.
func textOrFile(text, dir string) (string, error) {
	if text == "" || strings.Contains(text, "\n") {
		return text, nil
	}
	name := domain.ResolveCwd(text)
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, text)
	}
	if info, err := os.Stat(name); err != nil || !info.Mode().IsRegular() {
		if !strings.ContainsAny(text, " \t") && (strings.Contains(text, "/") || len(filepath.Ext(text)) > 1) {
			return "", fmt.Errorf("there is no file %s", text)
		}
		return text, nil
	}
	b, err := os.ReadFile(name)
	return strings.TrimSpace(string(b)), err
}

// queueOfRepo is the only queue of a repo.
func (d *Dispatcher) queueOfRepo(ctx context.Context, repo domain.Record) (string, error) {
	all, err := d.store.List(ctx, domain.Query{Kind: "queue", Filters: map[string]string{"repoId": repo.ID}})
	if err != nil {
		return "", err
	}
	if len(all) == 1 {
		return all[0].ID, nil
	}
	if len(all) == 0 {
		return "", fmt.Errorf("the repo %s has no queue: name one with queueId", repo.Title())
	}
	var names []string
	for _, q := range all {
		names = append(names, q.Title())
	}
	slices.Sort(names)
	return "", fmt.Errorf("the repo %s has several queues, name one with queueId: %s", repo.Title(), strings.Join(names, ", "))
}

// queueUseCommit refuses a commit that is not on the branch, or older than what was handed in.
func (d *Dispatcher) queueUseCommit(ctx context.Context, actionID, id, commit string) (Result, error) {
	e, err := d.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id})
	if err != nil {
		return Result{}, err
	}
	dir, err := d.folderOfEntry(ctx, e)
	if err != nil {
		return Result{}, err
	}
	full, err := gitSays(ctx, dir, "rev-parse", "--verify", commit+"^{commit}")
	if err != nil {
		return Result{}, err
	}
	branch, first := e.StringProp("branch"), e.StringProp("commit")
	if _, err := gitSays(ctx, dir, "merge-base", "--is-ancestor", full, "refs/heads/"+branch); err != nil {
		return Result{}, fmt.Errorf("the commit %.8s is not on the branch %s", full, branch)
	}
	if first != "" {
		if _, err := gitSays(ctx, dir, "merge-base", "--is-ancestor", first, full); err != nil {
			return Result{}, fmt.Errorf("the commit %.8s does not come after %.8s, which was handed in", full, first)
		}
	}
	if err := queue.UseCommit(ctx, d.store, id, full); err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%s becomes ready for the commit %.8s", e.Title(), full), Done: map[string]any{"commit": full}}, nil
}

// BranchHead is the last commit of the branch of a queue entry. That it is gone is said only when git
// could look and did not find it.
func (d *Dispatcher) BranchHead(ctx context.Context, e domain.Record) (string, error) {
	dir, err := d.folderOfEntry(ctx, e)
	if err != nil {
		return "", err
	}
	head, err := gitSays(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+e.StringProp("branch")+"^{commit}")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && ctx.Err() == nil {
		return "", fmt.Errorf("%w: %s in %s", queue.ErrNoBranch, e.StringProp("branch"), dir)
	}
	return head, err
}

// BranchStands is the commit that a branch has as the repo of a queue entry knows it. Nothing is
// fetched: a push from here, and each run that fetches, bring it up to date.
func (d *Dispatcher) BranchStands(ctx context.Context, e domain.Record, name string) (string, error) {
	dir, err := d.folderOfEntry(ctx, e)
	if err != nil {
		return "", err
	}
	return gitSays(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}")
}

// folderOfEntry is where git can be asked about an entry: its repo, which stays when the
// worktree is removed.
func (d *Dispatcher) folderOfEntry(ctx context.Context, e domain.Record) (string, error) {
	repo, err := d.store.Get(ctx, domain.Ref{Kind: "repo", ID: e.StringProp("repoId")})
	if dir := cmp.Or(repo.StringProp("path"), e.StringProp("path")); dir != "" {
		return dir, nil
	}
	return "", errors.Join(fmt.Errorf("it is not known in which folder the branch %s is", e.StringProp("branch")), err)
}

// TellPane has a text brought to the agent in a pane, by the same way as every message. Nothing is
// typed where no agent reads it: one that was shut down, or a shell, which would run it.
func (d *Dispatcher) TellPane(ctx context.Context, paneID, text string) (string, error) {
	if d.mux != nil {
		info, there := d.mux.Get(paneID)
		if !there || !info.Alive {
			return "Nobody: its agent is not there any more", nil
		}
		if info.Harness == "" || strings.EqualFold(info.Harness, "shell") {
			return "Nobody: it was handed in from a shell, and no agent is there", nil
		}
	}
	sent, err := d.SendToPane(domain.WithOrigin(ctx, "Queue"), PaneText{PaneID: paneID, Text: text})
	return sent.Note(), err
}

// gitSays runs one git command that only reads. A repo named by the caller's environment, as in
// a hook, does not count.
func gitSays(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"}, name) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

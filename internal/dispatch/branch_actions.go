package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bright/internal/coordination"
	"bright/internal/domain"
	"bright/internal/gittrack"
	"bright/internal/gitwork"
	"bright/internal/pipeline"
	"bright/internal/queue"
	"bright/internal/store"
)

// branchWork is the repo that a branch action is about, with what Bright knows of it.
type branchWork struct {
	git  *gitwork.Repo
	recs *coordination.Records
	dir  string
	pane string // of the caller
}

func (w branchWork) repo() *gitwork.Repo            { return w.git }
func (w branchWork) records() *coordination.Records { return w.recs }
func (w branchWork) folder() string                 { return w.dir }
func (w branchWork) caller() string                 { return w.pane }

func (d *Dispatcher) branchWork(ctx context.Context, args map[string]any) (branchWork, error) {
	if d.store == nil {
		return branchWork{}, errors.New("store is nil")
	}
	pane := d.currentStorePaneID(ctx)
	dir, err := d.callerFolder(ctx, strArg(args, "path"), pane)
	if err != nil {
		return branchWork{}, err
	}
	recs, err := coordination.Load(ctx, d.store, d.PaneOpen())
	if err != nil {
		return branchWork{}, err
	}
	rec, _, _ := recs.Find(dir) // one that Bright does not know has no key
	git := gitwork.In(dir, domain.ResolveCwd(rec.StringProp("pushKey")))
	git.MainIs(rec.StringProp("defaultBranch"))
	git.KeepIn(pipeline.KeptFolder(d.store))
	git.AskFirst(func(ctx context.Context, command string) error {
		return d.store.MayStart(ctx, domain.ProgramStart{Text: command})
	})
	return branchWork{git: git, recs: recs, dir: dir, pane: pane}, nil
}

// dispatchBranch does what git does the same way every time. Each answer has all its fields, also
// the empty ones, because a later step of a pipeline can ask for any of them.
func (d *Dispatcher) dispatchBranch(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	w, err := d.branchWork(ctx, args)
	if err != nil {
		return Result{}, err
	}
	branches, err := atCommits(args)
	if err != nil {
		return Result{}, err
	}
	answer := func(message string, data map[string]any) (Result, error) {
		return Result{ActionID: actionID, Message: message, Data: data}, nil
	}
	base := strArg(args, "base")
	switch actionID {
	case "branch.check_clash":
		clashes, err := w.repo().CheckClash(ctx, base, branches)
		if err != nil {
			return Result{}, err
		}
		word, message := "clean", "Nothing clashes"
		if len(clashes) > 0 {
			word, message = "clash", clashText(clashes)
		}
		return answer(message, map[string]any{"clashes": clashes, "answer": word})
	case "branch.merge_set":
		return d.mergeSet(ctx, actionID, args, w, branches)
	case "branch.bring_in":
		return d.bringIn(ctx, actionID, args, w)
	case "branch.touches":
		files, err := w.repo().Touches(ctx, base, strArg(args, "branch"), listArg(args, "files"))
		if err != nil {
			return Result{}, err
		}
		if len(files) == 0 {
			return answer("It changes none of them", map[string]any{"files": files, "answer": "no"})
		}
		return answer("It changes "+strings.Join(files, ", "), map[string]any{"files": files, "answer": "yes"})
	case "branch.next_tag":
		tag, err := w.repo().NextTag(ctx, strArg(args, "prefix"), strArg(args, "part"))
		if err != nil {
			return Result{}, err
		}
		d.book.Numbered(ctx, runArg(args), tag)
		return answer("The next one is "+tag, map[string]any{"tag": tag, "version": strings.TrimPrefix(tag, strArg(args, "prefix"))})
	case "branch.push":
		tag, names := strArg(args, "tag"), listArg(args, "branches")
		d.book.Pushing(ctx, runArg(args), tag, strArg(args, "commit"))
		commit, err := d.pushOf(ctx, w.repo(), runArg(args), names, tag, strArg(args, "message"), strArg(args, "commit"))
		if errors.As(err, new(*gitwork.NamelessTagError)) { // it is out all the same
			d.writePushed(ctx, runArg(args), w.records(), w.folder(), tag, strArg(args, "commit"), strArg(args, "message"))
		}
		if err != nil {
			return Result{}, err
		}
		if tag != "" {
			names = append(names, tag)
			d.writePushed(ctx, runArg(args), w.records(), w.folder(), tag, commit, strArg(args, "message"))
		}
		d.lookAgain(ctx, w.folder())
		return Result{ActionID: actionID, Message: "Pushed " + strings.Join(names, ", "), Done: map[string]any{"commit": commit, "tag": tag}}, nil
	case "branch.find_breaking":
		got, err := w.repo().FindBreaking(ctx, base, branches, strArg(args, "onTop"), strArg(args, "command"), time.Duration(intArg(args, "minutes"))*time.Minute)
		word, message := "none", "It passes with all of them now, so no branch is to blame"
		if len(got.Breaking) > 0 {
			word, message = "found", "It fails with "+strings.Join(got.Breaking, ", ")
		}
		reason := message
		if got.OnTop != "" {
			word, message = "on_top", fmt.Sprintf("No branch is to blame: it passes with all of them, and fails as soon as %q is on top", got.OnTop)
			reason = message + "\n\n" + got.Output // for the step that makes that commit again
		}
		return Result{ActionID: actionID, Message: message, Data: map[string]any{"breaking": got.Breaking, "output": got.Output, "tries": got.Tries, "onTop": got.OnTop, "failsOn": got.FailsOn, "answer": word, "reason": reason}}, err
	}
	return Result{}, fmt.Errorf("unknown branch action %q", actionID)
}

// pushOf pushes for a run. What the run took from a queue goes along or was given back, and this is where
// it is decided: afterwards it is too late.
func (d *Dispatcher) pushOf(ctx context.Context, repo *gitwork.Repo, runID string, names []string, tag, message, commit string) (string, error) {
	notSent, err := queue.Sending(ctx, d.store, runID, func(one string) bool { return repo.GoesOutWith(ctx, one, commit) })
	if err != nil {
		return "", fmt.Errorf("nothing is pushed: %w", err)
	}
	pushed, err := repo.Push(ctx, names, tag, message, commit)
	var nameless *gitwork.NamelessTagError
	if err != nil && !errors.As(err, &nameless) {
		notSent()
	}
	return pushed, err
}

func (d *Dispatcher) mergeSet(ctx context.Context, actionID string, args map[string]any, w branchWork, branches []string) (Result, error) {
	into := domain.ResolveCwd(strArg(args, "into"))
	if into != "" {
		var err error
		if into, err = filepath.Abs(into); err != nil {
			return Result{}, err
		}
		if who, err := d.panesAt(ctx, w.records(), into); err != nil {
			return Result{}, err
		} else if len(who) > 0 {
			return Result{}, fmt.Errorf("nothing is merged, because %s is open in %s", paneTitles(who), into)
		}
	}
	claim := d.claimOf(args)
	if _, err := os.Lstat(into + gittrack.AsideSuffix); into != "" && err == nil {
		// A cleanup was cut off there. What stands against finishing it, MergeSet says too.
		if known, err := d.git.Sync(ctx, gittrack.Request{Dir: w.folder(), Force: true}); err == nil {
			_, _, _ = d.letMergeFolderGo(ctx, w, known, into, claim)
		}
	}
	set, err := w.repo().MergeSet(ctx, strArg(args, "base"), branches, into, claim)
	if err != nil {
		return Result{}, err
	}
	d.writeMerged(ctx, runArg(args), set)
	d.lookAgain(ctx, set.Folder)
	message := fmt.Sprintf("Together in %s: %s", set.Folder, strings.Join(set.Merged, ", "))
	if len(set.Merged) == 0 {
		message = "None could be merged. " + set.Folder + " has the base alone"
	} else if set.Commit == set.Base {
		message = "Nothing new: the base has all of it already, " + strings.Join(set.Merged, ", ")
	}
	if len(set.Clashes) > 0 {
		message += ". Left out: " + clashText(set.Clashes)
	}
	if set.Kept != "" {
		message += ". What was in the folder before is under " + set.Kept
	}
	return Result{ActionID: actionID, Message: message, Warnings: set.Notes, Done: map[string]any{
		"answer": set.Answer, "folder": set.Folder, "commit": set.Commit, "base": set.Base, "merged": set.Merged, "commits": set.Commits,
		"clashed": set.Clashed, "clashes": set.Clashes, "kept": set.Kept, "notes": set.Notes,
	}}, nil
}

func (d *Dispatcher) bringIn(ctx context.Context, actionID string, args map[string]any, w branchWork) (Result, error) {
	if err := d.quietAt(ctx, w); err != nil {
		return Result{}, err
	}
	marked, message, why := []string{}, "Merged, nothing clashes", ""
	if boolArg(args, "finish", false) {
		if _, err := w.repo().FinishMerge(ctx); err != nil {
			return Result{}, err
		}
		message = "The merge is finished"
	} else if got, clash, err := w.repo().BringIn(ctx, strArg(args, "from")); err != nil {
		return Result{}, err
	} else if len(got) > 0 {
		marked, why, message = got, clash, "The places that clash are marked in "+strings.Join(got, ", ")
	} else if clash != "" {
		why, message = clash, "They clash, and git cannot mark a place. The merge is open: "+clash
	}
	commit, err := w.repo().Head(ctx)
	if err != nil {
		return Result{}, err
	}
	d.lookAgain(ctx, w.folder())
	answer := "clean"
	if why != "" {
		answer = "marked"
	}
	return Result{ActionID: actionID, Message: message, Done: map[string]any{"marked": marked, "why": why, "commit": commit, "answer": answer}}, nil
}

// quietAt refuses while a person has a shell open in the folder, or an agent is in the middle of a
// turn there. The caller is none of those: it asked for it.
func (d *Dispatcher) quietAt(ctx context.Context, w branchWork) error {
	_, wt, _ := w.records().Find(w.folder())
	path := w.folder()
	if wt.ID != "" {
		path = wt.StringProp("path")
	}
	here, err := d.panesAt(ctx, w.records(), path)
	if err != nil {
		return err
	}
	for _, pane := range here {
		if pane.ID == w.caller() {
			continue
		}
		if h := pane.StringProp("harness"); h == "" || h == "shell" {
			return fmt.Errorf("nothing is merged, because the shell %s is open in %s", pane.Title(), path)
		}
		if busy, err := d.midTurn(ctx, pane.ID); err != nil {
			return err
		} else if busy {
			return fmt.Errorf("nothing is merged, because %s is in the middle of a turn in %s", pane.Title(), path)
		}
	}
	if wt.ID == "" {
		return nil
	}
	// One that belongs to another folder counts when its calls, or those of its helpers, were here
	// a moment ago and its turn is not over.
	atWork, err := w.records().AtWork(ctx, d.where, wt.ID)
	if err != nil || atWork[wt.ID] == "" {
		return err
	}
	rels, err := d.store.Related(ctx, wt.Ref(), "")
	if err != nil {
		return err
	}
	for _, rel := range rels {
		if rel.Edge != gittrack.EdgeUsesWorktree || rel.From.Kind != "pane" || rel.From.ID == w.caller() || !w.records().IsOpen(rel.From.ID) {
			continue
		}
		if busy, err := d.midTurn(ctx, rel.From.ID); err != nil {
			return err
		} else if busy {
			return fmt.Errorf("nothing is merged, because somebody is at work in %s: %s", path, atWork[wt.ID])
		}
	}
	return nil
}

func (d *Dispatcher) midTurn(ctx context.Context, paneID string) (bool, error) {
	turns, err := d.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}})
	if err != nil || len(turns) == 0 {
		return false, err
	}
	last := slices.MaxFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	status := last.StringProp("status")
	return status == "working" || status == "running", nil
}

// panesAt are the open panes that belong to a folder or are in it.
func (d *Dispatcher) panesAt(ctx context.Context, recs *coordination.Records, path string) ([]domain.Record, error) {
	path = gittrack.Canonical(path)
	inside := func(cwd string) bool {
		cwd = gittrack.Canonical(domain.ResolveCwd(cwd))
		return cwd == path || strings.HasPrefix(cwd, path+"/")
	}
	now := map[string]string{} // where the running ones are, which can be somewhere else by now
	if d.mux != nil {
		for _, p := range d.mux.List() {
			if p.Alive {
				now[p.ID] = p.Cwd
			}
		}
	}
	panes, err := d.store.List(ctx, domain.Query{Kind: "pane"})
	if err != nil {
		return nil, err
	}
	var here []domain.Record
	for _, pane := range panes {
		cwd, running := now[pane.ID]
		if !running && !recs.IsOpen(pane.ID) {
			continue
		}
		wt, _ := recs.Worktree(pane.StringProp("worktreeId"))
		if wt.ID != "" && gittrack.Canonical(wt.StringProp("path")) == path || inside(pane.StringProp("cwd")) || inside(cwd) {
			here = append(here, pane)
		}
	}
	return here, nil
}

func paneTitles(panes []domain.Record) string {
	var names []string
	for _, pane := range panes {
		names = append(names, "the pane "+pane.Title())
	}
	return strings.Join(names, ", ")
}

// lookAgain brings the records up to what git has now. The git commands of Bright are not traced.
// That it fails does not undo what was done, and the next look finds it.
func (d *Dispatcher) lookAgain(ctx context.Context, dir string) {
	_, _ = d.git.Sync(ctx, gittrack.Request{Dir: dir, Force: true})
}

func clashText(clashes []gitwork.Clash) string {
	var out []string
	for _, c := range clashes {
		if c.With == "" {
			out = append(out, c.Branch+": "+c.Why)
			continue
		}
		if len(c.Files) == 0 {
			out = append(out, fmt.Sprintf("%s clashes with %s: %s", c.Branch, c.With, c.Why))
			continue
		}
		out = append(out, fmt.Sprintf("%s clashes with %s in %s", c.Branch, c.With, strings.Join(c.Files, ", ")))
	}
	return strings.Join(out, "; ")
}

// listArg reads a list, a text with commas, or a list as a command of a pipeline has it.
func listArg(args map[string]any, key string) []string {
	if text, ok := args[key].(string); ok {
		var list []string
		if json.Unmarshal([]byte(text), &list) == nil {
			return list
		}
	}
	return domain.Strings(args[key])
}

// atCommits are the branches, each with the commit that is given for it, if any.
func atCommits(args map[string]any) ([]string, error) {
	branches, commits := listArg(args, "branches"), listArg(args, "commits")
	if _, given := args["commits"]; !given {
		return branches, nil
	}
	if len(commits) == 0 && len(branches) > 0 {
		return nil, errors.New("commits is given and empty, so nobody knows which ones were accepted: give one for each branch, or leave it out for the newest ones")
	}
	if len(commits) != len(branches) {
		return nil, fmt.Errorf("there are %d branches and %d commits: give one for each, or none", len(branches), len(commits))
	}
	for i, commit := range commits {
		branches[i] += ":" + commit
	}
	return branches, nil
}

// claimOf is the run that asks. Another one owns its folder for as long as it goes on. The one that
// this run goes on from after a restart does not, also when nobody could write down that it ended.
func (d *Dispatcher) claimOf(args map[string]any) gitwork.Claim {
	run := cmp.Or(strArg(args, "runId"), strings.TrimSpace(os.Getenv("BRIGHT_RUN_ID")))
	return gitwork.ClaimFor(run, func(ctx context.Context, id string) (bool, error) {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: id})
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		cutOff := run != "" && rec.StringProp("goesOnAs") == run
		return err == nil && !cutOff && !domain.RunEnded(rec), err
	})
}

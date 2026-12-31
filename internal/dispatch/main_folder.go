package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
)

const (
	mainFolderEvery = 5 * time.Second
	// mainFolderQuiet is how long the files of a main folder have to rest before Mabuchii saves them.
	mainFolderQuiet = 2 * time.Minute
	mainFolderFiles = 10 // that the owner reads by name
)

// moveOn takes the main folder of a repo to the newest main branch. That something is in the way
// is no failure: the answer says it, and the keeper asks the owner.
func (d *Dispatcher) moveOn(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path := strArg(args, "path")
	if id := strArg(args, "id"); id != "" {
		repo, err := d.store.Get(ctx, domain.Ref{Kind: "repo", ID: id})
		if err != nil {
			return Result{}, err
		}
		path = repo.StringProp("path")
	}
	w, err := d.branchWork(ctx, map[string]any{"path": path})
	if err != nil {
		return Result{}, err
	}
	problem, _, _ := strings.Cut(errorText(w.repo().MoveOn(ctx)), "\n")
	wt, err := d.standing(ctx, w.folder())
	if err != nil {
		return Result{}, err
	}
	if wt.StringProp("moveOnError") != problem {
		if _, err := d.store.Patch(store.Automatic(ctx), wt.Ref(), map[string]any{"moveOnError": problem}); err != nil {
			return Result{}, err
		}
		if wt, err = d.standing(ctx, w.folder()); err != nil {
			return Result{}, err
		}
	}
	folder, why := domain.ShortCwd(wt.StringProp("path")), cmp.Or(wt.StringProp("notMovedOn"), problem)
	answer, message := "newest", "The main folder "+folder+" is at the newest "+wt.StringProp("branch")
	if why != "" {
		answer, message = "stays", fmt.Sprintf("The main folder %s was not moved on: %s", folder, why)
	}
	return Result{ActionID: actionID, Message: message, Data: map[string]any{"answer": answer, "why": why, "behind": wt.IntProp("behind")}}, nil
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// standing is the record of the main folder of a repo, as git has it now.
func (d *Dispatcher) standing(ctx context.Context, dir string) (domain.Record, error) {
	synced, err := d.git.Sync(ctx, gittrack.Request{Dir: dir, Force: true})
	if err != nil {
		return domain.Record{}, err
	}
	i := slices.IndexFunc(synced.Worktrees, func(wt domain.Record) bool { return wt.BoolProp("mainCheckout") })
	if i < 0 {
		return domain.Record{}, errors.New("this repo has no main folder")
	}
	return synced.Worktrees[i], nil
}

// dirtyIn is what is not saved in one worktree, and who changed it as far as Mabuchii knows.
func (d *Dispatcher) dirtyIn(ctx context.Context, worktree string) (domain.DirtyTree, error) {
	recs, err := coordination.Load(ctx, d.store, d.PaneOpen())
	if err != nil {
		return domain.DirtyTree{}, err
	}
	return recs.DirtyIn(ctx, d.where, worktree)
}

// mainFolderKeeper asks the owner once about each main folder that cannot be moved on, and takes the
// question back when the folder is up to date. It reads what the tracker noted, whoever tried it.
type mainFolderKeeper struct {
	d     *Dispatcher
	store *store.Store
	life  context.Context
	end   context.CancelFunc
	done  chan struct{}
	told  map[string]string // how it stood when the question was written last, by worktree
}

func newMainFolderKeeper(d *Dispatcher, st *store.Store) *mainFolderKeeper {
	life, end := context.WithCancel(domain.WithOrigin(context.Background(), "Mabuchii"))
	return &mainFolderKeeper{d: d, store: st, life: life, end: end, done: make(chan struct{}), told: map[string]string{}}
}

func (k *mainFolderKeeper) start() { go k.run() }

func (k *mainFolderKeeper) stop() {
	k.end()
	<-k.done
}

func (k *mainFolderKeeper) run() {
	defer close(k.done)
	tick := time.NewTicker(mainFolderEvery)
	defer tick.Stop()
	for {
		select {
		case <-k.life.Done():
			return
		case <-tick.C:
			_ = k.round(k.life) // the next round tries it again
		}
	}
}

func (k *mainFolderKeeper) round(ctx context.Context) error {
	trees, err := k.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: true, Filters: map[string]string{"mainCheckout": "true"}})
	if err != nil {
		return err
	}
	on := k.d.store.SettingBool(ctx, domain.MainFolderNoticeSetting, true)
	var problems error
	for _, wt := range trees {
		if wt.StringProp("moveOnAsked") != "" || on && wt.StringProp("notMovedOn") != "" {
			problems = errors.Join(problems, k.look(ctx, wt, on))
		}
	}
	return problems
}

func (k *mainFolderKeeper) look(ctx context.Context, wt domain.Record, on bool) error {
	repo, err := k.store.Get(ctx, domain.Ref{Kind: "repo", ID: wt.StringProp("repoId")})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	followed := err == nil && !repo.BoolProp("archived") && repo.StringProp("status") != "archived" && !wt.BoolProp("archived") && wt.StringProp("status") != "removed"
	why, id := wt.StringProp("notMovedOn"), wt.StringProp("moveOnAsked")
	asked, err := k.store.Get(ctx, domain.Ref{Kind: "decision", ID: id})
	open := id != "" && err == nil && domain.NeedsAnswer(asked)
	stands := fmt.Sprint(why, wt.IntProp("behind"))
	switch {
	case !on || !followed || wt.IntProp("behind") == 0:
		delete(k.told, wt.ID)
		if open {
			if _, err := k.d.Execute(ctx, "decision.dismiss", map[string]any{"id": id}); err != nil {
				return err
			}
		}
		if id == "" {
			return nil
		}
		_, err = k.store.Patch(store.Automatic(ctx), wt.Ref(), map[string]any{"moveOnAsked": ""})
		return err
	case id != "" && (!open || k.told[wt.ID] == stands):
		return nil // the owner heard of it
	}
	title, details, err := k.words(ctx, repo, wt)
	if err != nil {
		return err
	}
	if open {
		if asked.Title() != title || asked.StringProp("details") != details {
			_, err = k.store.Patch(store.Automatic(ctx), asked.Ref(), map[string]any{"title": title, "details": details})
		}
	} else {
		var res Result
		if res, err = k.d.Execute(ctx, "decision.ask", map[string]any{
			"title": title, "details": details, "choices": []any{domain.MainFolderSaves, domain.MainFolderStays}, "recommended": domain.MainFolderSaves,
		}); err != nil {
			return err
		}
		asked, _ = res.Data.(domain.Record)
		_, _ = k.store.Relate(ctx, wt.Ref(), "asks", asked.Ref(), nil)
		_, err = k.store.Patch(store.Automatic(ctx), wt.Ref(), map[string]any{"moveOnAsked": asked.ID})
	}
	if err == nil {
		k.told[wt.ID] = stands
	}
	return err
}

// words are what the owner reads: what is in the way, since when and from whom, and what the
// choices do.
func (k *mainFolderKeeper) words(ctx context.Context, repo, wt domain.Record) (title, details string, err error) {
	main := "origin/" + repo.StringProp("defaultBranch")
	held, err := gittrack.ReadHeldBack(ctx, wt.StringProp("path"), main)
	if err != nil {
		return "", "", err
	}
	// Without anything in the way now, the question stays until the folder is up to date.
	why := cmp.Or(wt.StringProp("notMovedOn"), "nothing is in the way any more, so it can be moved on")
	title = "The main folder of " + repo.Title() + " was not moved on"
	if stuck := wt.StringProp("notMovedOn"); stuck != "" && len(stuck) < 60 {
		title += ": " + stuck
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s is %d %s behind %s.\n\nWhy it stays there: %s.\n", domain.ShortCwd(wt.StringProp("path")), wt.IntProp("behind"), pluralNoun(wt.IntProp("behind"), "commit", "commits"), main, why)
	if names := held.Files(); len(names) > 0 {
		tree, err := k.d.dirtyIn(ctx, wt.ID)
		if err != nil {
			return "", "", err
		}
		b.WriteString("\nIn the way:\n\n")
		for _, name := range names[:min(len(names), mainFolderFiles)] {
			b.WriteString("- `" + name + "`" + k.whose(ctx, tree, name) + "\n")
		}
		if more := len(names) - mainFolderFiles; more > 0 {
			fmt.Fprintf(&b, "- and %d more\n", more)
		}
		if others := tree.List.Count - len(names); others > 0 {
			fmt.Fprintf(&b, "\nNot saved there either, but not in the way: %d %s.\n", others, pluralNoun(others, "file", "files"))
		}
	}
	fmt.Fprintf(&b, "\n- **%s**: all that is not saved in this folder goes on a new branch on this computer, with any commits that only this folder has. Nothing is pushed. Then the folder moves on to %s. Mabuchii does nothing if one of the files was changed in the last %d minutes.\n"+
		"- **%s**: nothing changes, and Mabuchii does not ask again before the folder was up to date once. The Repos page still says it.\n",
		domain.MainFolderSaves, main, int(mainFolderQuiet.Minutes()), domain.MainFolderStays)
	return title, b.String(), nil
}

// whose says when a file was changed, and by whom as far as Mabuchii knows.
func (k *mainFolderKeeper) whose(ctx context.Context, tree domain.DirtyTree, name string) string {
	i := slices.IndexFunc(tree.List.Files, func(f domain.ChangedFile) bool { return f.Path == name })
	if i < 0 {
		return ""
	}
	f, text := tree.List.Files[i], ", deleted"
	if !f.ChangedAt.IsZero() {
		text = ", since " + f.ChangedAt.Local().Format("2 Jan 15:04")
	}
	text += ", by: " + f.By.Text()
	if pane, ok := f.By.Pane(); ok {
		if task, err := k.store.Get(ctx, domain.Ref{Kind: "task", ID: k.d.paneRecord(ctx, pane.ID).StringProp("taskId")}); err == nil {
			text += ", for the task “" + task.Title() + "”"
		}
	}
	return text
}

// answersMainFolder does what the owner chose for a main folder that cannot be moved on. Work of
// somebody is put aside only when it was the owner who chose that.
func (d *Dispatcher) answersMainFolder(ctx context.Context, asked domain.Record) (handled bool, message string, err error) {
	chosen := asked.StringProp("answer")
	if chosen != domain.MainFolderSaves && chosen != domain.MainFolderStays {
		return false, "", nil
	}
	of, err := d.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"moveOnAsked": asked.ID}})
	if err != nil || len(of) == 0 {
		return false, "", err
	}
	if chosen == domain.MainFolderStays {
		return true, "The folder stays as it is", nil
	}
	if !d.ownersHand(ctx) {
		return true, "", d.stillAsked(ctx, asked, errors.New("only the owner can choose this, in Mabuchii's own window"))
	}
	path := of[0].StringProp("path")
	w, err := d.branchWork(ctx, map[string]any{"path": path})
	if err != nil {
		return true, "", d.stillAsked(ctx, asked, err)
	}
	branch, err := w.repo().SaveAndMoveOn(ctx, "saved-from-main-folder-"+time.Now().Format("2006-01-02-1504"), mainFolderQuiet)
	d.lookAgain(ctx, path)
	if err != nil {
		return true, "", d.stillAsked(ctx, asked, err)
	}
	message = "The folder is up to date"
	if branch != "" {
		message += ". What was not saved is on the branch " + branch
	}
	_, err = d.store.Patch(ctx, asked.Ref(), map[string]any{"details": asked.StringProp("details") + "\n**Done.** " + message + ".\n"})
	return true, message, err
}

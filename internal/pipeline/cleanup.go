package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/gitwork"
	"ofam.dev/mabuchii/internal/setup"
	"ofam.dev/mabuchii/internal/store"
)

// removingProp holds a gittrack.Unfinished while a worktree is being removed.
const removingProp = "removing"

// CleanupWorktreeNow removes a worktree and its local branch, and marks the record removed.
// Without force it refuses when something in it is not committed, or not in the base branch. With
// force that is copied first; without a copy nothing goes. See gittrack.Remove. While somebody
// works in it, it stays, also with force.
//
// One cleanup of a worktree runs at a time, whoever asks. What it needs to go on is on the
// record before it changes anything, so the next one finishes or undoes one that was cut off.
func CleanupWorktreeNow(ctx context.Context, st *store.Store, worktreeID string, force bool) (string, error) {
	return cleanUp(ctx, st, worktreeID, force, "")
}

// CleanupMergedWorktree is the same without force, for when nobody looks at it: what git ignores
// and nothing can make again is copied first, and when that cannot be done the worktree stays.
func CleanupMergedWorktree(ctx context.Context, st *store.Store, worktreeID string) (string, error) {
	return cleanUp(domain.WithBackgroundOrigin(ctx, "Pipeline"), st, worktreeID, false, KeptFolder(st))
}

// KeptFolder is where copies go that may not be in a git store.
func KeptFolder(st *store.Store) string { return filepath.Join(besideStore(st), "kept") }

func besideStore(st *store.Store) string {
	if p := st.Path(); p != "" && p != ":memory:" {
		return filepath.Dir(p)
	}
	return os.TempDir()
}

func cleanUp(ctx context.Context, st *store.Store, worktreeID string, force bool, ignoredTo string) (string, error) {
	if st == nil || strings.TrimSpace(worktreeID) == "" {
		return "", fmt.Errorf("worktree id is required")
	}
	unlock, err := lockCleanup(ctx, st, worktreeID)
	if err != nil {
		return "", err
	}
	defer unlock()
	wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: worktreeID})
	if err != nil {
		return "", err
	}
	c := cleanup{store: st, wt: wt, force: force, ignoredTo: ignoredTo}
	return c.run(ctx)
}

// lockCleanup waits for another cleanup of the same worktree, also of another program. The lock
// goes with the program that has it.
func lockCleanup(ctx context.Context, st *store.Store, worktreeID string) (unlock func(), err error) {
	dir := filepath.Join(besideStore(st), "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "cleanup-"+shortHash(worktreeID)), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, fmt.Errorf("this worktree is being removed already: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// cleanup is one removal of a worktree, and what its record says of it.
type cleanup struct {
	store *store.Store
	wt    domain.Record
	force bool
	// ignoredTo is where a copy goes of what git ignores; without it there is none.
	ignoredTo string
	path      string
	real      string // the same without links, as long as it was there
	first     string // what is to be said before the outcome
}

func (c *cleanup) run(ctx context.Context) (string, error) {
	c.path = domain.ResolveCwd(c.wt.StringProp("path"))
	c.real = gittrack.Canonical(c.path)
	done, msg, err := c.resume(ctx)
	if done || err != nil {
		return msg, err
	}
	if c.wt.StringProp("status") == "removed" {
		return "Worktree already removed: " + c.wt.Title() + c.earlierCopy(ctx), nil
	}
	if c.path == "" {
		return "", fmt.Errorf("nothing is removed: the record of %s does not say which folder it is", c.wt.Title())
	}
	if msg, err = c.remove(ctx); err != nil && c.first != "" {
		err = fmt.Errorf("%s%w", c.first, err)
	}
	return msg, err
}

// resume finishes or undoes a removal that was cut off. done means that the worktree is gone.
func (c *cleanup) resume(ctx context.Context) (done bool, msg string, err error) {
	saved := c.wt.Props[removingProp]
	if saved == nil || saved == "" {
		return false, "", nil
	}
	var u gittrack.Unfinished
	raw, err := json.Marshal(saved)
	if text, ok := saved.(string); ok {
		raw = []byte(text)
	}
	if err == nil {
		err = json.Unmarshal(raw, &u)
	}
	if err == nil {
		err = u.Check(ctx)
	}
	if err == nil && gittrack.HoldsWorktree(c.path) && !u.Is(c.path) {
		err = fmt.Errorf("it is about %s", u.Home)
	}
	if err != nil {
		// Nothing can be done with it. What is on disk now decides.
		c.first = fmt.Sprintf("What an earlier removal left on the record is of no use (%v), and was taken away. ", err)
		c.wt, err = c.store.Patch(ctx, c.wt.Ref(), map[string]any{removingProp: nil})
		return false, "", err
	}
	back, kept, err := gittrack.Resume(ctx, u)
	copied := ""
	if back && u.Kept.Ref != "" && gittrack.CopyIsThere(ctx, u.Repo, strings.Join(u.Kept.Restore, "\n")) {
		copied = "Its copy is still under " + u.Kept.Ref + ". "
	}
	switch {
	case err != nil && back && u.InPlace(): // back, and there is something to say
		c.first = "An earlier removal was cut off. The worktree is in its place: " + err.Error() + ". " + copied
	case err != nil:
		return false, "", fmt.Errorf("an earlier removal was cut off, and cannot be brought to an end: %w. What is left of the worktree is in %s%s", err, u.Where(), keptText(u.Kept))
	case back:
		c.first = "An earlier removal was cut off. The worktree is in its place. " + copied
	default:
		c.first = "An earlier removal was cut off, and is finished now. "
		msg, err = c.removed(ctx, kept, "")
		return true, msg, err
	}
	c.wt, err = c.store.Patch(ctx, c.wt.Ref(), map[string]any{removingProp: nil})
	return false, "", err
}

func (c *cleanup) remove(ctx context.Context) (string, error) {
	branch := strings.TrimSpace(c.wt.StringProp("branch"))
	base := c.base(ctx, branch)
	if _, err := os.Stat(c.path); errors.Is(err, fs.ErrNotExist) {
		if aside := c.leftAside(); aside != "" {
			return "", fmt.Errorf("nothing is removed: %s is not there, but %s is. Look at what is in it, and move it back or away", c.path, aside)
		}
		extra := ". Its folder was gone already"
		if repo := c.repo(ctx); repo != "" && branch != "" {
			if n := gittrack.UnmergedCommits(ctx, repo, branch, base); n > 0 {
				extra += fmt.Sprintf(". The branch %s is still there, with %s not merged", branch, plural(n, "commit", "commits"))
			}
		}
		return c.removed(ctx, gittrack.Kept{}, extra+c.earlierCopy(ctx))
	} else if err != nil {
		return "", fmt.Errorf("nothing is removed: %w", err)
	}
	if err := c.inUse(ctx); err != nil {
		return "", err
	}
	var plan *gittrack.Unfinished
	kept, err := gittrack.Remove(ctx, gittrack.Removal{
		Worktree: c.path, Branch: branch, Base: base, Name: c.wt.ID, Force: c.force, IgnoredTo: c.ignoredTo,
		Save: func(u gittrack.Unfinished) error {
			props := map[string]any{removingProp: u}
			if text := keptCopy(u.Kept); text != "" {
				props["keptCopy"] = text
			}
			_, err := c.store.Patch(ctx, c.wt.Ref(), props)
			plan = &u
			return err
		},
	})
	if err == nil {
		return c.removed(ctx, kept, "")
	}
	if plan == nil {
		return "", err
	}
	if plan.InPlace() {
		_, perr := c.store.Patch(context.WithoutCancel(ctx), c.wt.Ref(), map[string]any{removingProp: nil})
		return "", errors.Join(err, perr)
	}
	return "", fmt.Errorf("the removal stopped half way: %w%s. Clean it up again to go on", err, keptText(plan.Kept))
}

// base is the branch that must have the work: the base branch here, or as the remote has it when
// that one holds the branch and the one here does not, because nobody moved it on yet. Nothing is
// fetched, and the removal looks once more at the commit that the branch has then.
func (c *cleanup) base(ctx context.Context, branch string) string {
	base := cmp.Or(strings.TrimSpace(c.wt.StringProp("baseBranch")), "main")
	repo := gitwork.In(cmp.Or(c.repo(ctx), c.path), "")
	if there := "refs/remotes/origin/" + base; branch != "" && !repo.Holds(ctx, "refs/heads/"+base, branch) && repo.Holds(ctx, there, branch) {
		return there
	}
	return base
}

// errAtWork is the refusal of a worktree in which somebody works. It ends by itself.
type errAtWork struct{ who string }

func (e errAtWork) Error() string {
	return "nothing is removed, this worktree is in use: " + e.who + ". Try again when it was quiet for 10 minutes"
}

// inUse refuses while somebody works in the worktree. What Mabuchii cannot read stops nothing: then
// only the checks of git decide.
func (c *cleanup) inUse(ctx context.Context) error {
	recs, err := coordination.Load(ctx, c.store, nil)
	if err != nil {
		return nil
	}
	busy, _ := recs.AtWork(ctx, coordination.NewWhereabouts(), c.wt.ID)
	if who := busy[c.wt.ID]; who != "" {
		return errAtWork{who}
	}
	return nil
}

// repo is the path of the repo, as far as the record knows it.
func (c *cleanup) repo(ctx context.Context) string {
	rec, err := c.store.Get(ctx, domain.Ref{Kind: "repo", ID: c.wt.StringProp("repoId")})
	if err != nil {
		return ""
	}
	return domain.ResolveCwd(rec.StringProp("path"))
}

// leftAside is a folder that a removal left under another name, also beside the target of a link.
func (c *cleanup) leftAside() string {
	names := []string{c.path}
	if to, err := os.Readlink(c.path); err == nil {
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(c.path), to)
		}
		names = append(names, to)
	}
	for _, name := range names {
		if _, err := os.Lstat(name + gittrack.AsideSuffix); err == nil {
			return name + gittrack.AsideSuffix
		}
	}
	return ""
}

// earlierCopy shows the commands that are on the record.
func (c *cleanup) earlierCopy(ctx context.Context) string {
	if text := c.wt.StringProp("keptCopy"); strings.Contains(text, "worktree add") || strings.Contains(text, " branch ") {
		if repo := c.repo(ctx); repo != "" && !gittrack.CopyIsThere(ctx, repo, text) {
			return ". Somebody deleted its earlier copy, or a part of it"
		}
		return ". From an earlier copy it can be brought back:\n" + text
	}
	return ""
}

func (c *cleanup) removed(ctx context.Context, kept gittrack.Kept, extra string) (string, error) {
	props := map[string]any{"status": "removed", "deleteAfter": "", removingProp: nil}
	if text := keptCopy(kept); text != "" {
		props["keptCopy"] = text
	}
	done := fmt.Sprintf("%sRemoved worktree %s (%s)%s%s", c.first, c.wt.Title(), c.path, keptText(kept), extra)
	if _, err := c.store.Patch(context.WithoutCancel(ctx), c.wt.Ref(), props); err != nil {
		return "", fmt.Errorf("%s. But its record could not be changed: %w", done, err)
	}
	return done + setup.TakeOffTrust(context.WithoutCancel(ctx), c.store, c.real), nil
}

// keptCopy is what the record of a worktree says of its copy: commands, and notes as comments.
func keptCopy(kept gittrack.Kept) string {
	lines := slices.Clone(kept.Restore)
	for _, note := range kept.Notes {
		lines = append(lines, "# "+strings.ReplaceAll(note, "\n", " "))
	}
	return strings.Join(lines, "\n")
}

// keptText says what was kept of a removed worktree, how to get it back, and what was not kept.
func keptText(kept gittrack.Kept) string {
	text := ""
	if kept.Ref != "" {
		text = ". Kept a copy of " + UnsavedText(kept.What) + ". Get it back with: " + strings.Join(kept.Restore, " ; ")
	}
	for _, note := range kept.Notes {
		text += ". Note: " + note
	}
	if not := NotKeptText(kept.What); not != "" {
		text += ". Not kept: " + not
	}
	return text
}

// NotKeptText counts what is in a worktree and in no copy of it.
func NotKeptText(u gittrack.Unsaved) string {
	var parts []string
	if u.Ignored > 0 {
		parts = append(parts, plural(u.Ignored, "file or folder", "files or folders")+" that git ignores")
	}
	if u.Empty > 0 {
		parts = append(parts, plural(u.Empty, "empty folder", "empty folders"))
	}
	return strings.Join(parts, " and ")
}

// UnsavedText counts what a worktree has that is not committed or not merged.
func UnsavedText(u gittrack.Unsaved) string {
	var parts []string
	if u.Files > 0 {
		parts = append(parts, fmt.Sprintf("%s not committed (+%d −%d lines)", plural(u.Files, "file", "files"), u.Added, u.Removed))
	}
	if u.Commits > 0 {
		parts = append(parts, plural(u.Commits, "commit", "commits")+" not merged")
	}
	return strings.Join(parts, " and ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// timedCleanups are the removals that wait for their time. After stop none begins.
type timedCleanups struct {
	mu      sync.Mutex
	stopped bool
	busy    sync.WaitGroup
	cancels []context.CancelFunc
}

// inBackground runs work that ends early when the removals are stopped.
func (t *timedCleanups) inBackground(work func(ctx context.Context)) {
	if !t.begin() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	t.cancels = append(t.cancels, cancel)
	if t.stopped {
		cancel()
	}
	t.mu.Unlock()
	go func() {
		defer t.busy.Done()
		defer cancel()
		work(ctx)
	}()
}

func (t *timedCleanups) begin() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.stopped {
		t.busy.Add(1)
	}
	return !t.stopped
}

func (t *timedCleanups) stop(limit time.Duration) bool {
	t.mu.Lock()
	t.stopped = true
	for _, cancel := range t.cancels {
		cancel()
	}
	t.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		t.busy.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return true
	case <-time.After(limit):
		return false
	}
}

// schedule marks a worktree `cleanup_scheduled` with a grace delay, so that the owner can look
// at it or set `autoDelete=false` before it is removed, if it is clean and merged. While somebody
// works in it, it gets a new time.
func (t *timedCleanups) schedule(st *store.Store, worktreeID string, delay time.Duration) {
	if st == nil || worktreeID == "" || delay <= 0 {
		return
	}
	ctx := domain.WithBackgroundOrigin(context.Background(), "Pipeline")
	wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: worktreeID})
	if err != nil || !wt.BoolProp("autoDelete") || wt.StringProp("status") == "removed" {
		return
	}
	_, _ = st.Patch(ctx, wt.Ref(), map[string]any{
		"status":      "cleanup_scheduled",
		"deleteAfter": time.Now().UTC().Add(delay).Format(time.RFC3339),
	})
	time.AfterFunc(delay, func() {
		if !t.begin() {
			return
		}
		defer t.busy.Done()
		fresh, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: worktreeID})
		if err != nil || !fresh.BoolProp("autoDelete") || fresh.StringProp("status") == "removed" {
			return
		}
		var busy errAtWork
		if _, err := CleanupWorktreeNow(ctx, st, worktreeID, false); errors.As(err, &busy) {
			t.schedule(st, worktreeID, max(delay, coordination.StillThere))
		}
	})
}

// StopCleanups begins no more removals of worktrees by itself, and waits for one that is under
// way, but only so long. One that takes longer is finished by the next cleanup. It ends
// FinishCommits too, and the next start of the daemon goes on with that.
func (e *Engine) StopCleanups(limit time.Duration) bool { return e.cleanups.stop(limit) }

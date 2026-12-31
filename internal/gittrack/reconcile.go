package gittrack

import (
	"cmp"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// ErrUntracked means the repo is not tracked: ignored, archived, deleted by the user, or nobody
// has worked in it yet.
var ErrUntracked = errors.New("repo is not tracked")

// Reconciler is the one place that turns git's real state into repo and worktree records.
// Running it again changes nothing unless git changed.
type Reconciler struct {
	mu      sync.Mutex
	store   *store.Store
	answers map[answerKey]mergeAnswer
	settled map[string]bool // links looked at before: true when they exist, false when the user removed them
}

// NewReconciler returns a reconciler that writes to st.
func NewReconciler(st *store.Store) *Reconciler {
	return &Reconciler{store: st, answers: map[answerKey]mergeAnswer{}, settled: map[string]bool{}}
}

// Request asks for one repo to be brought up to date.
type Request struct {
	Dir     string // any folder in the repo
	Track   bool   // start tracking the repo when it is new
	Force   bool   // the user asked: skip the ignore rules, and bring deleted records back
	Touches []Touch
}

// Synced is the state after a run.
type Synced struct {
	Repo      domain.Record
	Worktrees []domain.Record // all of the repo's worktrees that git still has
	Changed   int             // records written
}

// At is the worktree checked out at a path.
func (s Synced) At(path string) (domain.Record, bool) {
	path = canonical(path)
	for _, wt := range s.Worktrees {
		if wt.StringProp("path") == path {
			return wt, true
		}
	}
	return domain.Record{}, false
}

// Sync brings the records of one repo up to date and links them.
func (r *Reconciler) Sync(ctx context.Context, req Request) (Synced, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ctx = store.Automatic(ctx)
	common, err := commonDir(ctx, req.Dir)
	if err != nil {
		return Synced{}, err
	}
	pol := readPolicy(ctx, r.store)
	if !req.Force && (!pol.tracks() || strings.Contains(common+"/", "/.git/modules/")) {
		return Synced{}, ErrUntracked
	}
	list, err := listCheckouts(ctx, common)
	if err != nil {
		return Synced{}, err
	}
	heads, err := readRefs(ctx, common)
	if err != nil {
		return Synced{}, err
	}
	run := &repoRun{store: r.store, rec: r, now: time.Now(), req: req, pol: pol, common: common, list: list, refs: heads}
	return run.all(ctx)
}

// repoRun is one Sync.
type repoRun struct {
	store   *store.Store
	now     time.Time
	rec     *Reconciler
	req     Request
	pol     policy
	common  string
	list    []checkout
	refs    refs
	repo    domain.Record
	def     string // default branch
	isNew   bool
	changed int
}

func (run *repoRun) all(ctx context.Context) (Synced, error) {
	if err := run.syncRepo(ctx); err != nil {
		return Synced{}, err
	}
	linker := run.rec.linker(ctx, run.repo)
	if run.isNew || run.req.Force {
		if err := linker.linkRepoProjects(ctx, run.pol.makesProjects(), run.list); err != nil {
			return Synced{}, err
		}
	}
	live, gone, err := run.syncWorktrees(ctx)
	if err != nil {
		return Synced{}, err
	}
	for i := range live {
		linker.linkWorktree(ctx, live[i].rec)
	}
	for _, t := range run.req.Touches {
		linker.applyTouch(ctx, t, live)
	}
	for _, w := range slices.Concat(live, gone) {
		if w.becameMerged {
			linker.markLanesMerged(ctx, w.rec)
		}
		linker.settleWorkDone(ctx, w.rec, run.def)
	}
	out := Synced{Changed: run.changed + linker.written(), Repo: run.repo}
	for _, w := range live {
		if rec, err := run.store.Get(ctx, w.rec.Ref()); err == nil {
			out.Worktrees = append(out.Worktrees, rec)
		}
	}
	return out, ctx.Err()
}

func (run *repoRun) syncRepo(ctx context.Context) error {
	path := run.list[0].path
	if !run.req.Force && run.pol.ignores(path) {
		return ErrUntracked
	}
	st := run.store
	repos, err := st.List(ctx, domain.Query{Kind: "repo", IncludeArchived: true})
	if err != nil {
		return err
	}
	at := slices.IndexFunc(repos, func(rec domain.Record) bool { return canonical(rec.StringProp("path")) == path })
	ref := domain.Ref{Kind: "repo", ID: RepoID(path)}
	if at >= 0 {
		run.repo, ref = repos[at], repos[at].Ref()
		if !run.req.Force && (run.repo.StringProp("status") == "archived" || run.repo.BoolProp("archived")) {
			return ErrUntracked
		}
	} else if !run.req.Force {
		if deleted, err := st.WasDeleted(ctx, ref); err != nil || deleted || !run.req.Track {
			return cmp.Or(err, ErrUntracked)
		}
	}
	want := map[string]any{"path": path}
	run.isNew = run.repo.StringProp("trackedAt") == ""
	if run.isNew {
		want["trackedAt"] = run.stamp()
	}
	if run.repo.ID == "" {
		want["title"], want["status"] = filepath.Base(path), "active"
	} else if run.req.Force && run.repo.StringProp("status") == "archived" {
		want["status"] = "active"
	}
	if remote, err := newGitDir(run.common).run(ctx, "config", "--get", "remote.origin.url"); err == nil {
		want["remote"] = withoutPassword(remote)
	}
	run.def = run.refs.defaultBranch(run.list[0].branch)
	if hand := run.repo.StringProp("defaultBranch"); run.repo.StringProp("defaultBranchSetBy") == store.SetByHand && hand != "" {
		run.def = hand
	} else if run.def != "" {
		want["defaultBranch"], want["defaultBranchSetBy"] = run.def, store.SetByMabuchii
	}
	run.repo, err = run.write(ctx, ref, run.repo, want)
	return err
}

// synced is one worktree record after a run.
type synced struct {
	rec          domain.Record
	at           checkout
	created      bool
	becameMerged bool
}

func (run *repoRun) syncWorktrees(ctx context.Context) (live, gone []synced, err error) {
	all, err := run.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: true})
	if err != nil {
		return nil, nil, err
	}
	known := all[:0:0]
	for _, rec := range all {
		if rec.StringProp("repoId") == run.repo.ID {
			known = append(known, rec)
		}
	}
	present := map[string]bool{}
	for _, c := range run.list {
		if !c.bare && !(c.prunable && missing(c.path)) {
			present[c.path] = true
		}
	}
	used := map[string]bool{}
	for _, c := range run.list {
		if !present[c.path] || (!run.req.Force && run.pol.ignores(c.path)) {
			continue
		}
		rec, found := findRecord(known, used, present, c)
		if found {
			used[rec.ID] = true
		}
		w, err := run.syncWorktree(ctx, rec, c)
		if err != nil {
			return nil, nil, err
		}
		if w.rec.ID != "" {
			live = append(live, w)
		}
	}
	// What git no longer has stays as a record. Work that was not merged yet is still followed,
	// because a branch is often merged after its worktree is gone.
	followed := 0
	for _, rec := range known {
		if used[rec.ID] || present[canonical(rec.StringProp("path"))] && rec.StringProp("status") != "removed" {
			continue
		}
		want := map[string]any{}
		if rec.StringProp("status") != "removed" {
			want["status"], want["dirty"] = "removed", false
		}
		before := rec
		if !rec.BoolProp("merged") && rec.StringProp("headCommit") != "" && followed < 20 && run.now.Sub(rec.UpdatedAt) < 60*24*time.Hour {
			followed++
			head := run.refs.head(rec.StringProp("branch"))
			if head == "" {
				head = rec.StringProp("headCommit")
			}
			if newGitDir(run.common).ok(ctx, "cat-file", "-e", head+"^{commit}") {
				if err := run.mergeFacts(ctx, rec, rec.StringProp("branch"), head, want); err != nil {
					return nil, nil, err
				}
			}
		}
		if rec, err = run.write(ctx, rec.Ref(), rec, want); err != nil {
			return nil, nil, err
		}
		gone = append(gone, synced{rec: rec, becameMerged: rec.BoolProp("merged") && !before.BoolProp("merged")})
	}
	return live, gone, nil
}

// findRecord picks the record of a checkout: the same folder; or a removed worktree that came
// back with its branch; or one whose folder vanished while its branch shows up here (a move).
func findRecord(known []domain.Record, used, present map[string]bool, c checkout) (domain.Record, bool) {
	rules := []func(rec domain.Record, path string, removed bool) bool{
		func(_ domain.Record, path string, removed bool) bool { return !removed && path == c.path },
		func(rec domain.Record, path string, removed bool) bool {
			return removed && path == c.path && rec.StringProp("branch") == c.branch
		},
		func(rec domain.Record, path string, removed bool) bool {
			return !removed && !c.main && c.branch != "" && !present[path] && rec.StringProp("branch") == c.branch
		},
	}
	for _, matches := range rules {
		for _, rec := range known {
			if !used[rec.ID] && matches(rec, canonical(rec.StringProp("path")), rec.StringProp("status") == "removed") {
				return rec, true
			}
		}
	}
	return domain.Record{}, false
}

func (run *repoRun) syncWorktree(ctx context.Context, rec domain.Record, c checkout) (synced, error) {
	ref := rec.Ref()
	title := func(branch string) string {
		return fmt.Sprintf("%s (%s)", run.repo.Title(), cmp.Or(branch, "detached"))
	}
	want := map[string]any{"path": c.path, "branch": c.branch, "headCommit": c.head, "mainCheckout": c.main}
	created := rec.ID == ""
	if created {
		var err error
		if ref, err = run.freeID(ctx, c); err != nil || ref.ID == "" {
			return synced{}, err
		}
		want["title"], want["repoId"], want["status"], want["autoDelete"] = title(c.branch), run.repo.ID, "active", false
		want["workDone"], want["workDoneSetBy"] = false, store.SetByMabuchii
	} else {
		if old := rec.StringProp("branch"); old != c.branch && rec.Title() == title(old) {
			want["title"] = title(c.branch)
		}
		if rec.StringProp("status") == "removed" {
			want["status"] = "active"
		}
	}
	if base := rec.StringProp("baseBranch"); base == "" || !run.refs.has(base) {
		want["baseBranch"] = run.def
	}
	if dirty, err := isDirty(ctx, c.path); err == nil {
		want["dirty"] = dirty
	}
	if c.main {
		run.standing(ctx, rec, c, want)
	}
	if err := run.mergeFacts(ctx, rec, c.branch, c.head, want); err != nil {
		return synced{}, err
	}
	after, err := run.write(ctx, ref, rec, want)
	return synced{rec: after, at: c, created: created, becameMerged: after.BoolProp("merged") && !rec.BoolProp("merged")}, err
}

// standing adds how far the main folder is behind origin, and what is in the way. A git read that
// fails leaves the facts as they were.
func (run *repoRun) standing(ctx context.Context, rec domain.Record, c checkout, want map[string]any) {
	behind, why := 0, ""
	if to := run.refs.head("origin/" + run.def); c.branch == run.def && to != "" && to != c.head {
		held, err := ReadHeldBack(ctx, c.path, to)
		if err != nil {
			return
		}
		if behind = held.Behind(); behind > 0 {
			why = cmp.Or(held.Why(), rec.StringProp("moveOnError"))
		}
	}
	want["behind"], want["notMovedOn"] = behind, why
	if behind == 0 {
		want["moveOnError"] = ""
	}
}

// freeID gives a new worktree its ID. A folder can be used again for another branch, and the
// record of the earlier worktree stays, so the plain ID may be taken.
func (run *repoRun) freeID(ctx context.Context, c checkout) (domain.Ref, error) {
	for _, id := range []string{WorktreeID(c.path), WorktreeID(c.path + "\n" + c.branch), WorktreeID(c.path + "\n" + c.branch + "\n" + run.stamp())} {
		ref := domain.Ref{Kind: "worktree", ID: id}
		if _, err := run.store.Get(ctx, ref); err == nil {
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return domain.Ref{}, err
		}
		deleted, err := run.store.WasDeleted(ctx, ref)
		if err != nil || deleted && !run.req.Force {
			return domain.Ref{}, err // the user deleted this record: leave it deleted
		}
		return ref, nil
	}
	return domain.Ref{}, nil
}

// mergeFacts adds baseCommit, commitsAhead and the merged facts to want.
func (run *repoRun) mergeFacts(ctx context.Context, rec domain.Record, branch, head string, want map[string]any) error {
	byHand := rec.StringProp("mergedSetBy") == store.SetByHand
	set := func(merged bool, into, at string) {
		if !byHand {
			want["merged"], want["mergedInto"], want["mergedAt"], want["mergedSetBy"] = merged, into, at, store.SetByMabuchii
		}
	}
	var targets []target
	for _, name := range []string{run.def, "origin/" + run.def} {
		if h := run.refs.head(name); h != "" && !slices.ContainsFunc(targets, func(t target) bool { return t.head == h }) {
			targets = append(targets, target{name: name, head: h})
		}
	}
	zero := strings.Trim(head, "0") == ""
	if branch == run.def || zero || len(targets) == 0 {
		want["commitsAhead"], want["baseCommit"] = 0, ""
		set(false, "", "")
		return nil
	}
	wasMerged, wasAhead := false, 0
	if rec.StringProp("branch") == branch {
		wasMerged, wasAhead = rec.BoolProp("merged") && !byHand, rec.IntProp("commitsAhead")
		// The branch moved on. An old squash says nothing about the new commits, and commits
		// that were reset away were not merged.
		if old := rec.StringProp("headCommit"); old != head && (wasMerged || !run.landed(ctx, old, targets)) {
			wasAhead = 0
		}
	}
	q := mergeQuestion{common: run.common, branch: branch, head: head, targets: targets, wasMerged: wasMerged, wasAhead: wasAhead}
	a, err := run.rec.answer(ctx, q)
	if err != nil {
		return cmp.Or(ctx.Err(), nil) // a git read that fails leaves the facts as they were
	}
	want["commitsAhead"], want["baseCommit"] = a.ahead, a.base
	if branch == "" || !a.merged {
		set(false, "", "")
		return nil
	}
	at := ""
	switch {
	case rec.BoolProp("merged"):
		at = rec.StringProp("mergedAt")
		a.into = cmp.Or(rec.StringProp("mergedInto"), a.into)
	case !a.at.IsZero():
		at = a.at.Format(time.RFC3339)
	case rec.StringProp("headCommit") != "":
		at = run.stamp() // seen happening
	}
	set(true, a.into, at)
	return nil
}

func (run *repoRun) landed(ctx context.Context, commit string, targets []target) bool {
	return commit != "" && slices.ContainsFunc(targets, func(t target) bool {
		return newGitDir(run.common).ok(ctx, "merge-base", "--is-ancestor", commit, t.head)
	})
}

func missing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

func (r *Reconciler) answer(ctx context.Context, q mergeQuestion) (mergeAnswer, error) {
	key := q.key()
	if a, ok := r.answers[key]; ok {
		return a, nil
	}
	a, err := q.ask(ctx)
	if err == nil {
		if len(r.answers) > 2000 {
			clear(r.answers)
		}
		r.answers[key] = a
		// Asked again, the record will hold this answer, and it stays the same.
		r.answers[q.after(a).key()] = a
	}
	return a, err
}

// branchesMoved notes on the repo that a branch or a worktree is not where it was, for example after
// a fetch. No other record says so. Pages in other programs hear it as a change of the record.
func (r *Reconciler) branchesMoved(ctx context.Context, repo domain.Ref) error {
	_, err := r.store.SetProperty(store.Automatic(ctx), repo, "branchesMovedAt", time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func (run *repoRun) stamp() string { return run.now.UTC().Format(time.RFC3339) }

func (run *repoRun) write(ctx context.Context, ref domain.Ref, rec domain.Record, want map[string]any) (domain.Record, error) {
	after, wrote, err := writeChanges(ctx, run.store, ref, rec, want)
	if wrote {
		run.changed++
	}
	return after, err
}

// writeChanges stores the values that differ from rec, or creates the record.
func writeChanges(ctx context.Context, st *store.Store, ref domain.Ref, rec domain.Record, want map[string]any) (domain.Record, bool, error) {
	if rec.ID == "" {
		after, err := st.Create(ctx, ref.Kind, ref.ID, want)
		if err == nil {
			return after, true, nil
		}
		// Another process made it at the same time.
		if rec, err = st.Get(ctx, ref); err != nil {
			return domain.Record{}, false, err
		}
	}
	patch := map[string]any{}
	for k, v := range want {
		if old, ok := rec.Prop(k); !ok && v != "" || ok && fmt.Sprint(old) != fmt.Sprint(v) {
			patch[k] = v
		}
	}
	if len(patch) == 0 {
		return rec, false, nil
	}
	after, err := st.Patch(ctx, rec.Ref(), patch)
	return after, err == nil, err
}

// RepoID is the record ID of the repo at a path.
func RepoID(path string) string { return "repo-" + shortHash(path) }

// WorktreeID is the record ID of the worktree at a path.
func WorktreeID(path string) string { return "wt-" + shortHash(path) }

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}

// withoutPassword drops user:password@ from a web remote.
func withoutPassword(remote string) string {
	scheme, rest, ok := strings.Cut(remote, "://")
	if !ok || !strings.HasPrefix(scheme, "http") {
		return remote
	}
	host, path, _ := strings.Cut(rest, "/")
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	return scheme + "://" + host + "/" + path
}

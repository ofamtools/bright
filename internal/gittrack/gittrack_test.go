package gittrack

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// lab is a store and a throwaway git repo that tracking is allowed to see.
type lab struct {
	*testing.T
	st   *store.Store
	rec  *Reconciler
	dir  string
	repo string
}

func newLab(t *testing.T) *lab {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "MABUCHII_") || strings.HasPrefix(name, "MAB_") || strings.HasPrefix(name, "BRIGHT_") {
			t.Setenv(name, "")
			_ = os.Unsetenv(name)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := canonical(t.TempDir())
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	l := &lab{T: t, st: st, rec: NewReconciler(st), dir: dir, repo: filepath.Join(dir, "shop")}
	l.set("setting", store.GitIgnoreSetting, "value", "!"+dir)
	if err := os.Mkdir(l.repo, 0o755); err != nil {
		t.Fatal(err)
	}
	l.git(l.repo, "init", "-qb", "main")
	l.commit(l.repo, "readme", "one")
	return l
}

func (l *lab) git(dir string, args ...string) string {
	l.Helper()
	return l.gitEnv(nil, dir, args...)
}

func (l *lab) gitEnv(env []string, dir string, args ...string) string {
	l.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@localhost"}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		l.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (l *lab) commit(dir, file, text string) {
	l.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(text+"\n"), 0o644); err != nil {
		l.Fatal(err)
	}
	l.git(dir, "add", "-A")
	l.git(dir, "commit", "-qm", file+" "+text)
}

// worktree adds a worktree for a new branch and returns its path.
func (l *lab) worktree(branch string) string {
	l.Helper()
	path := filepath.Join(l.dir, "wt-"+branch)
	l.git(l.repo, "worktree", "add", "-q", "-b", branch, path)
	return path
}

func (l *lab) create(kind, id string, props map[string]any) domain.Ref {
	l.Helper()
	rec, err := l.st.Create(l.Context(), kind, id, props)
	if err != nil {
		l.Fatal(err)
	}
	return rec.Ref()
}

func (l *lab) set(kind, id, key string, value any) {
	l.Helper()
	if _, err := l.st.SetProperty(l.Context(), domain.Ref{Kind: kind, ID: id}, key, value); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) get(kind, id string) domain.Record {
	l.Helper()
	rec, err := l.st.Get(l.Context(), domain.Ref{Kind: kind, ID: id})
	if err != nil {
		l.Fatalf("%s %s: %v", kind, id, err)
	}
	return rec
}

func (l *lab) sync(touches ...Touch) {
	l.Helper()
	if _, err := l.rec.Sync(l.Context(), Request{Dir: l.repo, Track: true, Touches: touches}); err != nil {
		l.Fatal(err)
	}
}

func (l *lab) linked(from domain.Ref, to domain.Ref) bool {
	rels, err := l.st.Related(l.Context(), to, "")
	if err != nil {
		l.Fatal(err)
	}
	return slices.ContainsFunc(rels, func(r domain.Relation) bool { return r.From == from && r.Edge != "worktreeId" && r.Edge != "taskId" })
}

func (l *lab) facts(path string) string {
	l.Helper()
	wt := l.get("worktree", WorktreeID(path))
	return fmt.Sprintf("status=%s done=%v merged=%v into=%s ahead=%d", wt.StringProp("status"), wt.BoolProp("workDone"), wt.BoolProp("merged"), wt.StringProp("mergedInto"), wt.IntProp("commitsAhead"))
}

func (l *lab) wantFacts(path, want string) {
	l.Helper()
	if got := l.facts(path); got != want {
		l.Errorf("%s:\n got %s\nwant %s", filepath.Base(path), got, want)
	}
}

func TestParseTraceReadsOneCommand(t *testing.T) {
	events := `{"event":"start","argv":["git","commit","-m","x"]}
{"event":"def_param","param":"MABUCHII_PANE_ID","value":"pane-1"}
{"event":"def_param","param":"core.editor","value":"vi"}
not json
{"event":"data","value":"` + strings.Repeat("x", 3*maxTraceLine) + `"}
{"event":"def_repo","repo":1,"worktree":"/w/shop"}
{"event":"cmd_name","name":"commit","hierarchy":"commit"}
{"event":"exit","code":0}
{"event":"atexit","code":0}
`
	var got []Command
	parseTrace(strings.NewReader(events), func(c Command) { got = append(got, c) })
	if len(got) != 1 || got[0].verb() != "commit" || got[0].Dir != "/w/shop" || !got[0].changesRecords() || !got[0].startsTracking() || len(got[0].Env) != 1 || got[0].touch().Pane != "pane-1" {
		t.Fatalf("got %+v", got)
	}
	for line, want := range map[string]bool{
		"branch": false, "branch --show-current": false, "branch -vv": false, "branch new": true, "branch -D old": true,
		"worktree list": false, "worktree remove x": true, "status": false,
	} {
		argv := strings.Fields(line)
		if c := (Command{Name: argv[0], Argv: append([]string{"git"}, argv...), Dir: "/w"}); c.changesRecords() != want {
			t.Errorf("git %s: changesRecords = %v", line, !want)
		}
	}
}

func TestTouchPrefersMabVariables(t *testing.T) {
	c := Command{Env: map[string]string{
		"MABUCHII_PANE_ID": "pane-new", "MAB_PANE_ID": "pane-old", "MAB_LANE_ID": "lane-1", "MABUCHII_TASK_ID": "task-1", "MAB_RUN_ID": "run-1",
	}}
	if got := c.touch(); got.Pane != "pane-new" || got.Lane != "lane-1" || got.Task != "task-1" || got.Run != "run-1" {
		t.Errorf("got %+v", got)
	}
	vars := strings.Join(PaneEnv(nil, "/tmp/b-git.sock"), "\n")
	for name := range c.Env {
		if !strings.Contains(vars, name) {
			t.Errorf("git is not asked for %s", name)
		}
	}
}

// A pane runs plain git commands; the records and links follow by themselves.
func TestGitCommandsOfAPaneBecomeLinkedRecords(t *testing.T) {
	l := newLab(t)
	task := l.create("task", "task-1", map[string]any{"title": "Checkout"})
	lane := l.create("lane", "lane-1", map[string]any{"title": "Build", "laneStatus": "running", "paneId": "pane-1"})
	pane := l.create("pane", "pane-1", map[string]any{"title": "worker", "taskId": "task-1"})
	socketDir, err := os.MkdirTemp("/tmp", "bt") // a unix socket path must be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(socketDir)

	tracker := NewTracker(l.st, func(string) string { return "" }, func(err error) { t.Error(err) })
	socket := filepath.Join(socketDir, "b-git.sock")
	listener, err := Listen(socket, tracker.Command)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	tracker.Start(nil)
	defer tracker.Stop()

	env := append(PaneEnv(nil, socket), "MABUCHII_PANE_ID=pane-1")
	path := filepath.Join(l.dir, "wt-pay")
	l.gitEnv(env, l.repo, "worktree", "add", "-q", "-b", "pay", path)

	wt := domain.Ref{Kind: "worktree", ID: WorktreeID(path)}
	repo := domain.Ref{Kind: "repo", ID: RepoID(l.repo)}
	project := domain.Ref{Kind: "project", ID: "proj-shop"}
	deadline := time.Now().Add(10 * time.Second)
	links := [][2]domain.Ref{{pane, wt}, {task, wt}, {lane, wt}, {task, repo}, {lane, repo}, {repo, project}, {wt, project}}
	missing := func(link [2]domain.Ref) bool { return !l.linked(link[0], link[1]) }
	for (slices.ContainsFunc(links, missing) || l.get("lane", "lane-1").StringProp("branch") == "") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond) // they are written one after the other
	}
	for _, link := range links {
		if !l.linked(link[0], link[1]) {
			t.Errorf("no link %s to %s", link[0], link[1])
		}
	}
	rec := l.get("worktree", wt.ID)
	if rec.StringProp("repoId") != repo.ID || rec.StringProp("taskId") != "task-1" || rec.BoolProp("autoDelete") {
		t.Errorf("worktree %v", rec.Props)
	}
	if got := l.get("lane", "lane-1"); got.StringProp("worktreeId") != wt.ID || got.StringProp("branch") != "pay" {
		t.Errorf("lane %v", got.Props)
	}
}

func TestMergedComesFromGit(t *testing.T) {
	l := newLab(t)
	fresh, plain, forward := l.worktree("fresh"), l.worktree("plain"), l.worktree("forward")
	squash, rebased, dropped := l.worktree("squash"), l.worktree("rebased"), l.worktree("dropped")
	for _, path := range []string{plain, forward, squash, rebased, dropped} {
		l.commit(path, filepath.Base(path), "a")
	}
	l.commit(squash, "wt-squash", "b")
	lane := l.create("lane", "lane-1", map[string]any{"title": "Squash", "laneStatus": "review", "branch": "squash"})
	l.create("lane", "lane-2", map[string]any{"title": "Dropped", "laneStatus": "running", "branch": "dropped"})
	l.sync()
	l.wantFacts(fresh, "status=active done=false merged=false into= ahead=0")
	l.wantFacts(squash, "status=active done=false merged=false into= ahead=2")

	l.git(l.repo, "merge", "-q", "--ff-only", "forward")
	l.git(l.repo, "merge", "-q", "--no-ff", "-m", "merge plain", "plain")
	l.git(l.repo, "merge", "-q", "--squash", "squash")
	l.git(l.repo, "commit", "-qm", "squash (#1)")
	l.commit(l.repo, "wt-squash", "changed later")
	l.git(l.repo, "cherry-pick", "rebased")
	l.git(dropped, "reset", "-q", "--hard", "main")
	l.sync()
	const merged = "status=active done=true merged=true into=main "
	l.wantFacts(fresh, "status=active done=false merged=false into= ahead=0")
	l.wantFacts(forward, merged+"ahead=0")
	l.wantFacts(plain, merged+"ahead=0")
	l.wantFacts(squash, merged+"ahead=2")
	l.wantFacts(rebased, merged+"ahead=1")
	l.wantFacts(dropped, "status=active done=false merged=false into= ahead=0")
	if got := l.get(lane.Kind, lane.ID).StringProp("laneStatus"); got != "merged" {
		t.Errorf("lane of the squashed branch is %s, want merged", got)
	}
	if main := l.get("worktree", WorktreeID(l.repo)); main.BoolProp("merged") || main.BoolProp("workDone") {
		t.Errorf("the main checkout is neither merged nor done: %v", main.Props)
	}

	if again, err := l.rec.Sync(t.Context(), Request{Dir: l.repo}); err != nil || again.Changed != 0 {
		t.Errorf("nothing changed in git, but %d records were written (%v)", again.Changed, err)
	}

	// The same answers without having watched it happen.
	for _, wt := range []string{fresh, plain, forward, squash, rebased, dropped} {
		if err := l.st.Delete(l.Context(), domain.Ref{Kind: "worktree", ID: WorktreeID(wt)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := NewReconciler(l.st).Sync(t.Context(), Request{Dir: l.repo, Force: true}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{fresh: false, plain: true, forward: true, squash: true, rebased: true, dropped: false} {
		if got := l.get("worktree", WorktreeID(path)).BoolProp("merged"); got != want {
			t.Errorf("first look at %s: merged = %v", filepath.Base(path), got)
		}
	}
}

func TestWorkDoneFollowsLanesUntilSetByHand(t *testing.T) {
	l := newLab(t)
	path := l.worktree("pay")
	l.create("lane", "lane-1", map[string]any{"title": "Build", "laneStatus": "running", "branch": "pay"})
	l.sync()
	done := func() bool { return l.get("worktree", WorktreeID(path)).BoolProp("workDone") }
	l.set("lane", "lane-1", "laneStatus", "done")
	if err := l.rec.LaneChanged(t.Context(), "lane-1"); err != nil || !done() {
		t.Fatalf("lane done: workDone = %v, %v", done(), err)
	}
	l.set("worktree", WorktreeID(path), "workDone", false)
	l.sync()
	if done() {
		t.Error("a value set by hand was overwritten")
	}
}

func TestRemovedWorktreeKeepsItsRecord(t *testing.T) {
	l := newLab(t)
	path := l.worktree("pay")
	l.commit(path, "pay", "a")
	l.create("task", "task-1", map[string]any{"title": "Checkout"})
	l.create("pane", "pane-1", map[string]any{"title": "worker", "taskId": "task-1"})
	l.sync(Touch{Pane: "pane-1", Dir: path})
	l.git(l.repo, "worktree", "remove", path)
	l.sync()
	l.wantFacts(path, "status=removed done=false merged=false into= ahead=1")
	if !l.linked(domain.Ref{Kind: "task", ID: "task-1"}, domain.Ref{Kind: "worktree", ID: WorktreeID(path)}) {
		t.Error("the link to the task is gone")
	}
	// Merged after its worktree is gone.
	l.git(l.repo, "merge", "-q", "--no-ff", "-m", "merge pay", "pay")
	l.sync()
	l.wantFacts(path, "status=removed done=true merged=true into=main ahead=0")
	// The folder is used again for other work: the old record stays as it is.
	l.git(l.repo, "worktree", "add", "-q", "-b", "other", path)
	l.sync()
	l.wantFacts(path, "status=removed done=true merged=true into=main ahead=0")
	if got := l.get("worktree", WorktreeID(path+"\nother")).StringProp("status"); got != "active" {
		t.Errorf("new worktree in the same folder is %q", got)
	}
}

func TestIgnoredFoldersAreNotTracked(t *testing.T) {
	l := newLab(t)
	p := readPolicy(t.Context(), l.st)
	for path, want := range map[string]bool{
		l.repo: false, "/work/shop": false, "/private/tmp/x": true, "/Users/me/.claude/jobs/1/wt": true,
		"/work/shop/node_modules/lib": true, "/Users/me/go/pkg/mod/x@v1": true,
	} {
		if got := p.ignores(path); got != want {
			t.Errorf("ignores(%s) = %v", path, got)
		}
	}
	l.set("setting", store.GitIgnoreSetting, "value", l.repo)
	if _, err := l.rec.Sync(t.Context(), Request{Dir: l.repo, Track: true}); err != ErrUntracked {
		t.Errorf("sync of an ignored repo: %v", err)
	}
	if repos, _ := l.st.List(t.Context(), domain.Query{Kind: "repo"}); len(repos) != 0 {
		t.Errorf("recorded %v", repos)
	}
}

// A repo in one project gives that project to a pane in it. Shared by two, it gives none.
func TestRepoInTwoProjectsIsLinkedToBoth(t *testing.T) {
	for _, n := range []int{1, 2} {
		l := newLab(t)
		for i := range n {
			l.create("project", fmt.Sprintf("p%d", i), map[string]any{"title": fmt.Sprintf("P%d", i), "dirs": []string{l.repo}})
		}
		l.create("pane", "pane-1", map[string]any{"title": "worker"})
		l.sync(Touch{Pane: "pane-1", Dir: l.repo})
		if got := l.rec.projectsOf(t.Context(), domain.Ref{Kind: "repo", ID: RepoID(l.repo)}); len(got) != n {
			t.Errorf("%d projects: repo linked to %v", n, got)
		}
		res := domain.ResolveProject(l.get("pane", "pane-1"), domain.ProjectLookup{
			Project: func(id string) (domain.Record, bool) { return l.get("project", id), true },
			Record: func(ref domain.Ref) (domain.Record, bool) {
				rec, err := l.st.Get(context.Background(), ref)
				return rec, err == nil
			},
			InProject: func(ref domain.Ref) []domain.Record {
				var out []domain.Record
				for _, id := range l.rec.projectsOf(context.Background(), ref) {
					out = append(out, l.get("project", id))
				}
				return out
			},
		})
		if res.Assigned != (n == 1) {
			t.Errorf("%d projects: pane resolved to %q", n, res.Project.Title())
		}
	}
}

func TestRemovedLinkStaysRemoved(t *testing.T) {
	l := newLab(t)
	path := l.worktree("pay")
	task := l.create("task", "task-1", map[string]any{"title": "Checkout"})
	l.create("pane", "pane-1", map[string]any{"title": "worker", "taskId": "task-1"})
	touch := Touch{Pane: "pane-1", Dir: path}
	l.sync(touch)
	wt := domain.Ref{Kind: "worktree", ID: WorktreeID(path)}
	if err := l.st.Unrelate(t.Context(), task, EdgeHasArtifact, wt); err != nil {
		t.Fatal(err)
	}
	l.rec = NewReconciler(l.st) // also after a restart
	l.sync(touch)
	if l.linked(task, wt) {
		t.Error("the removed link came back")
	}
}

// A pane that runs several lanes says nothing about which one a worktree is for.
func TestOrchestratorPaneLinksNoLane(t *testing.T) {
	l := newLab(t)
	path := l.worktree("pay")
	pane := l.create("pane", "pane-1", map[string]any{"title": "boss", "laneId": "root"})
	for _, id := range []string{"root", "a", "b"} {
		lane := l.create("lane", id, map[string]any{"title": id, "laneStatus": "running", "orchestratorPaneId": "pane-1"})
		if _, err := l.st.Relate(t.Context(), pane, "orchestrates", lane, nil); err != nil {
			t.Fatal(err)
		}
	}
	l.sync(Touch{Pane: "pane-1", Dir: path, Made: true})
	for _, id := range []string{"root", "a", "b"} {
		if l.linked(domain.Ref{Kind: "lane", ID: id}, domain.Ref{Kind: "worktree", ID: WorktreeID(path)}) {
			t.Errorf("lane %s was linked by guesswork", id)
		}
	}
}

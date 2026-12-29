package dispatch

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue"
)

// releaseLab is a queue with three branches that a run took.
type releaseLab struct {
	*branchLab
	ids   map[string]string
	heads []string
	into  string
}

func newReleaseLab(t *testing.T) *releaseLab {
	l := &releaseLab{branchLab: newBranchLab(t), ids: map[string]string{}}
	l.into = filepath.Join(l.dir, "together")
	_, _ = l.d.Execute(t.Context(), "queue.add", map[string]any{"path": l.repo}) // makes the repo known
	repos, err := l.st.List(t.Context(), domain.Query{Kind: "repo"})
	if err != nil || len(repos) != 1 {
		t.Fatalf("%d repos, %v", len(repos), err)
	}
	l.make("queue", "basket", map[string]any{"title": "Basket", "repoId": repos[0].ID})
	l.make("run", "dry", map[string]any{"title": "Dry", "status": "running"})
	for _, name := range []string{"a", "b", "c"} {
		commit := l.commit(l.branch(name), name)
		l.ids[name], l.heads = "entry-"+name, append(l.heads, name+":"+commit)
		l.make("queue_entry", l.ids[name], map[string]any{
			"title": name, "queueId": "basket", "repoId": repos[0].ID, "branch": name, "commit": commit, "readyCommit": commit,
			"state": domain.EntryTaken, "runId": "dry",
		})
	}
	return l
}

func (l *releaseLab) make(kind, id string, props map[string]any) {
	l.Helper()
	if _, err := l.st.Create(l.Context(), kind, id, props); err != nil {
		l.Fatal(err)
	}
}

func (l *releaseLab) states() string {
	var all []string
	for _, name := range []string{"a", "b", "c"} {
		e, _ := l.st.Get(l.Context(), domain.Ref{Kind: "queue_entry", ID: l.ids[name]})
		all = append(all, e.StringProp("state"))
	}
	return strings.Join(all, " ")
}

func (l *releaseLab) push(commit any) map[string]any {
	return map[string]any{"path": l.into, "branches": "HEAD:main", "commit": commit, "tag": "v1.0.0", "runId": "dry"}
}

// TestWhatWasGivenBackDoesNotGoOut: until the push begins a person can give back, and after it nobody.
func TestWhatWasGivenBackDoesNotGoOut(t *testing.T) {
	l := newReleaseLab(t)
	before := l.git(l.bare, "rev-parse", "main")
	set, _ := l.do("branch.merge_set", map[string]any{"path": l.repo, "branches": l.heads, "into": l.into, "runId": "dry"})
	l.do("queue.give_back", map[string]any{"id": l.ids["b"], "reason": "Not this one"})
	l.refused("branch.push", l.push(set["commit"]), `begin again without it: "b"`)
	if now := l.git(l.bare, "rev-parse", "main"); now != before {
		t.Fatal("it went out")
	}

	set, _ = l.do("branch.merge_set", map[string]any{"path": l.repo, "branches": []string{l.heads[0], l.heads[2]}, "into": l.into, "runId": "dry"})
	// While the push is on its way: the hook of git runs in the middle of it.
	hook, seen := filepath.Join(l.repo, ".git", "hooks", "pre-push"), filepath.Join(l.dir, "seen")
	l.put(hook, "#!/bin/sh\ntouch "+seen+"\nwhile [ -e "+seen+" ]; do sleep 0.05; done\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	pushed := make(chan error, 1)
	go func() {
		_, err := l.d.Execute(t.Context(), "branch.push", l.push(set["commit"]))
		pushed <- err
	}()
	for {
		if _, err := os.Stat(seen); err == nil {
			break
		}
		select {
		case err := <-pushed:
			t.Fatalf("the push is over: %v", err)
		default:
		}
	}
	l.refused("queue.give_back", map[string]any{"id": l.ids["a"], "reason": "Too late"}, "is going out right now")
	_ = os.Remove(seen)
	if err := <-pushed; err != nil {
		t.Fatal(err)
	}
	l.do("queue.done", map[string]any{"branches": set["merged"], "runId": "dry"})
	if got := l.states(); got != "done given_back done" {
		t.Fatal(got)
	}
}

// TestOneThatLeftDoesNotHoldUpTheOthers is about saying what became of several.
func TestOneThatLeftDoesNotHoldUpTheOthers(t *testing.T) {
	l := newReleaseLab(t)
	l.do("queue.give_back", map[string]any{"id": l.ids["a"], "reason": "Not this one"})
	if _, err := l.st.Patch(t.Context(), domain.Ref{Kind: "queue_entry", ID: l.ids["b"]}, map[string]any{"state": domain.EntryClosed}); err != nil {
		t.Fatal(err)
	}
	l.refused("queue.done", map[string]any{"branches": []string{"a", "b", "c"}, "runId": "dry"}, `"b" is closed`)
	if got := l.states(); got != "done closed done" {
		t.Fatal(got)
	}
	if e, _ := l.st.Get(t.Context(), domain.Ref{Kind: "queue_entry", ID: l.ids["a"]}); !strings.Contains(e.StringProp("reason"), "too late, and went out all the same\nNot this one") {
		t.Fatalf("%q", e.StringProp("reason"))
	}
}

// TestOnlyABranchThatIsGoneIsGone: a disk that is away for a moment says nothing about it.
func TestOnlyABranchThatIsGoneIsGone(t *testing.T) {
	l := newReleaseLab(t)
	e, _ := l.st.Get(t.Context(), domain.Ref{Kind: "queue_entry", ID: l.ids["a"]})
	if err := os.Rename(l.repo, l.repo+"-away"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.d.BranchHead(t.Context(), e); err == nil || errors.Is(err, queue.ErrNoBranch) {
		t.Fatalf("%v", err)
	}
	if err := os.Rename(l.repo+"-away", l.repo); err != nil {
		t.Fatal(err)
	}
	l.git(l.repo, "update-ref", "-d", "refs/heads/a")
	if _, err := l.d.BranchHead(t.Context(), e); !errors.Is(err, queue.ErrNoBranch) {
		t.Fatalf("%v", err)
	}
	set, message := l.do("branch.merge_set", map[string]any{"path": l.repo, "branches": l.heads, "into": l.into, "runId": "dry"})
	if set["answer"] != "merged" || !slices.Equal(set["clashed"].([]string), []string{"a"}) || !strings.Contains(message, `Left out: a: there is no branch "a"`) {
		t.Fatalf("%v, %s", set, message)
	}
}

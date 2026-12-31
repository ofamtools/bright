package dispatch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue"
	"ofam.dev/mabuchii/internal/store"
)

// TestAQueueOfBranches goes the way of two branches through the actions, in a real repo.
func TestAQueueOfBranches(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MABUCHII_PANE_ID", "")
	t.Setenv("MABUCHII_RUN_ID", "")
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	n := 0
	commit := func() string {
		n++ // two that are the same in everything are one commit
		git("commit", "-q", "--allow-empty", "-m", fmt.Sprint(n))
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "main")
	commit()
	git("switch", "-q", "-c", "sock")
	first := commit()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d := New(st, catalog.NewDefault(), nil, nil)
	do := func(id string, args map[string]any) map[string]any {
		t.Helper()
		res, err := d.Execute(ctx, id, args)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		data, _ := res.Data.(map[string]any)
		return data
	}
	refused := func(id string, args map[string]any, why string) {
		t.Helper()
		if _, err := d.Execute(ctx, id, args); err == nil || !strings.Contains(err.Error(), why) {
			t.Fatalf("%s answers %v, want %q", id, err, why)
		}
	}
	state := func(id string) string {
		e, _ := st.Get(ctx, domain.Ref{Kind: "queue_entry", ID: id})
		return e.StringProp("state")
	}
	refused("queue.add", map[string]any{"path": repo}, "has no queue")
	repos, _ := st.List(ctx, domain.Query{Kind: "repo"})
	if len(repos) != 1 {
		t.Fatalf("%d repos", len(repos))
	}
	if _, err := st.Create(ctx, "queue", "basket", map[string]any{"title": "Basket", "repoId": repos[0].ID}); err != nil {
		t.Fatal(err)
	}

	if _, err := st.Patch(ctx, repos[0].Ref(), map[string]any{"defaultBranch": "main"}); err != nil {
		t.Fatal(err)
	}
	refused("queue.add", map[string]any{"path": repo, "branch": "main"}, "cannot be handed in")

	// Nothing has to be named: queue, branch and commit are those of the folder.
	// A handoff file placed inside the repo is rejected unless allowDirty is set.
	if err := os.WriteFile(filepath.Join(repo, "open.txt"), []byte("The heel is\nnot tested.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("queue.add", map[string]any{"path": repo, "handoff": "open.txt"}, "inside the repo")
	res, err := d.Execute(ctx, "queue.add", map[string]any{"path": repo, "handoff": "open.txt", "allowDirty": true})
	if err != nil || len(res.Warnings) != 1 {
		t.Fatalf("%v, warnings %q", err, res.Warnings)
	}
	if err := os.Remove(filepath.Join(repo, "open.txt")); err != nil {
		t.Fatal(err)
	}
	sock := res.Data.(map[string]any)["entryId"].(string)
	if e, _ := st.Get(ctx, domain.Ref{Kind: "queue_entry", ID: sock}); e.StringProp("branch") != "sock" || e.StringProp("commit") != first || e.StringProp("queueId") != "basket" || e.StringProp("handoff") != "The heel is\nnot tested." {
		t.Fatalf("%v", e.Props)
	}

	base := git("rev-parse", "main")
	refused("queue.use_commit", map[string]any{"id": sock, "commit": base}, "does not come after")
	second := commit()
	git("switch", "-q", "main")
	refused("queue.use_commit", map[string]any{"id": sock, "commit": commit()}, "is not on the branch")
	do("queue.use_commit", map[string]any{"id": sock, "commit": second[:10]})

	git("switch", "-q", "-c", "shirt", "sock")
	third := commit()
	shirt := do("queue.add", map[string]any{"path": repo})["entryId"].(string)
	for id, commit := range map[string]string{sock: second, shirt: third} {
		if _, err := st.Patch(ctx, domain.Ref{Kind: "queue_entry", ID: id}, map[string]any{"state": domain.EntryReady, "readyCommit": commit}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Create(ctx, "run", "dry", map[string]any{"title": "Dry", "status": "running"}); err != nil {
		t.Fatal(err)
	}
	res, err = d.Execute(ctx, "queue.take", map[string]any{"id": "basket", "runId": "dry"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Data.(queue.Taken); !slices.Equal(got.Branches, []string{"sock", "shirt"}) || !slices.Equal(got.Commits, []string{second, third}) {
		t.Fatalf("%+v", got)
	}

	// Lists come as Go values, as text, and empty.
	do("queue.put_back", map[string]any{"branches": []any{}, "runId": "dry"})
	do("queue.put_back", map[string]any{"branches": "", "runId": "dry"})
	refused("queue.done", map[string]any{"branches": `["coat"]`, "runId": "dry"}, `"coat"`)
	refused("queue.done", nil, "say which entry")
	if state(sock) != domain.EntryTaken || state(shirt) != domain.EntryTaken {
		t.Fatal("a list without these branches changed them")
	}
	do("queue.put_back", map[string]any{"branches": []struct {
		Branch string `json:"branch"`
	}{{"shirt"}}, "runId": "dry", "reason": "It clashes"})
	do("queue.done", map[string]any{"branches": `["sock"]`, "runId": "dry"})
	if state(sock) != domain.EntryDone || state(shirt) != domain.EntryGettingReady {
		t.Fatalf("sock is %s, shirt is %s", state(sock), state(shirt))
	}

	// The step that put it back runs again and is no retry. Naming only the entry is one.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "queue_entry", ID: shirt}, map[string]any{"state": domain.EntryWaitsForYou, "clashTries": 9}); err != nil {
		t.Fatal(err)
	}
	do("queue.put_back", map[string]any{"branches": `["shirt"]`, "runId": "dry", "reason": "It clashes"})
	if state(shirt) != domain.EntryWaitsForYou {
		t.Fatalf("shirt is %s after the same step again", state(shirt))
	}
	do("queue.put_back", map[string]any{"id": shirt})
	if state(shirt) != domain.EntryGettingReady {
		t.Fatalf("shirt is %s after a retry", state(shirt))
	}
	refused("queue.give_back", map[string]any{"id": shirt, "reason": "Torn", "tries": "often"}, "a list such as")
	refused("queue.close", map[string]any{"id": sock}, "is done")
}

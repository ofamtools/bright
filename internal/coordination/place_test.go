package coordination

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestEveryOpenLaneIsOnABoard(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	add := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Upsert(t.Context(), kind, id, props); err != nil {
			t.Fatal(err)
		}
	}
	lane := func(id, status, parent string, props map[string]any) {
		t.Helper()
		all := map[string]any{"title": "Lane " + id, "laneStatus": status, "parentId": parent}
		for k, v := range props {
			all[k] = v
		}
		add("lane", id, all)
	}
	add("repo", "shop", map[string]any{"title": "shop", "path": "/code/shop/main"})
	add("repo", "books", map[string]any{"title": "books", "path": "/code/books"})
	add("project", "one", map[string]any{"title": "One", "cwd": "/code/shop"})
	add("project", "both", map[string]any{"title": "Both", "dirs": []string{"/code/shop/main", "/code/books"}})
	add("pane", "gone", map[string]any{"title": "gone", "runStatus": "exited", "cwd": "/code/shop/main/internal"})
	add("task", "above", map[string]any{"title": "above", "cwd": "/code/books"})
	add("task", "t", map[string]any{"title": "t", "parentId": "above"})

	lane("plan", "planned", "", map[string]any{"paneId": "gone"})
	lane("part-1", "planned", "plan", nil)
	lane("part-2", "planned", "plan", nil)
	lane("deep", "planned", "part-1", nil)
	lane("busy", "review", "plan", nil) // in another group than its parent
	lane("over", "planned", "", nil)    // only its child has a pane
	lane("under", "planned", "over", map[string]any{"paneId": "gone"})
	lane("by-task", "planned", "", map[string]any{"taskId": "t"})
	lane("by-project", "planned", "", map[string]any{"projectId": "one"})
	lane("unclear", "planned", "", map[string]any{"projectId": "both"})
	lane("nothing", "planned", "", nil)
	lane("ring-1", "planned", "ring-2", nil)
	lane("ring-2", "planned", "ring-1", nil)
	lane("dropped", "cancelled", "", nil)
	for i := range 11 {
		lane(fmt.Sprintf("done-%02d", i), "done", "", map[string]any{"paneId": "gone"})
	}

	recs, err := Load(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	boards := recs.Busy()
	got := map[string][]string{}
	for _, b := range boards {
		for _, it := range b.Items {
			if it.Group != domain.WorkDone {
				got[b.RepoID] = append(got[b.RepoID], strings.TrimSpace(fmt.Sprintf("%s%s %s", strings.Repeat(">", it.Depth), it.LaneID, it.Parent)))
			}
		}
	}
	if i := slices.Index(got["shop"], "plan"); i < 0 || !slices.Equal(got["shop"][i:i+4], []string{"plan", ">part-1", ">>deep", ">part-2"}) {
		t.Errorf("the plan is not a tree: %v", got["shop"])
	}
	for repo, want := range map[string][]string{
		"shop":        {"plan", ">part-1", ">>deep", ">part-2", "busy Lane plan", "over", ">under", "by-project"},
		"books":       {"by-task"},
		domain.NoRepo: {"unclear", "nothing", "ring-1 Lane ring-2", "ring-2 Lane ring-1"},
	} {
		if repo == domain.NoRepo { // the two rings: one is below the other
			want = []string{"unclear", "nothing", "ring"}
			got[repo] = slices.DeleteFunc(got[repo], func(s string) bool { return strings.HasPrefix(s, ">ring") })
			for i, s := range got[repo] {
				if strings.HasPrefix(s, "ring") {
					got[repo][i] = "ring"
				}
			}
		}
		slices.Sort(got[repo])
		slices.Sort(want)
		if !slices.Equal(got[repo], want) {
			t.Errorf("%s has %v, want %v", repo, got[repo], want)
		}
	}
	if last := boards[len(boards)-1]; last.RepoID != domain.NoRepo {
		t.Errorf("the last tab is %s", last.Repo)
	}
	if n := recs.Homeless(); n != 4 {
		t.Errorf("%d lanes without a repo, want 4", n)
	}
	shop := boards[slices.IndexFunc(boards, func(b domain.WorkBoard) bool { return b.RepoID == "shop" })]
	if text := shop.Table(); !strings.Contains(text, "Done in the last day (8 of 11)") || strings.Contains(text, "done-00") {
		t.Errorf("finished work is left out without a word:\n%s", text)
	}
}

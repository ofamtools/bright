package flatbranches

import (
	"cmp"
	"os"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

// Place describes the resolved active repo and its live worktree folders.
type Place struct {
	Repo, Name, Path string
	Number, Of       int
	Folder           string
	IDs, Folders     map[string]string
	Problem          string
}

// ResolveRepo picks the target repo from repos/trees given ask hints and a dir->(repo,tree) resolver.
func ResolveRepo(repos, trees []domain.Record, repoID, dir, aboutDir string, step int, findDir func(string) (domain.Record, domain.Record, bool)) (out Place) {
	if len(repos) == 0 {
		return out
	}
	slices.SortFunc(repos, func(x, y domain.Record) int {
		return cmp.Or(strings.Compare(strings.ToLower(x.Title()), strings.ToLower(y.Title())), strings.Compare(x.ID, y.ID))
	})
	slices.SortStableFunc(trees, func(x, y domain.Record) int { return y.UpdatedAt.Compare(x.UpdatedAt) })
	number := func(id string) int { return slices.IndexFunc(repos, func(r domain.Record) bool { return r.ID == id }) }
	folder := func(d string) int {
		if d == "" {
			return -1
		}
		repo, tree, _ := findDir(d)
		out.Folder = cmp.Or(tree.StringProp("path"), repo.StringProp("path"))
		return number(repo.ID)
	}
	at := number(repoID)
	if at >= 0 {
		if folder(dir) != at {
			out.Folder = ""
		}
	} else if at = folder(dir); at < 0 {
		at = folder(aboutDir)
	}
	if at < 0 {
		here, _ := os.Getwd()
		at = folder(here)
	}
	if at < 0 && len(trees) > 0 {
		at = number(trees[0].StringProp("repoId"))
	}
	at = max(0, at)
	if step != 0 {
		at, out.Folder = ((at+step)%len(repos)+len(repos))%len(repos), ""
	}
	repo := repos[at]
	out.Repo, out.Name, out.Path, out.Number, out.Of = repo.ID, repo.Title(), repo.StringProp("path"), at+1, len(repos)
	out.Folder = cmp.Or(out.Folder, out.Path)
	out.IDs, out.Folders = map[string]string{}, map[string]string{}
	for _, wt := range trees {
		branch, status := wt.StringProp("branch"), wt.StringProp("status")
		if wt.StringProp("repoId") == repo.ID && branch != "" && status != "removed" && status != "pruned" && out.IDs[branch] == "" {
			out.IDs[branch], out.Folders[branch] = wt.ID, wt.StringProp("path")
		}
	}
	return out
}

// PickerItems returns the page-picker entries for Compare and Branches.
func PickerItems(showCompare, showFlat bool, compareBadge string) []picker.Item {
	var out []picker.Item
	if showCompare {
		out = append(out, picker.Item{
			ID: "page:branches", Label: "⑃ Compare (Commits & Branch Graph)", Badge: cmp.Or(compareBadge, "page"),
			Detail: "Walk along the commits, compare branches, and see the files between two points", Color: "blue",
		})
	}
	if showFlat {
		out = append(out, picker.Item{
			ID: "page:flat_branches", Label: "⎇ Branches (Local & Remote Branch List)", Badge: "page",
			Detail: "Inspect local and remote branches in a flat list with Local, Remote, and Both filters", Color: "cyan",
		})
	}
	return out
}

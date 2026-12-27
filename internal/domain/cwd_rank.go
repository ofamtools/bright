package domain

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// CwdCandidate represents one working directory choice with its project membership
// and historical usage frequency/recency signals.
type CwdCandidate struct {
	Path             string
	Title            string
	Description      string
	DirID            string
	ProjectIDs       []string
	InProject        bool
	IsProjectDefault bool
	UseCount         int
	LastUsed         time.Time
}

// BuildCwdCandidates gathers all known working directories from projects, dir records,
// live/stored panes, worktrees, tasks, and optional extra paths, then ranks them so that:
//  1. Directories belonging to selectedProjectID come first.
//  2. Within each group (selected project vs other), the most recently used directory
//     is placed first (index 0), and the remaining directories are ordered by most often
//     used descending (breaking ties by most recent, project default, then path).
func BuildCwdCandidates(
	selectedProjectID string,
	projects, dirs, panes, worktrees, tasks []Record,
	rels []Relation,
	extraPaths ...string,
) []CwdCandidate {
	selectedProjectID = strings.TrimSpace(selectedProjectID)
	byPath := map[string]*CwdCandidate{}

	cleanPath := func(raw string) string {
		s := strings.TrimSpace(ResolveCwd(raw))
		if s == "" {
			return ""
		}
		return filepath.Clean(s)
	}

	ensure := func(raw string) *CwdCandidate {
		p := cleanPath(raw)
		if p == "" {
			return nil
		}
		if existing, ok := byPath[p]; ok {
			return existing
		}
		title := filepath.Base(p)
		if title == "" || title == "." || title == string(filepath.Separator) {
			title = p
		}
		c := &CwdCandidate{Path: p, Title: title}
		byPath[p] = c
		return c
	}

	addProject := func(c *CwdCandidate, pid string) {
		pid = strings.TrimSpace(pid)
		if c == nil || pid == "" {
			return
		}
		if !slices.Contains(c.ProjectIDs, pid) {
			c.ProjectIDs = append(c.ProjectIDs, pid)
		}
		if selectedProjectID != "" && pid == selectedProjectID {
			c.InProject = true
		}
	}

	// Map dir/worktree/pane IDs linked to projects via relation edges.
	refProjects := map[Ref][]string{}
	for _, rel := range rels {
		if rel.Edge != "in_project" && rel.Edge != "projectId" {
			continue
		}
		var pid string
		var item Ref
		switch {
		case rel.To.Kind == "project":
			pid, item = rel.To.ID, rel.From
		case rel.From.Kind == "project":
			pid, item = rel.From.ID, rel.To
		default:
			continue
		}
		if pid != "" && item.Kind != "" && item.ID != "" && !slices.Contains(refProjects[item], pid) {
			refProjects[item] = append(refProjects[item], pid)
		}
	}

	// 1. Projects (`cwd` and `dirs`).
	for _, proj := range projects {
		if proj.BoolProp("archived") {
			continue
		}
		if cwd := proj.StringProp("cwd"); cwd != "" {
			if c := ensure(cwd); c != nil {
				addProject(c, proj.ID)
				if selectedProjectID != "" && proj.ID == selectedProjectID {
					c.IsProjectDefault = true
				}
			}
		}
		for _, d := range Strings(proj.Props["dirs"]) {
			if c := ensure(d); c != nil {
				addProject(c, proj.ID)
			}
		}
	}

	// 2. Dir records (stored title, description, project links, useCount, lastUsedAt).
	for _, d := range dirs {
		if d.BoolProp("archived") {
			continue
		}
		c := ensure(d.StringProp("path"))
		if c == nil {
			continue
		}
		c.DirID = d.ID
		if title := strings.TrimSpace(d.StringProp("title")); title != "" {
			c.Title = title
		}
		if desc := strings.TrimSpace(d.StringProp("description")); desc != "" {
			c.Description = desc
		}
		addProject(c, d.StringProp("projectId"))
		for _, pid := range refProjects[d.Ref()] {
			addProject(c, pid)
		}
		if uc := d.IntProp("useCount"); uc > c.UseCount {
			c.UseCount = uc
		}
		if ts := parseTimestamp(d.StringProp("lastUsedAt")); ts.After(c.LastUsed) {
			c.LastUsed = ts
		}
	}

	// 3. Worktrees (path + project links).
	for _, wt := range worktrees {
		if wt.BoolProp("archived") {
			continue
		}
		c := ensure(wt.StringProp("path"))
		if c == nil {
			continue
		}
		addProject(c, wt.StringProp("projectId"))
		for _, pid := range refProjects[wt.Ref()] {
			addProject(c, pid)
		}
	}

	// 4. Panes (usage frequency & recency signals + project links).
	paneCounts := map[string]int{}
	paneLast := map[string]time.Time{}
	seenPanes := map[string]bool{}
	for _, pane := range panes {
		if pane.ID != "" {
			if seenPanes[pane.ID] {
				continue
			}
			seenPanes[pane.ID] = true
		}
		c := ensure(pane.StringProp("cwd"))
		if c == nil {
			continue
		}
		paneCounts[c.Path]++
		ts := pane.UpdatedAt
		if pane.CreatedAt.After(ts) {
			ts = pane.CreatedAt
		}
		if ts.After(paneLast[c.Path]) {
			paneLast[c.Path] = ts
		}
		addProject(c, pane.StringProp("projectId"))
		for _, pid := range refProjects[pane.Ref()] {
			addProject(c, pid)
		}
	}
	for p, cnt := range paneCounts {
		if c := byPath[p]; c != nil {
			if cnt > c.UseCount {
				c.UseCount = cnt
			}
			if ts := paneLast[p]; ts.After(c.LastUsed) {
				c.LastUsed = ts
			}
		}
	}

	// 5. Tasks (explicit cwd overrides).
	for _, tk := range tasks {
		if tk.BoolProp("archived") {
			continue
		}
		c := ensure(tk.StringProp("cwd"))
		if c == nil {
			continue
		}
		addProject(c, tk.StringProp("projectId"))
		for _, pid := range refProjects[tk.Ref()] {
			addProject(c, pid)
		}
	}

	// 6. Explicit extra paths (e.g. preset cwd or process cwd).
	for _, raw := range extraPaths {
		_ = ensure(raw)
	}

	// Fallback to process working directory if no directories exist at all.
	if len(byPath) == 0 {
		if wd, err := os.Getwd(); err == nil && strings.TrimSpace(wd) != "" {
			_ = ensure(wd)
		}
	}

	list := make([]CwdCandidate, 0, len(byPath))
	for _, c := range byPath {
		sort.Strings(c.ProjectIDs)
		list = append(list, *c)
	}
	return RankCwdCandidates(list)
}

// RankCwdCandidates orders directories with selected-project dirs first, and within each
// group puts the most recently used directory first followed by the rest ordered by
// most often used descending.
func RankCwdCandidates(in []CwdCandidate) []CwdCandidate {
	if len(in) == 0 {
		return nil
	}
	var inProj, other []CwdCandidate
	for _, c := range in {
		if c.InProject {
			inProj = append(inProj, c)
		} else {
			other = append(other, c)
		}
	}
	rankGroup := func(group []CwdCandidate) []CwdCandidate {
		if len(group) <= 1 {
			return group
		}
		// Find the single best 1st item: most recently used (when any has a LastUsed timestamp),
		// falling back to project default, highest use count, then path.
		bestIdx := 0
		for i := 1; i < len(group); i++ {
			if betterFirstCwd(group[i], group[bestIdx]) {
				bestIdx = i
			}
		}
		first := group[bestIdx]
		rest := make([]CwdCandidate, 0, len(group)-1)
		for i, c := range group {
			if i != bestIdx {
				rest = append(rest, c)
			}
		}
		// Remaining items: most often used descending, then most recent, project default, then path.
		sort.SliceStable(rest, func(i, j int) bool {
			return betterFrequentCwd(rest[i], rest[j])
		})
		return append([]CwdCandidate{first}, rest...)
	}

	out := make([]CwdCandidate, 0, len(in))
	out = append(out, rankGroup(inProj)...)
	out = append(out, rankGroup(other)...)
	return out
}

func betterFirstCwd(a, b CwdCandidate) bool {
	if !a.LastUsed.Equal(b.LastUsed) {
		return a.LastUsed.After(b.LastUsed)
	}
	if a.IsProjectDefault != b.IsProjectDefault {
		return a.IsProjectDefault
	}
	if a.UseCount != b.UseCount {
		return a.UseCount > b.UseCount
	}
	return cmp.Compare(a.Path, b.Path) < 0
}

func betterFrequentCwd(a, b CwdCandidate) bool {
	if a.UseCount != b.UseCount {
		return a.UseCount > b.UseCount
	}
	if !a.LastUsed.Equal(b.LastUsed) {
		return a.LastUsed.After(b.LastUsed)
	}
	if a.IsProjectDefault != b.IsProjectDefault {
		return a.IsProjectDefault
	}
	return cmp.Compare(a.Path, b.Path) < 0
}

func parseTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

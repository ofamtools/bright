package domain

import (
	"slices"
	"testing"
)

func TestScopeParseRecord(t *testing.T) {
	rec := Record{
		ID:   "scope-auth",
		Kind: "scope",
		Props: map[string]any{
			"title":       "Auth Workspace",
			"description": "OAuth & token refresh work",
			"icon":        "⚡",
			"color":       "cyan",
			"projectIds":  []any{"proj-auth", "proj-api", "proj-auth"},
			"taskIds":     "task-1, task-2, task-1",
			"paneIds":     []string{"pane-1"},
			"sidePaneIds": []any{"pane-side-1"},
			"tags":        []any{"#security", "auth", "Security"},
			"layout":      "columns",
			"filterQuery": "oauth",
			"defaultPage": "feed",
			"active":      true,
			"pinned":      true,
		},
	}

	spec := ParseScope(rec)
	if spec.ID != "scope-auth" || spec.Title != "Auth Workspace" {
		t.Fatalf("unexpected id/title: %+v", spec)
	}
	if spec.Description != "OAuth & token refresh work" || spec.Icon != "⚡" || spec.Color != "cyan" {
		t.Fatalf("unexpected display fields: %+v", spec)
	}
	if !slices.Equal(spec.ProjectIDs, []string{"proj-auth", "proj-api"}) {
		t.Errorf("ProjectIDs = %v, want [proj-auth proj-api]", spec.ProjectIDs)
	}
	if !slices.Equal(spec.TaskIDs, []string{"task-1", "task-2"}) {
		t.Errorf("TaskIDs = %v, want [task-1 task-2]", spec.TaskIDs)
	}
	if !slices.Equal(spec.PaneIDs, []string{"pane-1"}) || !slices.Equal(spec.SidePaneIDs, []string{"pane-side-1"}) {
		t.Errorf("PaneIDs=%v SidePaneIDs=%v", spec.PaneIDs, spec.SidePaneIDs)
	}
	if !slices.Equal(spec.AllPaneIDs(), []string{"pane-1", "pane-side-1"}) {
		t.Errorf("AllPaneIDs = %v", spec.AllPaneIDs())
	}
	if !slices.Equal(spec.Tags, []string{"auth", "security"}) {
		t.Errorf("Tags = %v, want [auth security]", spec.Tags)
	}
	if spec.Layout != "columns" || spec.FilterQuery != "oauth" || spec.DefaultPage != "feed" {
		t.Errorf("workspace props mismatch: %+v", spec)
	}
	if !spec.Active || !spec.Pinned {
		t.Errorf("Active=%v Pinned=%v, want both true", spec.Active, spec.Pinned)
	}
	if spec.BoundCount() != 8 {
		t.Errorf("BoundCount = %d, want 8", spec.BoundCount())
	}
	if !spec.ContainsRef(Ref{Kind: "project", ID: "proj-auth"}) ||
		!spec.ContainsRef(Ref{Kind: "task", ID: "task-2"}) ||
		!spec.ContainsRef(Ref{Kind: "pane", ID: "pane-side-1"}) ||
		spec.ContainsRef(Ref{Kind: "pane", ID: "pane-missing"}) {
		t.Errorf("ContainsRef mismatch for %+v", spec)
	}

	// Defaults when icon/color are omitted.
	minimal := ParseScope(Record{ID: "scope-min", Kind: "scope", Props: map[string]any{"title": "Minimal"}})
	if minimal.Icon != DefaultScopeIcon || minimal.Color != DefaultScopeColor {
		t.Errorf("defaults = (%q, %q), want (%q, %q)", minimal.Icon, minimal.Color, DefaultScopeIcon, DefaultScopeColor)
	}
	if !minimal.IsEmpty() {
		t.Errorf("expected minimal scope with no bindings/query to report IsEmpty()=true")
	}
}

func TestScopeMatchesRecord(t *testing.T) {
	unrelated := Record{ID: "task-99", Kind: "task", Props: map[string]any{"title": "Unrelated chores"}}

	// 1. Empty or inactive scope matches everything.
	if !ScopeMatchesRecord(ScopeSpec{}, unrelated, nil, nil) {
		t.Fatalf("empty scope must match everything")
	}
	inactive := ScopeSpec{ID: "s-1", Active: false, ProjectIDs: []string{"proj-a"}}
	if !ScopeMatchesRecord(inactive, unrelated, nil, nil) {
		t.Fatalf("inactive scope must match everything")
	}
	activeEmpty := ScopeSpec{ID: "s-empty", Active: true}
	if !ScopeMatchesRecord(activeEmpty, unrelated, nil, nil) {
		t.Fatalf("active scope with zero constraints must match everything")
	}

	// 2. Active scope with bound projects, tasks, panes, sidePanes, and tags.
	scope := ScopeSpec{
		ID:          "scope-core",
		Active:      true,
		ProjectIDs:  []string{"proj-a"},
		TaskIDs:     []string{"task-1"},
		PaneIDs:     []string{"pane-1"},
		SidePaneIDs: []string{"pane-side"},
		Tags:        []string{"urgent"},
	}

	cases := []struct {
		name           string
		rec            Record
		linkedProjects []string
		linkedTasks    []string
		want           bool
	}{
		{
			name: "scope matches itself",
			rec:  Record{ID: "scope-core", Kind: "scope", Props: map[string]any{"title": "Core"}},
			want: true,
		},
		{
			name: "direct project match",
			rec:  Record{ID: "proj-a", Kind: "project", Props: map[string]any{"title": "Alpha"}},
			want: true,
		},
		{
			name: "record projectId prop match",
			rec:  Record{ID: "doc-1", Kind: "document", Props: map[string]any{"title": "Spec", "projectId": "proj-a"}},
			want: true,
		},
		{
			name:           "record linkedProjects match",
			rec:            Record{ID: "link-1", Kind: "link", Props: map[string]any{"title": "API docs"}},
			linkedProjects: []string{"proj-other", "proj-a"},
			want:           true,
		},
		{
			name: "direct task match",
			rec:  Record{ID: "task-1", Kind: "task", Props: map[string]any{"title": "Ship scope"}},
			want: true,
		},
		{
			name: "subtask of scoped task matches",
			rec:  Record{ID: "task-1-sub", Kind: "task", Props: map[string]any{"title": "Subtask", "parentId": "task-1"}},
			want: true,
		},
		{
			name:        "artifact via linkedTasks matches",
			rec:         Record{ID: "pr-1", Kind: "pr", Props: map[string]any{"title": "PR #1"}},
			linkedTasks: []string{"task-1"},
			want:        true,
		},
		{
			name: "direct pane match",
			rec:  Record{ID: "pane-1", Kind: "pane", Props: map[string]any{"title": "Claude"}},
			want: true,
		},
		{
			name: "side pane match",
			rec:  Record{ID: "pane-side", Kind: "pane", Props: map[string]any{"title": "Shell"}},
			want: true,
		},
		{
			name: "child pane of scoped pane matches",
			rec:  Record{ID: "pane-child", Kind: "pane", Props: map[string]any{"title": "Child Shell", "parentId": "pane-1"}},
			want: true,
		},
		{
			name: "turn for scoped pane matches",
			rec:  Record{ID: "turn-1", Kind: "turn", Props: map[string]any{"paneId": "pane-1", "prompt": "Run tests"}},
			want: true,
		},
		{
			name: "tag match case-insensitive",
			rec:  Record{ID: "note-1", Kind: "context", Props: map[string]any{"title": "Hotfix", "tags": []string{"URGENT"}}},
			want: true,
		},
		{
			name: "unrelated record rejected",
			rec:  unrelated,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ScopeMatchesRecord(scope, tc.rec, tc.linkedProjects, tc.linkedTasks); got != tc.want {
				t.Errorf("ScopeMatchesRecord(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}

	// 3. FilterQuery narrows bound records and also works standalone.
	queryOnly := ScopeSpec{ID: "scope-q", Active: true, FilterQuery: "oauth token"}
	oauthRec := Record{ID: "task-o", Kind: "task", Props: map[string]any{"title": "Refresh OAuth token"}}
	if !ScopeMatchesRecord(queryOnly, oauthRec, nil, nil) {
		t.Errorf("queryOnly scope should match multi-token record")
	}
	if ScopeMatchesRecord(queryOnly, unrelated, nil, nil) {
		t.Errorf("queryOnly scope should reject non-matching record")
	}

	combined := ScopeSpec{ID: "scope-both", Active: true, ProjectIDs: []string{"proj-a"}, FilterQuery: "oauth"}
	inProjNoMatch := Record{ID: "task-x", Kind: "task", Props: map[string]any{"title": "DB migration", "projectId": "proj-a"}}
	inProjMatch := Record{ID: "task-y", Kind: "task", Props: map[string]any{"title": "OAuth handler", "projectId": "proj-a"}}
	if ScopeMatchesRecord(combined, inProjNoMatch, nil, nil) {
		t.Errorf("combined scope must require FilterQuery in addition to membership")
	}
	if !ScopeMatchesRecord(combined, inProjMatch, nil, nil) {
		t.Errorf("combined scope must match record satisfying both project and FilterQuery")
	}
}

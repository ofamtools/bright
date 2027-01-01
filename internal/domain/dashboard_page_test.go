package domain

import (
	"slices"
	"testing"
)

func TestParseDashboardSectionOrder(t *testing.T) {
	wantDefault := []string{"unread", "agents", "questions", "panes", "flows", "tasks", "links", "helpers", "prompts"}
	if got := ParseDashboardSectionOrder(""); !slices.Equal(got, wantDefault) {
		t.Fatalf("empty order = %v, want %v", got, wantDefault)
	}
	if got := ParseDashboardSectionOrder(DefaultDashboardSectionOrder); !slices.Equal(got, wantDefault) {
		t.Fatalf("default order = %v, want %v", got, wantDefault)
	}

	gotPartial := ParseDashboardSectionOrder("tasks, panes")
	wantPartial := []string{"tasks", "panes", "unread", "agents", "questions", "flows", "links", "helpers", "prompts"}
	if !slices.Equal(gotPartial, wantPartial) {
		t.Fatalf("partial order = %v, want %v", gotPartial, wantPartial)
	}

	gotMessy := ParseDashboardSectionOrder("  unknown, CHECKLISTS ; panes, panes, bogus | prompts  ")
	wantMessy := []string{"tasks", "panes", "prompts", "unread", "agents", "questions", "flows", "links", "helpers"}
	if !slices.Equal(gotMessy, wantMessy) {
		t.Fatalf("messy order = %v, want %v", gotMessy, wantMessy)
	}
}

func TestParseDashboardScoreboardTiles(t *testing.T) {
	wantDefault := []string{"panes", "tasks", "lanes", "pipelines", "releases", "helpers", "decisions", "unread"}
	if got := ParseDashboardScoreboardTiles(""); !slices.Equal(got, wantDefault) {
		t.Fatalf("empty tiles = %v, want %v", got, wantDefault)
	}
	if got := ParseDashboardScoreboardTiles("bogus, nope"); !slices.Equal(got, wantDefault) {
		t.Fatalf("unknown tiles = %v, want %v", got, wantDefault)
	}
	gotCustom := ParseDashboardScoreboardTiles("  PANES, unknown ; decisions | unread, panes ")
	wantCustom := []string{"panes", "decisions", "unread"}
	if !slices.Equal(gotCustom, wantCustom) {
		t.Fatalf("custom tiles = %v, want %v", gotCustom, wantCustom)
	}
}

func TestDashboardVisibleIncludes(t *testing.T) {
	if DashboardVisibleIncludes("", "unread") {
		t.Fatal("empty visible should not explicitly include unread")
	}
	if DashboardVisibleIncludes("agents,tasks", "unread") {
		t.Fatal("agents,tasks should not include unread")
	}
	if !DashboardVisibleIncludes("agents, UNREAD ; tasks", "unread") {
		t.Fatal("expected unread to be detected")
	}
}

package domain

import (
	"slices"
	"testing"
)

func TestParseDashboardSectionOrder(t *testing.T) {
	wantDefault := []string{"agents", "questions", "panes", "flows", "tasks", "links", "helpers", "prompts"}
	if got := ParseDashboardSectionOrder(""); !slices.Equal(got, wantDefault) {
		t.Fatalf("empty order = %v, want %v", got, wantDefault)
	}
	if got := ParseDashboardSectionOrder(DefaultDashboardSectionOrder); !slices.Equal(got, wantDefault) {
		t.Fatalf("default order = %v, want %v", got, wantDefault)
	}

	gotPartial := ParseDashboardSectionOrder("tasks, panes")
	wantPartial := []string{"tasks", "panes", "agents", "questions", "flows", "links", "helpers", "prompts"}
	if !slices.Equal(gotPartial, wantPartial) {
		t.Fatalf("partial order = %v, want %v", gotPartial, wantPartial)
	}

	gotMessy := ParseDashboardSectionOrder("  unknown, CHECKLISTS ; panes, panes, bogus | prompts  ")
	wantMessy := []string{"tasks", "panes", "prompts", "agents", "questions", "flows", "links", "helpers"}
	if !slices.Equal(gotMessy, wantMessy) {
		t.Fatalf("messy order = %v, want %v", gotMessy, wantMessy)
	}
}

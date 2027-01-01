package domain

import (
	"slices"
	"testing"
)

func TestResolveDashboardSections(t *testing.T) {
	defaultNine := []string{"unread", "agents", "questions", "panes", "flows", "tasks", "links", "helpers", "prompts"}

	t.Run("empty visible preserves default 9 and orderRaw", func(t *testing.T) {
		if got := ResolveDashboardSections("", ""); !slices.Equal(got, defaultNine) {
			t.Fatalf("empty = %v, want %v", got, defaultNine)
		}
		got := ResolveDashboardSections("   ", "tasks, panes")
		want := []string{"tasks", "panes", "unread", "agents", "questions", "flows", "links", "helpers", "prompts"}
		if !slices.Equal(got, want) {
			t.Fatalf("custom order with empty visible = %v, want %v", got, want)
		}
	})

	t.Run("custom visible selects exact 7 excluding flows links helpers prompts", func(t *testing.T) {
		visible := "agents,questions,panes,tasks,turns,new_from_agents,topics"
		want := []string{"agents", "questions", "panes", "tasks", "turns", "new_from_agents", "topics"}
		if got := ResolveDashboardSections(visible, ""); !slices.Equal(got, want) {
			t.Fatalf("visible with empty order = %v, want %v", got, want)
		}
		if got := ResolveDashboardSections(visible, DefaultDashboardSectionOrder); !slices.Equal(got, want) {
			t.Fatalf("visible with default order = %v, want %v", got, want)
		}
	})

	t.Run("non-default orderRaw orders matching visible sections first", func(t *testing.T) {
		got := ResolveDashboardSections("agents,panes,tasks,turns,topics", "turns, tasks, links")
		want := []string{"turns", "tasks", "agents", "panes", "topics"}
		if !slices.Equal(got, want) {
			t.Fatalf("non-default order = %v, want %v", got, want)
		}
	})

	t.Run("aliases case-insensitivity deduplication and unknown keys", func(t *testing.T) {
		got := ResolveDashboardSections("Checklists, LANES, new, pages, TASKS, bogus, Topics, lanes", "")
		want := []string{"tasks", "flows", "new_from_agents", "topics"}
		if !slices.Equal(got, want) {
			t.Fatalf("aliases = %v, want %v", got, want)
		}
	})

	t.Run("all-unknown visible falls back to default order so dashboard is never blank", func(t *testing.T) {
		got := ResolveDashboardSections("unknown, nope", "panes, tasks")
		want := []string{"panes", "tasks", "unread", "agents", "questions", "flows", "links", "helpers", "prompts"}
		if !slices.Equal(got, want) {
			t.Fatalf("fallback = %v, want %v", got, want)
		}
	})
}

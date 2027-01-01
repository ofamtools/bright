package reading

import (
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

func TestUnreadBoxAggregatesDeduplicatesAndMatchesScoreboardTile(t *testing.T) {
	now := time.Unix(2000, 0)
	snap := extraSectionsSnap{
		records: []domain.Record{
			{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Worker"}},
			// Unread agent task
			{
				Kind: "agent_task", ID: "at-unread", UpdatedAt: now.Add(-1 * time.Minute),
				Props: map[string]any{"title": "Ship scoreboard", "paneId": "p1", "agentStatus": "working", "unread": true, "request": "Build scoreboard"},
			},
			// Read agent task (excluded)
			{
				Kind: "agent_task", ID: "at-read", UpdatedAt: now,
				Props: map[string]any{"title": "Already seen", "agentStatus": "done", "unread": false},
			},
			// Unread finished turn
			{
				Kind: "turn", ID: "t-unread", CreatedAt: now.Add(-2 * time.Minute),
				Props: map[string]any{"paneId": "p1", "status": "done", "unread": true, "prompt": "Check logs", "response": "All green"},
			},
			// Unread agent-created page (appears in both new_from_agents and links -> MUST deduplicate into Pages)
			{
				Kind: "page", ID: "pg-agent", UpdatedAt: now.Add(-3 * time.Minute),
				Props: map[string]any{
					"title": "Design Review", "origin": "auto", "unread": true, "paneId": "p1",
					"news": domain.PageNew, "newsAt": now.Add(-3 * time.Minute).Format(time.RFC3339Nano),
					"summary": "Review notes", "body": "# Full report",
				},
			},
			// Unread my_question
			{
				Kind: "question", ID: "q-unread", CreatedAt: now.Add(-4 * time.Minute),
				Props: map[string]any{"title": "Where is config?", "questionKind": "my_question", "unread": true, "answer": "In builtin_records"},
			},
			// Unread link
			{
				Kind: "link", ID: "lnk-unread", UpdatedAt: now.Add(-5 * time.Minute),
				Props: map[string]any{"title": "Spec doc", "url": "https://example.com/spec", "unread": true},
			},
			// Unread PR (changedAt > seenAt)
			{
				Kind: "pr", ID: "pr-unread", UpdatedAt: now.Add(-6 * time.Minute),
				Props: map[string]any{
					"title": "PR #99", "repo": "ofam/mabuchii",
					"changedAt": now.Add(-6 * time.Minute).Format(time.RFC3339),
					"seenAt":    now.Add(-10 * time.Minute).Format(time.RFC3339),
				},
			},
		},
	}

	b := Read(snap, board.Query{AgentTasks: true, Sizes: board.Sizes{List: 20}})
	if len(b.Sections) == 0 || b.Sections[0].ID != board.Unread {
		t.Fatalf("expected Unread box first in default sections, got %v", b.Sections)
	}
	sec := b.Sections[0]
	if sec.Title != "Unread" || sec.Tone != "gold" || sec.Empty != "All caught up" {
		t.Fatalf("Unread header = %q/%q/%q", sec.Title, sec.Tone, sec.Empty)
	}
	if sec.Total != 6 {
		t.Fatalf("Unread total = %d, want 6 (deduplicated page)", sec.Total)
	}
	counts := map[string]int{}
	for _, f := range sec.Filters {
		counts[f.ID] = f.Count
	}
	if counts[board.All] != 6 || counts[board.Agents] != 2 || counts[board.Pages] != 1 || counts[board.Questions] != 1 || counts[board.Links] != 2 {
		t.Fatalf("Unread chip counts = %v, want all=6 agents=2 pages=1 questions=1 links=2", counts)
	}

	// Verify metadata preservation & source badge pills.
	byID := map[string]board.Row{}
	for _, row := range sec.Rows {
		byID[row.Record.ID] = row
		if !row.Unread {
			t.Errorf("row %s should have Unread=true", row.Record.ID)
		}
		if len(row.Pills) == 0 {
			t.Errorf("row %s missing source badge pill", row.Record.ID)
		}
	}
	if byID["t-unread"].Pane != "p1" || !slices.Equal(byID["t-unread"].News, []string{"t-unread"}) {
		t.Errorf("turn row lost pane/news metadata: %+v", byID["t-unread"])
	}
	if byID["pg-agent"].Pills[0].Text != "page" {
		t.Errorf("deduplicated agent page pill = %+v, want leading 'page'", byID["pg-agent"].Pills)
	}

	// Verify Unread scoreboard tile matches the Unread box count and links locally.
	unreadGauge := b.Gauges[len(b.Gauges)-1]
	if unreadGauge.Label != "unread" || unreadGauge.Figure != "6" || unreadGauge.Section != board.Unread || unreadGauge.Page != "feed" {
		t.Fatalf("unread scoreboard tile = %+v, want figure=6 section=unread page=feed", unreadGauge)
	}
}

func TestUnreadBoxOptOutSetting(t *testing.T) {
	t.Run("disabled by ui.dashboard_unread_box omits section and routes gauge to feed", func(t *testing.T) {
		snap := extraSectionsSnap{
			flags: map[string]bool{domain.DashboardUnreadBoxSetting: false},
		}
		b := Read(snap, board.Query{Sizes: board.Sizes{List: 6}})
		for _, sec := range b.Sections {
			if sec.ID == board.Unread {
				t.Fatalf("Unread section should be omitted when ui.dashboard_unread_box=false")
			}
		}
		unreadGauge := b.Gauges[len(b.Gauges)-1]
		if unreadGauge.Label != "unread" || unreadGauge.Section != "" || unreadGauge.Page != "feed" {
			t.Fatalf("hidden unread gauge = %+v, want empty Section and Page=feed", unreadGauge)
		}
	})

	t.Run("explicit visible_sections keeps unread box even when ui.dashboard_unread_box=false", func(t *testing.T) {
		snap := extraSectionsSnap{
			flags:    map[string]bool{domain.DashboardUnreadBoxSetting: false},
			settings: map[string]string{domain.DashboardVisibleSectionsSetting: "unread,tasks"},
		}
		b := Read(snap, board.Query{Sizes: board.Sizes{List: 6}})
		if len(b.Sections) != 2 || b.Sections[0].ID != board.Unread {
			t.Fatalf("explicit visible sections = %+v, want [unread tasks]", b.Sections)
		}
	})
}

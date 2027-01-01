package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/domain"
)

func TestActionHistoryMigrationContextAndFilters(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy-history.db")

	// Seed a legacy database whose action_history table predates the 5 context columns.
	rawDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	_, err = rawDB.Exec(`
		CREATE TABLE action_history (
			id TEXT PRIMARY KEY, action_id TEXT NOT NULL, args_json TEXT NOT NULL DEFAULT '{}',
			surface TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'ok',
			message TEXT NOT NULL DEFAULT '', pane_id TEXT NOT NULL DEFAULT '',
			task_id TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '',
			ran_at TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO action_history(id, action_id, args_json, surface, status, ran_at)
		VALUES('legacy-1', 'task.create', '{"title":"Old"}', 'cli', 'ok', '2026-12-30T10:00:00.000000000Z');
	`)
	if err != nil {
		t.Fatalf("seed legacy table: %v", err)
	}
	_ = rawDB.Close()

	// Reopening through Store runs updateSideTables -> addActionHistoryColumns.
	s := openStore(t, path)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	legacy, ok, err := s.GetActionHistory(ctx, "legacy-1")
	if err != nil || !ok || legacy.ActionID != "task.create" {
		t.Fatalf("legacy row after migration = (%+v, %v, %v)", legacy, ok, err)
	}

	entries := []domain.ActionHistoryEntry{
		{
			ID: "tui-1", ActionID: "ui.page.switch", ArgsJSON: `{"from":"dashboard","page":"tasks"}`,
			Surface: "tui", Status: "ok", Page: "tasks", FromPage: "dashboard",
			FocusedKind: "task", FocusedID: "t-1", Origin: domain.MutationOriginUser,
			RanAt: now.Add(time.Second),
		},
		{
			ID: "mcp-1", ActionID: "task.create", ArgsJSON: `{"title":"Bot task"}`,
			Surface: "mcp", Status: "ok", Page: "", Origin: domain.MutationOriginMCP,
			RanAt: now.Add(2 * time.Second),
		},
		{
			ID: "web-1", ActionID: "task.edit", ArgsJSON: `{"id":"t-1"}`,
			Surface: "web", Status: "ok", Page: "tasks", FocusedKind: "task", FocusedID: "t-1",
			Origin: domain.MutationOriginUser, RanAt: now.Add(3 * time.Second),
		},
	}
	for _, e := range entries {
		if err := s.RecordActionHistory(ctx, e); err != nil {
			t.Fatalf("record %s: %v", e.ID, err)
		}
	}

	got, ok, err := s.GetActionHistory(ctx, "tui-1")
	if err != nil || !ok {
		t.Fatalf("GetActionHistory(tui-1) = (%+v, %v, %v)", got, ok, err)
	}
	if got.Page != "tasks" || got.FromPage != "dashboard" || got.FocusedKind != "task" || got.FocusedID != "t-1" || got.Origin != domain.MutationOriginUser {
		t.Fatalf("round-tripped context mismatch: %+v", got)
	}

	// Verify virtual noun exposes all 5 new properties cleanly.
	rec, err := s.Get(ctx, domain.Ref{Kind: "action_history", ID: "tui-1"})
	if err != nil {
		t.Fatalf("virtual noun get: %v", err)
	}
	if rec.StringProp("page") != "tasks" || rec.StringProp("fromPage") != "dashboard" ||
		rec.StringProp("focusedKind") != "task" || rec.StringProp("focusedId") != "t-1" ||
		rec.StringProp("origin") != domain.MutationOriginUser {
		t.Fatalf("virtual noun props mismatch: %+v", rec.Props)
	}

	// Verify ListActionHistoryFiltered by surface, page, and origin.
	bySurface, err := s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Surface: "tui", Limit: 10})
	if err != nil || len(bySurface) != 1 || bySurface[0].ID != "tui-1" {
		t.Fatalf("surface=tui got %+v (%v)", bySurface, err)
	}
	byPage, err := s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Page: "tasks", Limit: 10})
	if err != nil || len(byPage) != 2 || byPage[0].ID != "web-1" || byPage[1].ID != "tui-1" {
		t.Fatalf("page=tasks got %+v (%v)", byPage, err)
	}
	byOrigin, err := s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Origin: "mcp", Limit: 10})
	if err != nil || len(byOrigin) != 1 || byOrigin[0].ID != "mcp-1" {
		t.Fatalf("origin=mcp got %+v (%v)", byOrigin, err)
	}
}

func TestActionHistoryTuiRetentionFloorSurvivesCLIBurst(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openStore(t, filepath.Join(t.TempDir(), "retention.db"))
	if err := SeedDefaults(ctx, s); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	if _, err := s.SetProperty(ctx, domain.Ref{Kind: "setting", ID: actionhistory.MaxEntriesSetting}, "value", 100); err != nil {
		t.Fatalf("set max_entries: %v", err)
	}
	if _, err := s.SetProperty(ctx, domain.Ref{Kind: "setting", ID: actionhistory.TuiMinEntriesSetting}, "value", 50); err != nil {
		t.Fatalf("set tui_min_entries: %v", err)
	}

	base := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	for i := 1; i <= 10; i++ {
		if err := s.RecordActionHistory(ctx, domain.ActionHistoryEntry{
			ID:       fmt.Sprintf("tui-%02d", i),
			ActionID: "ui.page.switch",
			Surface:  "tui",
			Origin:   domain.MutationOriginUser,
			Page:     "tasks",
			FromPage: "dashboard",
			RanAt:    base.Add(time.Duration(i) * time.Millisecond),
		}); err != nil {
			t.Fatalf("record tui %d: %v", i, err)
		}
	}

	// Simulate a heavy burst of 1,200 CLI automation entries after the interactive TUI trail.
	for i := 1; i <= 1200; i++ {
		if err := s.RecordActionHistory(ctx, domain.ActionHistoryEntry{
			ID:       fmt.Sprintf("cli-%04d", i),
			ActionID: "record.list",
			Surface:  "cli",
			Origin:   domain.MutationOriginCLI,
			RanAt:    base.Add(time.Second + time.Duration(i)*time.Millisecond),
		}); err != nil {
			t.Fatalf("record cli %d: %v", i, err)
		}
	}

	all, err := s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Limit: 500})
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 100 {
		t.Fatalf("total retained rows = %d, want 100", len(all))
	}

	tuiRows, err := s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Surface: "tui", Limit: 100})
	if err != nil {
		t.Fatalf("list tui: %v", err)
	}
	if len(tuiRows) != 10 {
		t.Fatalf("retained TUI rows = %d, want all 10 to survive CLI burst", len(tuiRows))
	}

	cliRows, err := s.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{Surface: "cli", Limit: 200})
	if err != nil {
		t.Fatalf("list cli: %v", err)
	}
	if len(cliRows) != 90 || cliRows[0].ID != "cli-1200" {
		t.Fatalf("retained CLI rows = %d (newest=%q), want 90 newest ending at cli-1200", len(cliRows), cliRows[0].ID)
	}
}

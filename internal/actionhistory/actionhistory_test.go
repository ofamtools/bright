package actionhistory_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openTestDispatcher(t *testing.T) (*store.Store, *dispatch.Dispatcher) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st, dispatch.New(st, catalog.NewDefault(), nil, nil)
}

func TestActionHistoryCaptureSanitizeAndPrune(t *testing.T) {
	ctx := context.Background()
	st, disp := openTestDispatcher(t)

	// Cap history at 3 rows to verify oldest-row pruning.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: actionhistory.MaxEntriesSetting}, "value", 3); err != nil {
		t.Fatalf("set max_entries: %v", err)
	}

	// Sanitize sensitive keys while preserving normal args.
	clean, raw := actionhistory.SanitizeArgs(map[string]any{
		"title":   "Keep me",
		"apiKey":  "super-secret",
		"nested":  map[string]any{"authToken": "tok-123", "ok": "yes"},
		"payload": []any{map[string]any{"password": "pw"}},
	})
	if clean["title"] != "Keep me" || clean["apiKey"] != "[REDACTED]" {
		t.Fatalf("unexpected sanitized map: %#v", clean)
	}
	if strings.Contains(raw, "super-secret") || strings.Contains(raw, "tok-123") || strings.Contains(raw, "pw") {
		t.Fatalf("secret leaked into args json: %s", raw)
	}

	for key, secret := range map[string]bool{"author": false, "coAuthors": false, "auth": true, "basicAuth": true, "Authorization": true, "authKey": true, "bearer": true} {
		if got, _ := actionhistory.SanitizeArgs(map[string]any{key: "v"}); (got[key] == "[REDACTED]") != secret {
			t.Errorf("%s: %v, want secret=%v", key, got[key], secret)
		}
	}

	// Navigation actions are excluded by default; history.* actions are always excluded.
	if actionhistory.ShouldRecord("ui.motion", false) {
		t.Fatal("expected ui.motion excluded when includeNavigation=false")
	}
	if !actionhistory.ShouldRecord("ui.motion", true) {
		t.Fatal("expected ui.motion included when includeNavigation=true")
	}
	if actionhistory.ShouldRecord("history.list", true) || actionhistory.ShouldRecord("history.replay", true) {
		t.Fatal("expected history.* actions always excluded")
	}

	// Execute 4 actions through Dispatcher -> oldest is pruned, newest 3 remain.
	for i := 1; i <= 4; i++ {
		if _, err := disp.Execute(ctx, "task.create", map[string]any{"title": "Task " + string(rune('0'+i))}); err != nil {
			t.Fatalf("task.create %d: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	entries, err := st.ListActionHistory(ctx, "", 10)
	if err != nil {
		t.Fatalf("list action history: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("got %d entries after cap=3 pruning, want 3", len(entries))
	}
	if !strings.Contains(entries[0].ArgsJSON, "Task 4") || !strings.Contains(entries[2].ArgsJSON, "Task 2") {
		t.Fatalf("unexpected ordering/pruning: newest=%s oldest=%s", entries[0].ArgsJSON, entries[2].ArgsJSON)
	}

	// Query filter matches action_id / args_json / message.
	filtered, err := st.ListActionHistory(ctx, "Task 3", 10)
	if err != nil || len(filtered) != 1 {
		t.Fatalf("filtered query got %d (%v), want 1", len(filtered), err)
	}

	// GetActionHistory fetches by exact ID.
	got, ok, err := st.GetActionHistory(ctx, entries[0].ID)
	if err != nil || !ok || got.ID != entries[0].ID {
		t.Fatalf("GetActionHistory(%q) = (%+v, %v, %v)", entries[0].ID, got, ok, err)
	}
}

// Times whose fraction ends in zeros sort and prune like any other.
func TestActionHistoryOrderWithinOneSecond(t *testing.T) {
	ctx := context.Background()
	st, _ := openTestDispatcher(t)
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: actionhistory.MaxEntriesSetting}, "value", 3); err != nil {
		t.Fatal(err)
	}
	second := time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC)
	for _, ms := range []int{0, 100, 150, 999} {
		e := domain.ActionHistoryEntry{ID: fmt.Sprintf("at-%d", ms), ActionID: "task.create", RanAt: second.Add(time.Duration(ms) * time.Millisecond)}
		if err := st.RecordActionHistory(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := st.ListActionHistory(ctx, "", 10)
	if err != nil || len(entries) != 3 || entries[0].ID != "at-999" || entries[1].ID != "at-150" || entries[2].ID != "at-100" {
		t.Fatalf("%+v, %v", entries, err)
	}
	if want := second.Add(999 * time.Millisecond); !entries[0].RanAt.Equal(want) {
		t.Errorf("read back as %v, want %v", entries[0].RanAt, want)
	}
}

func TestHistoryActionsReplayAndSaveVerb(t *testing.T) {
	ctx := context.Background()
	st, disp := openTestDispatcher(t)

	if _, err := disp.Execute(ctx, "task.create", map[string]any{"title": "Original Task"}); err != nil {
		t.Fatalf("task.create: %v", err)
	}

	// history.list returns formatted text and EntryView slice.
	listRes, err := disp.Execute(ctx, "history.list", map[string]any{"limit": 10})
	if err != nil {
		t.Fatalf("history.list: %v", err)
	}
	views, ok := listRes.Data.([]actionhistory.EntryView)
	if !ok || len(views) == 0 {
		t.Fatalf("history.list data = %#v", listRes.Data)
	}
	firstID := views[0].ID

	// history.replay with arg override replays seamlessly.
	if _, err := disp.Execute(ctx, "history.replay", map[string]any{
		"id":   firstID,
		"args": map[string]any{"title": "Replayed Task"},
	}); err != nil {
		t.Fatalf("history.replay: %v", err)
	}
	tasks, err := st.List(ctx, domain.Query{Kind: "task"})
	if err != nil || len(tasks) < 2 {
		t.Fatalf("expected replayed task created, got %d tasks (%v)", len(tasks), err)
	}

	// history.save_verb promotes entry into a runnable verb + optional binding.
	saveRes, err := disp.Execute(ctx, "history.save_verb", map[string]any{
		"id":    firstID,
		"title": "Quick Original Task",
		"slug":  "quick_original",
		"key":   "g 0",
	})
	if err != nil {
		t.Fatalf("history.save_verb: %v", err)
	}
	if !strings.Contains(saveRes.Message, "verb.quick_original") {
		t.Fatalf("unexpected save_verb message: %q", saveRes.Message)
	}
	if _, err := disp.Execute(ctx, "verb.run", map[string]any{"id": "verb.quick_original"}); err != nil {
		t.Fatalf("verb.run on saved verb failed: %v", err)
	}
	bindRec, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "bind.verb.verb_quick_original"})
	if err != nil || bindRec.StringProp("key") != "g 0" || bindRec.StringProp("action") != "verb.quick_original" {
		t.Fatalf("expected saved binding record, got %+v (%v)", bindRec, err)
	}

	// ClearActionHistory empties the table.
	cleared, err := st.ClearActionHistory(ctx)
	if err != nil || cleared == 0 {
		t.Fatalf("ClearActionHistory = (%d, %v)", cleared, err)
	}
}

func TestMarkIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	st, disp := openTestDispatcher(t)
	markCtx := actionhistory.WithWindowContext(ctx, actionhistory.WindowContext{
		Page:        "tasks",
		FocusedKind: "task",
		FocusedID:   "t-42",
		Origin:      domain.MutationOriginUser,
	})
	if _, err := disp.Execute(markCtx, "history.mark", map[string]any{"note": "odd jump"}); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListActionHistory(ctx, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ActionID != "history.mark" || got[0].Status != "mark" {
		t.Fatalf("one mark gives one marked row, got %+v", got)
	}
	if got[0].Page != "tasks" || got[0].FocusedKind != "task" || got[0].FocusedID != "t-42" || got[0].Origin != domain.MutationOriginUser {
		t.Fatalf("mark context missing: %+v", got[0])
	}

	// Verify history.list filters by surface, page, and origin and projects all new fields.
	res, err := disp.Execute(ctx, "history.list", map[string]any{
		"surface": "cli",
		"page":    "tasks",
		"origin":  "user",
		"limit":   10,
	})
	if err != nil {
		t.Fatalf("history.list filtered: %v", err)
	}
	views, ok := res.Data.([]actionhistory.EntryView)
	if !ok || len(views) != 1 {
		t.Fatalf("filtered history.list = %#v, want 1 match", res.Data)
	}
	if views[0].Page != "tasks" || views[0].FocusedKind != "task" || views[0].FocusedID != "t-42" || views[0].Origin != domain.MutationOriginUser {
		t.Fatalf("EntryView missing context fields: %+v", views[0])
	}
}

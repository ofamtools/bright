package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// Contract for task-c4a5623e (AC-6): every surface resolves references by exact ID
// or human label inside the one Dispatcher.Execute gateway.

func newGateway(t *testing.T, m *mux.Multiplexer) (*store.Store, *catalog.Catalog, *dispatch.Dispatcher) {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedDemo(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "pane", "pane-x1", map[string]any{"title": "Main workspace"}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	return st, cat, dispatch.New(st, cat, m, nil)
}

func prop(t *testing.T, st *store.Store, kind, id, key string) string {
	t.Helper()
	rec, err := st.Get(context.Background(), domain.Ref{Kind: kind, ID: id})
	if err != nil {
		t.Fatalf("get %s:%s: %v", kind, id, err)
	}
	return rec.StringProp(key)
}

func isAmbiguous(err error) bool {
	for ; err != nil; err = errors.Unwrap(err) {
		if err.Error() == "ambiguous reference" {
			return true
		}
	}
	return false
}

func TestExecuteResolvesHumanLabels(t *testing.T) {
	cases := []struct {
		name, action  string
		args          map[string]any
		kind, id, key string
		want          string
	}{
		{"target by label", "task.cycle_status", map[string]any{"id": "Outliner"}, "task", "task-08", "status", "review"},
		{"target by exact id", "task.cycle_status", map[string]any{"id": "task-08"}, "task", "task-08", "status", "review"},
		{"target and foreign key", "pane.assign_task", map[string]any{"id": "workspace", "taskId": "Outliner"}, "pane", "pane-x1", "taskId", "task-08"},
		{"dynamic kind and id", "record.set", map[string]any{"kind": "Pull Requests", "id": "minor-mode", "key": "branch", "value": "x"}, "pr", "pr-145", "branch", "x"},
		{"ref property value", "record.set", map[string]any{"kind": "task", "id": "Outliner", "key": "parentId", "value": "Ship Mabuchii"}, "task", "task-08", "parentId", "task-01"},
		{"text property value stays verbatim", "record.set", map[string]any{"kind": "task", "id": "task-08", "key": "notes", "value": "Ship Mabuchii"}, "task", "task-08", "notes", "Ship Mabuchii"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, _, disp := newGateway(t, nil)
			if _, err := disp.Execute(context.Background(), tc.action, tc.args); err != nil {
				t.Fatalf("%s %v: %v", tc.action, tc.args, err)
			}
			if got := prop(t, st, tc.kind, tc.id, tc.key); got != tc.want {
				t.Errorf("%s:%s.%s = %q, want %q", tc.kind, tc.id, tc.key, got, tc.want)
			}
		})
	}
}

func TestRelationAddResolvesBothEnds(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	if _, err := disp.Execute(ctx, "relation.add", map[string]any{
		"fromKind": "Tasks", "fromId": "Outliner", "edge": "relates_to", "toKind": "Pull Requests", "toId": "minor-mode",
	}); err != nil {
		t.Fatalf("relation.add: %v", err)
	}
	rels, err := st.Related(ctx, domain.Ref{Kind: "task", ID: "task-08"}, "relates_to")
	if err != nil || len(rels) != 1 || rels[0].To != (domain.Ref{Kind: "pr", ID: "pr-145"}) {
		t.Fatalf("relations = %+v (err=%v), want task:task-08 -> pr:pr-145", rels, err)
	}
}

func TestFailedResolutionMutatesNothing(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, action string
		args         map[string]any
		check        func(error) bool
		mentions     []string
	}{
		{"ambiguous target", "task.cycle_status", map[string]any{"id": "Launch"}, isAmbiguous, []string{"id", "Launch Alpha", "Launch Beta", "l-a", "l-b"}},
		{"ambiguous foreign key", "pane.assign_task", map[string]any{"id": "pane-x1", "taskId": "Launch"}, isAmbiguous, []string{"taskId", "Launch Alpha"}},
		{"unknown target", "task.cycle_status", map[string]any{"id": "zzqqxx"}, func(err error) bool { return errors.Is(err, store.ErrNotFound) }, []string{"id", "task", "zzqqxx"}},
		{"unknown foreign key", "pane.assign_task", map[string]any{"id": "pane-x1", "taskId": "zzqqxx"}, func(err error) bool { return errors.Is(err, store.ErrNotFound) }, []string{"taskId", "zzqqxx"}},
		{"ambiguous ref value", "record.set", map[string]any{"kind": "task", "id": "task-08", "key": "parentId", "value": "Launch"}, isAmbiguous, []string{"Launch Alpha"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, _, disp := newGateway(t, nil)
			for id, title := range map[string]string{"l-a": "Launch Alpha", "l-b": "Launch Beta"} {
				if _, err := st.Create(ctx, "task", id, map[string]any{"title": title, "status": "todo"}); err != nil {
					t.Fatal(err)
				}
			}
			before := st.Epoch()
			_, err := disp.Execute(ctx, tc.action, tc.args)
			if err == nil || !tc.check(err) {
				t.Fatalf("err = %v, want the typed resolution error", err)
			}
			for _, m := range tc.mentions {
				if !strings.Contains(err.Error(), m) {
					t.Errorf("error %q does not mention %q", err, m)
				}
			}
			if st.Epoch() != before {
				t.Error("a failed resolution changed the store")
			}
		})
	}
}

func TestAdHocKindsNeedNoSchema(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	if _, err := disp.Execute(ctx, "record.create", map[string]any{"kind": "gadget", "id": "g-1", "title": "Blue lamp"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := disp.Execute(ctx, "record.set", map[string]any{"kind": "gadget", "id": "Blue lamp", "key": "size", "value": "9"}); err != nil {
		t.Fatalf("set by label on a schema-less kind: %v", err)
	}
	if got := prop(t, st, "gadget", "g-1", "size"); got != "9" {
		t.Errorf("size = %q, want 9", got)
	}
}

func TestAgentEventPaneResolution(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	if _, err := disp.Execute(ctx, "agent.event", map[string]any{"pane": "Main workspace", "state": "done"}); err != nil {
		t.Fatalf("event by label: %v", err)
	}
	if got := prop(t, st, "pane", "pane-x1", "runStatus"); got != "done" {
		t.Errorf("labelled pane runStatus = %q, want done", got)
	}
	if _, err := disp.Execute(ctx, "agent.event", map[string]any{"pane": "zq-9911", "state": "running"}); err != nil {
		t.Fatalf("a hook must be able to report a pane that is not stored yet: %v", err)
	}
	if got := prop(t, st, "pane", "zq-9911", "runStatus"); got != "running" {
		t.Errorf("new pane runStatus = %q, want running", got)
	}
}

func TestLiveOnlyPaneResolvesByTitle(t *testing.T) {
	m := mux.New(nil)
	defer m.StopAll()
	_, _, disp := newGateway(t, m)
	if _, err := m.Spawn(mux.SpawnOptions{ID: "live-77", Title: "Build watcher", Harness: "shell", Command: "sleep 5"}); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if _, err := disp.Execute(context.Background(), "pane.snapshot", map[string]any{"id": "Build watcher"}); err != nil {
		t.Fatalf("live pane was not resolved by its title: %v", err)
	}
}

func TestDefinedNounHasHumanLabel(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	res, err := disp.Execute(ctx, "noun.define", map[string]any{"kind": "deployment"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Data.(domain.Record).Title(); got != "Deployments" {
		t.Errorf("noun title = %q, want Deployments", got)
	}
	if got := prop(t, st, "noun", "deployment", "labelProp"); got != "title" {
		t.Errorf("labelProp = %q, want title", got)
	}

	if _, err := disp.Execute(ctx, "noun.define", map[string]any{"kind": "server", "labelProp": "hostname"}); err != nil {
		t.Fatal(err)
	}
	rec, _ := st.Get(ctx, domain.Ref{Kind: "noun", ID: "server"})
	ns := store.RecordToNounSchema(rec)
	if len(ns.Properties) == 0 || ns.Properties[0].Name != "hostname" || len(ns.Columns) == 0 || ns.Columns[0] != "hostname" {
		t.Errorf("custom label must lead properties and columns, got %+v / %v", ns.Properties, ns.Columns)
	}
}

func TestMCPReportsReferencesAndResolutionErrors(t *testing.T) {
	ctx := context.Background()
	_, cat, disp := newGateway(t, nil)
	srv := mcp.NewServer(cat, disp)

	for _, tool := range srv.Tools() {
		if tool.Name != "pane.assign_task" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct{ Type, Description string }
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"id", "taskId"} {
			got := schema.Properties[p]
			if got.Type != "string" || !strings.Contains(got.Description, "accepts exact ID or fuzzy human label") {
				t.Errorf("%s.%s schema = %+v, want a string that says it accepts a human label", tool.Name, p, got)
			}
		}
	}

	out, _ := srv.HandleLine(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task.cycle_status","arguments":{"id":"zzqqxx"}}}`))
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct{ Text string }
		}
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Result.IsError || len(resp.Result.Content) == 0 || !strings.Contains(resp.Result.Content[0].Text, "zzqqxx") {
		t.Errorf("want isError naming the unmatched label, got %s", out)
	}
}

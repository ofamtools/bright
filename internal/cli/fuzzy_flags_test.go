package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// Contract for task-c4a5623e (AC-6): no CLI flag ever requires a raw ID or JSON.
// Label matching itself is covered in internal/store and internal/dispatch; these
// tests cover what the CLI adds: aliases, positional targets, --prop and help.

type cliHarness struct {
	t      *testing.T
	st     *store.Store
	runner *Runner
}

func newCLI(t *testing.T) *cliHarness {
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
	disp := dispatch.New(st, cat, nil, pipeline.NewEngine(st, nil, nil))
	return &cliHarness{t: t, st: st, runner: NewRunner(cat, disp, mcp.NewServer(cat, disp))}
}

func (h *cliHarness) run(args ...string) (string, error) {
	var out bytes.Buffer
	err := h.runner.Execute(context.Background(), args, nil, &out)
	return out.String(), err
}

// created runs a command with --json and returns the record it produced.
func (h *cliHarness) created(args ...string) domain.Record {
	h.t.Helper()
	out, err := h.run(append(args, "--json")...)
	if err != nil {
		h.t.Fatalf("mabu %s: %v", strings.Join(args, " "), err)
	}
	var res struct {
		Data domain.Record `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		h.t.Fatalf("decode %q: %v", out, err)
	}
	return res.Data
}

func (h *cliHarness) prop(kind, id, key string) string {
	h.t.Helper()
	rec, err := h.st.Get(context.Background(), domain.Ref{Kind: kind, ID: id})
	if err != nil {
		h.t.Fatalf("get %s:%s: %v", kind, id, err)
	}
	return rec.StringProp(key)
}

func TestCLITargetsByLabelFlagOrPosition(t *testing.T) {
	for _, tc := range []struct {
		name          string
		args          []string
		kind, id, key string
		want          string
	}{
		{"exact id flag", []string{"task", "cycle_status", "--id", "task-08"}, "task", "task-08", "status", "review"},
		{"label flag", []string{"task", "cycle_status", "--id", "Outliner"}, "task", "task-08", "status", "review"},
		{"positional label", []string{"task", "cycle_status", "Outliner"}, "task", "task-08", "status", "review"},
		{"positional after flags", []string{"task", "cycle_status", "--json", "Outliner"}, "task", "task-08", "status", "review"},
		{"short foreign key flag", []string{"pane", "assign_task", "--id", "workspace", "--task", "Outliner"}, "pane", "pane-x1", "taskId", "task-08"},
		{"canonical flag wins over its alias", []string{"pane", "assign_task", "workspace", "--taskId", "Outliner", "--task", "Ship Mabuchii"}, "pane", "pane-x1", "taskId", "task-08"},
		{"ref value of record set", []string{"record", "set", "--kind", "task", "--id", "Outliner", "--key", "parentId", "--value", "Ship Mabuchii"}, "task", "task-08", "parentId", "task-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCLI(t)
			if _, err := h.run(tc.args...); err != nil {
				t.Fatalf("mabu %s: %v", strings.Join(tc.args, " "), err)
			}
			if got := h.prop(tc.kind, tc.id, tc.key); got != tc.want {
				t.Errorf("%s:%s.%s = %q, want %q", tc.kind, tc.id, tc.key, got, tc.want)
			}
		})
	}
}

func TestCLIPipelineRunByLabels(t *testing.T) {
	h := newCLI(t)
	if _, err := h.st.Create(context.Background(), "pipeline", "pipe-smoke", map[string]any{
		"title": "Shell Smoke",
		"steps": []map[string]any{{"id": "s1", "name": "Say ok", "kind": "shell", "command": "echo ok"}},
	}); err != nil {
		t.Fatal(err)
	}
	run := h.created("pipeline", "run", "Shell Smoke", "--task", "Outliner")
	if run.StringProp("pipelineId") != "pipe-smoke" || run.StringProp("taskId") != "task-08" {
		t.Errorf("run bound to pipeline %q and task %q", run.StringProp("pipelineId"), run.StringProp("taskId"))
	}
}

func TestCLIShowByHumanKindAndLabel(t *testing.T) {
	out, err := newCLI(t).run("record", "show", "--kind", "Pull Requests", "--id", "minor-mode", "--json")
	if err != nil {
		t.Fatalf("record show: %v", err)
	}
	if !strings.Contains(out, `"pr-145"`) {
		t.Errorf("output does not show pr-145:\n%s", out)
	}
}

func TestCLITitleAliases(t *testing.T) {
	h := newCLI(t)
	for _, tc := range []struct {
		name, key string
		args      []string
	}{
		{"positional title", "title", []string{"task", "create", "Ship v2"}},
		{"--label for title", "title", []string{"task", "create", "--label", "Ship v2"}},
		{"--name for title", "title", []string{"task", "create", "--name", "Ship v2"}},
		{"--title for name", "name", []string{"step", "create", "--pipeline", "Deterministic", "--title", "Ship v2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &cliHarness{t: t, st: h.st, runner: h.runner}
			if got := h.created(tc.args...).StringProp(tc.key); got != "Ship v2" {
				t.Errorf("%s = %q, want %q", tc.key, got, "Ship v2")
			}
		})
	}
	if got := h.created("task", "create", "Nested", "--parent", "Outliner").StringProp("parentId"); got != "task-08" {
		t.Errorf("--parent stored %q, want task-08", got)
	}
}

func TestCLIPropsWithoutJSON(t *testing.T) {
	h := newCLI(t)
	rec := h.created("record", "create", "--kind", "deployment", "--title", "prod-east",
		"--prop", "version=2.0", "--prop", "healthy=true", "--field", "replicas=3",
		"--prop", "query=a=b", "--props", `{"region":"us","version":"1.0"}`)

	if v, ok := rec.Props["version"].(string); !ok || v != "2.0" {
		t.Errorf("version = %#v, want the string 2.0 (--prop overrides --props)", rec.Props["version"])
	}
	if v, ok := rec.Props["healthy"].(bool); !ok || !v {
		t.Errorf("healthy = %#v, want true", rec.Props["healthy"])
	}
	if v, ok := rec.Props["replicas"].(float64); !ok || v != 3 {
		t.Errorf("replicas = %#v, want the number 3", rec.Props["replicas"])
	}
	if got := rec.StringProp("query"); got != "a=b" {
		t.Errorf("query = %q, want only the first = to split", got)
	}
	if got := rec.StringProp("region"); got != "us" {
		t.Errorf("legacy --props JSON lost region, got %q", got)
	}
	if got := rec.StringProp("title"); got != "prod-east" {
		t.Errorf("title = %q", got)
	}

	before := h.st.Epoch()
	if _, err := h.run("record", "create", "--kind", "deployment", "--title", "bad", "--prop", "novalue"); err == nil {
		t.Error("--prop without = must be an error")
	}
	if h.st.Epoch() != before {
		t.Error("a malformed --prop changed the store")
	}
}

func TestCLIUnresolvedLabelsFailCleanly(t *testing.T) {
	h := newCLI(t)
	for id, title := range map[string]string{"l-a": "Launch Alpha", "l-b": "Launch Beta"} {
		if _, err := h.st.Create(context.Background(), "task", id, map[string]any{"title": title, "status": "todo"}); err != nil {
			t.Fatal(err)
		}
	}
	before := h.st.Epoch()
	_, err := h.run("task", "cycle_status", "Launch")
	if err == nil {
		t.Fatal("ambiguous label must fail")
	}
	for _, want := range []string{"ambiguous", "Launch Alpha", "l-a", "Launch Beta", "l-b"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if _, err := h.run("task", "cycle_status", "zzqqxx"); !errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), "zzqqxx") {
		t.Errorf("err = %v, want ErrNotFound naming the label", err)
	}
	if h.st.Epoch() != before {
		t.Error("a failed resolution changed the store")
	}
}

func TestCLIHelpExplainsLabels(t *testing.T) {
	h := newCLI(t)
	out, _ := h.run("help", "pane")
	if !strings.Contains(out, "taskId") || !strings.Contains(out, "(ID or label)") {
		t.Errorf("pane help must list ref params as (ID or label):\n%s", out)
	}
	out, _ = h.run("help", "record")
	if !strings.Contains(out, "--prop key=val") {
		t.Errorf("record help must document --prop key=val:\n%s", out)
	}
}

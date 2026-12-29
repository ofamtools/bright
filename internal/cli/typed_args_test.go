package cli

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestParseTypedCLIArgs(t *testing.T) {
	props, pos, err := ParseTypedCLIArgs([]string{
		"positional-first",
		"title=Fix bug",
		"status=in_progress",
		"query=a=b",
		"expr=a:=b",
		"empty=",
		`tags:=["ui","tasks"]`,
		"priority:=1",
		"enabled:=true",
		"disabled:=false",
		`meta:={"a":1}`,
		"cleared:=null",
		"Fix a=b bug",
		"https://example.com/search?q=1",
		"--flag=keep",
		"--",
		"after=dashdash",
	})
	if err != nil {
		t.Fatalf("ParseTypedCLIArgs error: %v", err)
	}

	wantPos := []string{
		"positional-first",
		"Fix a=b bug",
		"https://example.com/search?q=1",
		"--flag=keep",
		"after=dashdash",
	}
	if !reflect.DeepEqual(pos, wantPos) {
		t.Fatalf("positional = %#v, want %#v", pos, wantPos)
	}

	if got := props["title"]; got != "Fix bug" {
		t.Errorf("title = %#v, want %q", got, "Fix bug")
	}
	if got := props["status"]; got != "in_progress" {
		t.Errorf("status = %#v, want %q", got, "in_progress")
	}
	if got := props["query"]; got != "a=b" {
		t.Errorf("query = %#v, want %q", got, "a=b")
	}
	if got := props["expr"]; got != "a:=b" {
		t.Errorf("expr = %#v, want %q", got, "a:=b")
	}
	if got := props["empty"]; got != "" {
		t.Errorf("empty = %#v, want empty string", got)
	}
	if !reflect.DeepEqual(props["tags"], []any{"ui", "tasks"}) {
		t.Errorf("tags = %#v, want []any{ui, tasks}", props["tags"])
	}
	if got := props["priority"]; got != float64(1) {
		t.Errorf("priority = %#v, want float64(1)", got)
	}
	if got := props["enabled"]; got != true {
		t.Errorf("enabled = %#v, want true", got)
	}
	if got := props["disabled"]; got != false {
		t.Errorf("disabled = %#v, want false", got)
	}
	if !reflect.DeepEqual(props["meta"], map[string]any{"a": float64(1)}) {
		t.Errorf("meta = %#v, want map[a:1]", props["meta"])
	}
	val, exists := props["cleared"]
	if !exists || val != nil {
		t.Errorf("cleared = (%#v, exists=%v), want (nil, true)", val, exists)
	}
}

func TestParseTypedCLIArgsInvalidJSONNamesKey(t *testing.T) {
	for _, tc := range []struct {
		arg string
		key string
	}{
		{"tags:=[broken", "tags"},
		{"meta:=", "meta"},
		{"count:=123abc", "count"},
	} {
		_, _, err := ParseTypedCLIArgs([]string{tc.arg})
		if err == nil {
			t.Fatalf("%q: expected error, got nil", tc.arg)
		}
		if !strings.Contains(err.Error(), tc.key) {
			t.Errorf("%q: error %q must name key %q", tc.arg, err.Error(), tc.key)
		}
	}
}

func TestCLITypedArgsRecordCreateAndPropsMerge(t *testing.T) {
	h := newCLI(t)
	rec := h.created(
		"record", "create",
		"--kind", "deployment",
		"--props", `{"region":"us","version":"1.0","keep":true}`,
		"title=Release 2",
		"version=2.0",
		`tags:=["ui","tasks"]`,
		"priority:=1",
		"enabled:=true",
		`meta:={"a":1}`,
		"cleared:=null",
	)

	if got := rec.StringProp("title"); got != "Release 2" {
		t.Errorf("title = %q, want Release 2", got)
	}
	if got := rec.StringProp("region"); got != "us" {
		t.Errorf("region = %q, want us (from --props)", got)
	}
	if got := rec.StringProp("version"); got != "2.0" {
		t.Errorf("version = %q, want 2.0 (typed arg overrides --props)", got)
	}
	if !reflect.DeepEqual(rec.Props["tags"], []any{"ui", "tasks"}) {
		t.Errorf("tags = %#v, want [ui tasks]", rec.Props["tags"])
	}
	if got := rec.Props["priority"]; got != float64(1) {
		t.Errorf("priority = %#v, want 1", got)
	}
	if got := rec.Props["enabled"]; got != true {
		t.Errorf("enabled = %#v, want true", got)
	}
	if !reflect.DeepEqual(rec.Props["meta"], map[string]any{"a": float64(1)}) {
		t.Errorf("meta = %#v, want {a:1}", rec.Props["meta"])
	}
	if v, ok := rec.Props["cleared"]; !ok || v != nil {
		t.Errorf("cleared = (%#v, %v), want (nil, true)", v, ok)
	}

	before := h.st.Epoch()
	if _, err := h.run("record", "create", "--kind", "deployment", "meta:={bad"); err == nil || !strings.Contains(err.Error(), "meta") {
		t.Errorf("expected invalid JSON error naming meta, got %v", err)
	}
	if h.st.Epoch() != before {
		t.Error("invalid typed JSON mutated store")
	}
}

func TestCLITypedArgsRecordSet(t *testing.T) {
	h := newCLI(t)
	if _, err := h.run(
		"record", "set",
		"--kind", "task",
		"--id", "task-08",
		"status=review",
		`tags:=["ui","tasks"]`,
		"priority:=1",
		"enabled:=true",
		`meta:={"a":1}`,
	); err != nil {
		t.Fatalf("record set: %v", err)
	}

	rec, err := h.st.Get(t.Context(), domain.Ref{Kind: "task", ID: "task-08"})
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.StringProp("status"); got != "review" {
		t.Errorf("status = %q, want review", got)
	}
	if !reflect.DeepEqual(rec.Props["tags"], []any{"ui", "tasks"}) {
		t.Errorf("tags = %#v, want [ui tasks]", rec.Props["tags"])
	}
	if got := rec.Props["enabled"]; got != true {
		t.Errorf("enabled = %#v, want true", got)
	}
	if !reflect.DeepEqual(rec.Props["meta"], map[string]any{"a": float64(1)}) {
		t.Errorf("meta = %#v, want {a:1}", rec.Props["meta"])
	}

	// Single positional kind + id + single key=val
	if _, err := h.run("record", "set", "task", "task-08", "status=done"); err != nil {
		t.Fatalf("positional record set: %v", err)
	}
	if got := h.prop("task", "task-08", "status"); got != "done" {
		t.Errorf("status after positional set = %q, want done", got)
	}
}

func TestCLITypedArgsTaskCreate(t *testing.T) {
	h := newCLI(t)
	rec := h.created(
		"task", "create",
		"--props", `{"priority":"p2","region":"eu"}`,
		"title=Fix bug",
		"priority=p0",
		"status=in_progress",
		`tags:=["ui","tasks"]`,
		`meta:={"a":1}`,
	)
	if got := rec.StringProp("title"); got != "Fix bug" {
		t.Errorf("title = %q, want Fix bug", got)
	}
	if got := rec.StringProp("priority"); got != "p0" {
		t.Errorf("priority = %q, want p0", got)
	}
	if got := rec.StringProp("status"); got != "in_progress" {
		t.Errorf("status = %q, want in_progress", got)
	}
	if got := rec.StringProp("region"); got != "eu" {
		t.Errorf("region = %q, want eu", got)
	}
	if !reflect.DeepEqual(rec.Props["tags"], []any{"ui", "tasks"}) {
		t.Errorf("tags = %#v, want [ui tasks]", rec.Props["tags"])
	}
	if !reflect.DeepEqual(rec.Props["meta"], map[string]any{"a": float64(1)}) {
		t.Errorf("meta = %#v, want {a:1}", rec.Props["meta"])
	}
}

func TestCLITypedArgsMCPCallAndGenericVerbs(t *testing.T) {
	h := newCLI(t)

	// 1) bright mcp call with pure typed args
	out, err := h.run("mcp", "call", "record.create", "kind=note", "title=MCP Typed", `tags:=["mcp","cli"]`, "enabled:=true")
	if err != nil {
		t.Fatalf("mcp call record.create: %v", err)
	}
	var mcpRes struct {
		Data domain.Record `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &mcpRes); err != nil {
		t.Fatalf("unmarshal mcp result: %v (raw=%s)", err, out)
	}
	if mcpRes.Data.StringProp("title") != "MCP Typed" {
		t.Errorf("mcp title = %q", mcpRes.Data.StringProp("title"))
	}
	if !reflect.DeepEqual(mcpRes.Data.Props["tags"], []any{"mcp", "cli"}) {
		t.Errorf("mcp tags = %#v", mcpRes.Data.Props["tags"])
	}
	if mcpRes.Data.Props["enabled"] != true {
		t.Errorf("mcp enabled = %#v", mcpRes.Data.Props["enabled"])
	}

	// 2) bright mcp call combining JSON object + typed args override
	out, err = h.run("mcp", "call", "record.create", `{"kind":"note","props":{"a":1,"b":2}}`, "title=Merged", "b:=99")
	if err != nil {
		t.Fatalf("mcp call merged: %v", err)
	}
	mcpRes = struct {
		Data domain.Record `json:"data"`
	}{}
	if err := json.Unmarshal([]byte(out), &mcpRes); err != nil {
		t.Fatalf("unmarshal merged mcp result: %v", err)
	}
	if mcpRes.Data.Props["a"] != float64(1) || mcpRes.Data.Props["b"] != float64(99) || mcpRes.Data.StringProp("title") != "Merged" {
		t.Errorf("merged props = %#v", mcpRes.Data.Props)
	}

	// 3) bright mcp call record.set with typed args
	if _, err := h.run("mcp", "call", "record.set", "kind=task", "id=task-08", "status=review", `meta:={"via":"mcp"}`); err != nil {
		t.Fatalf("mcp call record.set: %v", err)
	}
	rec, err := h.st.Get(t.Context(), domain.Ref{Kind: "task", ID: "task-08"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.StringProp("status") != "review" || !reflect.DeepEqual(rec.Props["meta"], map[string]any{"via": "mcp"}) {
		t.Errorf("after mcp record.set: status=%q meta=%#v", rec.StringProp("status"), rec.Props["meta"])
	}

	// 4) Generic noun verb (`bright project create ...`) and `bright action run`
	proj := h.created("project", "create", "title=Bright Core", "color=emerald", "icon=✦")
	if proj.StringProp("title") != "Bright Core" || proj.StringProp("color") != "emerald" || proj.StringProp("icon") != "✦" {
		t.Errorf("project create props = %#v", proj.Props)
	}
	note := h.created("action", "run", "record.create", "kind=note", "title=Via Action Run", "count:=4")
	if note.StringProp("title") != "Via Action Run" || note.Props["count"] != float64(4) {
		t.Errorf("action run props = %#v", note.Props)
	}
}

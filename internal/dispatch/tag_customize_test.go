package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestTagChoosesTheAgentAndIsFilledInByTheNoun(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, pipeline.NewEngine(st, nil, nil))
	run := func(action string, args map[string]any) domain.Record {
		t.Helper()
		res, err := d.Execute(ctx, action, args)
		if err != nil {
			t.Fatalf("%s %v: %v", action, args, err)
		}
		rec, _ := res.Data.(domain.Record)
		return rec
	}

	task := run("task.create", map[string]any{"title": "Port the parser #agy"})
	for _, c := range []struct {
		action string
		args   map[string]any
		want   string
	}{
		{"task.dispatch_agent", map[string]any{"id": task.ID}, "antigravity"},
		{"task.dispatch_agent", map[string]any{"id": task.ID, "harness": "codex"}, "codex"},
		{"pane.spawn", map[string]any{"taskId": task.ID}, "antigravity"},
		{"pane.spawn", map[string]any{"prompt": "look at this #neon"}, "antigravity"},
		{"pane.spawn", map[string]any{"prompt": "what does `a #neon` do"}, "claude"},
	} {
		if pane := run(c.action, c.args); pane.StringProp("harness") != c.want {
			t.Errorf("%s %v started %q, want %q", c.action, c.args, pane.StringProp("harness"), c.want)
		}
	}

	quoted := run("task.create", map[string]any{"title": "Explain `a #agy`"})
	if pane := run("pane.spawn", map[string]any{"taskId": quoted.ID}); !quoted.HasTag("agy") || pane.StringProp("harness") != "claude" {
		t.Errorf("a quoted tag of the task started %q", pane.StringProp("harness"))
	}
	saved := quoted.Clone().Props
	saved["title"] = "Explain `a #agy` and `a #neon`"
	if rec, err := st.Patch(ctx, quoted.Ref(), saved); err != nil || !rec.HasTag("neon") {
		t.Fatalf("saved %v: %v", rec.Props, err)
	}
	if pane := run("pane.spawn", map[string]any{"taskId": quoted.ID}); pane.StringProp("harness") != "claude" {
		t.Errorf("a tag that a full save quotes started %q", pane.StringProp("harness"))
	}
	run("tag.add", map[string]any{"kind": "task", "id": quoted.ID, "tag": "agy"})
	if pane := run("pane.spawn", map[string]any{"taskId": quoted.ID}); pane.StringProp("harness") != "antigravity" {
		t.Errorf("a tag that was given started %q", pane.StringProp("harness"))
	}

	run("tag.customize", map[string]any{"tag": "#fable", "prop": "profileId", "value": "claude-opus"})
	pane := run("pane.spawn", map[string]any{"prompt": "write it #fable"})
	opus, err := st.Get(ctx, domain.Ref{Kind: "profile", ID: "claude-opus"})
	if err != nil || pane.StringProp("model") != opus.StringProp("model") {
		t.Errorf("model %q, want %q (%v)", pane.StringProp("model"), opus.StringProp("model"), err)
	}

	run("tag.customize", map[string]any{"tag": "fable", "part": "fills_in", "noun": "task", "prop": "priority", "value": "p0"})
	tag := run("tag.customize", map[string]any{"tag": "fable", "prop": "strip", "value": "true"})
	if got := run("task.create", map[string]any{"title": "Draft #fable the plan"}); got.StringProp("priority") != "p0" || got.Title() != "Draft the plan" {
		t.Errorf("made %v by %v", got.Props, tag.Props)
	}
	if tag = run("tag.customize", map[string]any{"tag": "fable", "part": "fills_in", "noun": "task", "prop": "priority", "clear": true}); tag.Props[domain.TagFillsIn] != nil {
		t.Errorf("still fills in %v", tag.Props[domain.TagFillsIn])
	}
	if _, err := d.Execute(ctx, "tag.customize", map[string]any{"tag": "fable", "part": "fills_in", "noun": "task", "prop": "nosuch", "value": "1"}); err == nil {
		t.Error("a property that tasks do not have was accepted")
	}
}

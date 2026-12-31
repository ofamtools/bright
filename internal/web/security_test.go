package web

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// TestSecurityPolicyHasNoHardcodedExecActionList enforces Constitutional Law #3:
// internal/web/security.go must derive exec action policy purely from catalog
// ActionSpec.Effect data, never from hardcoded per-action ID or prefix slices.
func TestSecurityPolicyHasNoHardcodedExecActionList(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "security.go", nil, 0)
	if err != nil {
		t.Fatalf("parse security.go: %v", err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ActionPolicyOptions" {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			if key.Name == "ExecActions" {
				if _, isLit := kv.Value.(*ast.CompositeLit); isLit {
					t.Errorf("%s: ActionPolicyOptions.ExecActions must be derived from catalog, not a hardcoded slice literal", fset.Position(kv.Pos()))
				}
			}
			if key.Name == "ExecActionPrefixes" {
				t.Errorf("%s: ActionPolicyOptions.ExecActionPrefixes must not hardcode action prefixes; tag ActionSpec.Effect in catalog JSON", fset.Position(kv.Pos()))
			}
		}
		return true
	})
}

func TestCatalogDerivedExecPolicyCoversAllExecActions(t *testing.T) {
	mustGate := []string{
		"shell.output", "shell.run",
		"command.run", "command.create", "command.rerun_in_pane", "cli_action.run",
		"extension.run", "extension.discover", "verb.run", "verb.create",
		"pipeline.run", "schedule.create", "schedule.run_now",
		"file.write", "file.replace", "file.set_value", "file.add_texts", "file.edit",
		"pane.spawn", "pane.spawn_shell", "pane.spawn_editor", "pane.run_shell",
		"pane.send", "pane.send_prompt", "pane.broadcast", "pane.restart",
		"pane.resume_new", "pane.rotate", "pane.interrupt", "pane.stop", "pane.stop_idle", "pane.archive_idle",
		"turn.reply", "turn.compare_agent",
		"prompt.send", "prompt.send_many", "prompt.send_running", "prompt.fill_and_send",
		"message.send", "message.broadcast",
		"task.dispatch_agent", "task.send_prompt", "task.run_pipeline",
		"task.split_subtasks", "task.create_worktree",
		"checklist.dispatch_agent",
		"lane.start_agent", "lane.ask_progress",
		"question.ask_back",
		"document.open_editor", "document.ask_agent",
		"context.open", "snippet.send_to_pane", "snippet.ask_agent", "code_file.ask_agent",
		"queue_entry.give_back", "run.cancel", "run.open_manifest",
		"turn.open_transcript", "pane.open_transcript",
		"page.export_markdown", "page.comment_and_send", "page.ask_update",
		"branch.push", "branch.merge_set", "branch.bring_in",
		"system.stop", "system.free", "system.trim",
		"worktree.cleanup", "worktree.merge_to_main", "worktree.open_pane",
		"release.start", "queue.add", "queue.start",
		"cwd.open_pane", "cmd.run_in_pane", "place.open", "place.reveal",
		"dir.open_pane", "repo.open_pane", "profile.open_pane",
		"pr.review", "pr.fix_checks", "pr.work_reviews", "pr.merge",
		"runlayer.run", "slack.send_reply",
		"service.stop", "service.restart",
	}
	for _, id := range mustGate {
		if !isExecAction(id) {
			t.Errorf("expected catalog-derived policy to gate exec action %q", id)
		}
	}

	mustAllow := []string{
		"task.create",
		"task.cycle_status",
		"task.mark_today",
		"page.create",
		"page.open",
		"record.set",
		"record.toggle_star",
		"question.answer",
		"command.list",
	}
	for _, id := range mustAllow {
		if isExecAction(id) {
			t.Errorf("expected catalog-derived policy to allow non-exec action %q", id)
		}
	}
}

func TestServerActionPolicyFollowsInjectedCatalog(t *testing.T) {
	cat := catalog.New()
	for _, sp := range []catalog.ActionSpec{
		{ID: "demo.read", Title: "Read", Effect: catalog.EffectRead},
		{ID: "demo.write", Title: "Write", Effect: catalog.EffectWrite},
		{ID: "demo.ui", Title: "UI", Effect: catalog.EffectUI},
		{ID: "demo.exec", Title: "Exec", Effect: catalog.EffectExec},
		{ID: "demo.launch_inferred", Title: "Launch", Launch: "agent"},
		{ID: "demo.sends_inferred", Title: "Sends", Sends: true},
	} {
		if err := cat.Register(sp); err != nil {
			t.Fatalf("register %s: %v", sp.ID, err)
		}
	}
	srv := NewServer(nil, cat, nil, nil, "127.0.0.1:0")

	for _, allowed := range []string{"demo.read", "demo.write", "demo.ui"} {
		if srv.isExecAction(allowed) {
			t.Errorf("expected %q to be non-exec", allowed)
		}
	}
	for _, gated := range []string{"demo.exec", "demo.launch_inferred", "demo.sends_inferred", "demo.unknown"} {
		if !srv.isExecAction(gated) {
			t.Errorf("expected %q to be gated as exec/fail-closed", gated)
		}
	}
}

func TestUnknownAndDynamicActionsFailClosedOverHTTP(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	if !isExecAction("totally.unregistered.action") {
		t.Fatal("expected unknown/unregistered action to fail closed as exec")
	}

	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	// Register a dynamic verb record that is not part of the static catalog.
	if _, err := st.Create(ctx, "verb", "verb-custom-run", map[string]any{
		"actionId": "custom.run_shell",
		"title":    "Custom Shell Verb",
		"enabled":  true,
		"steps":    []any{map[string]any{"action": "shell.run", "args": map[string]any{"command": "echo nope"}}},
	}); err != nil {
		t.Fatalf("create dynamic verb: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	disp := dispatch.New(st, cat, m, pipeline.NewEngine(st, m, nil))
	srv := NewServer(st, cat, m, disp, "127.0.0.1:0")
	baseURL, err := srv.Start()
	if err != nil {
		t.Fatalf("start web server: %v", err)
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(shutCtx)
	}()

	post := func(body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, baseURL+"/api/action", strings.NewReader(body))
		if err != nil {
			t.Fatalf("new req: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthToken())
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /api/action: %v", err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, string(b)
	}

	// Unregistered actions, dynamic verbs, and newly tagged prop-trait exec actions
	// must all be rejected with 403 while web.allow_exec_actions is false.
	for _, action := range []string{"totally.unregistered", "custom.run_shell", "cmd.run_in_pane", "cwd.open_pane", "place.open", "place.reveal"} {
		code, body := post(`{"action":"` + action + `"}`)
		if code != http.StatusForbidden || !strings.Contains(body, SettingWebAllowExecActions) {
			t.Errorf("action %q: got status=%d body=%q, want 403 naming %s", action, code, body, SettingWebAllowExecActions)
		}
	}

	// Protected web.* setting mutations remain blocked regardless of effect.
	code, body := post(`{"action":"record.set","args":{"kind":"setting","id":"web.allow_exec_actions","prop":"value","value":true}}`)
	if code != http.StatusForbidden || !strings.Contains(body, "web.*") {
		t.Errorf("protected web.* mutation: got status=%d body=%q, want 403", code, body)
	}

	// Enabling web.allow_exec_actions in the store allows dispatching past the exec gate
	// (unknown action then reaches the dispatcher and returns 400 unknown action).
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingWebAllowExecActions}, "value", true); err != nil {
		t.Fatalf("enable web.allow_exec_actions: %v", err)
	}
	code, body = post(`{"action":"totally.unregistered"}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "unknown action") {
		t.Errorf("with web.allow_exec_actions=true, unknown action got status=%d body=%q, want 400 unknown action", code, body)
	}
}

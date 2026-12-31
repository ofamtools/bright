package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func newExtensionTestDispatcher(t *testing.T) (*Dispatcher, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return New(st, catalog.NewDefault(), nil, nil), st
}

func writeFakeExecutable(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, []byte("#!/bin/sh\necho '{}'\n"), mode); err != nil {
		t.Fatalf("write fake executable %s: %v", name, err)
	}
	return full
}

func TestExtensionDiscoverPATHAndSyncRecords(t *testing.T) {
	ctx := context.Background()
	disp, st := newExtensionTestDispatcher(t)

	// Verify seeded nouns & setting exist.
	for _, nounID := range []string{"extension", "cli_action"} {
		if _, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: nounID}); err != nil {
			t.Fatalf("expected seeded noun:%s, got %v", nounID, err)
		}
	}
	settingRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingExtensionsEnabled})
	if err != nil || !settingRec.BoolProp("value") {
		t.Fatalf("expected seeded setting:%s=true, got %+v err=%v", SettingExtensionsEnabled, settingRec, err)
	}

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	gitBin := writeFakeExecutable(t, dir1, "mabuchii-git", 0o755)
	_ = writeFakeExecutable(t, dir2, "mabuchii-git", 0o755)     // shadowed by dir1
	_ = writeFakeExecutable(t, dir1, "mabuchii-nonexec", 0o644) // not executable -> skipped
	_ = writeFakeExecutable(t, dir1, "other-tool", 0o755)       // wrong prefix -> skipped
	brokenBin := writeFakeExecutable(t, dir2, "mabuchii-broken", 0o755)

	var seenCalls []ExtensionExecRequest
	restore := SetExtensionExecRunner(func(_ context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
		seenCalls = append(seenCalls, req)
		switch req.Binary {
		case gitBin:
			return ExtensionExecResult{
				Stdout: `{
					"name": "git",
					"title": "Git Extension",
					"version": "0.4.0",
					"description": "Git helpers",
					"actions": [
						{"id": "status", "title": "Git Status", "outputMode": "capture"},
						{"id": "git.sync", "title": "Sync Branch", "params": [{"name": "remote", "required": true}]}
					]
				}`,
				ExitCode: 0,
			}, nil
		case brokenBin:
			return ExtensionExecResult{
				Stderr:   "boom",
				ExitCode: 2,
			}, nil
		default:
			t.Fatalf("unexpected binary invoked: %s", req.Binary)
			return ExtensionExecResult{}, nil
		}
	})
	defer restore()

	res, err := disp.Execute(ctx, "extension.discover", map[string]any{
		"pathDirs": dir1 + string(os.PathListSeparator) + dir2,
	})
	if err != nil {
		t.Fatalf("extension.discover: %v", err)
	}
	if len(seenCalls) != 2 {
		t.Fatalf("expected 2 catalog invocations (deduped mabuchii-git + mabuchii-broken), got %d", len(seenCalls))
	}
	if !strings.Contains(res.Message, "Discovered 2 extension(s), synced 2 CLI action(s)") {
		t.Fatalf("unexpected discovery message: %q", res.Message)
	}

	// Upserted extension record is inspectable and typed.
	gitExt, err := st.Get(ctx, domain.Ref{Kind: "extension", ID: "ext-git"})
	if err != nil {
		t.Fatalf("get ext-git: %v", err)
	}
	if gitExt.StringProp("binary") != "mabuchii-git" || gitExt.IntProp("actionCount") != 2 || gitExt.StringProp("status") != domain.ExtensionStatusReady {
		t.Fatalf("unexpected ext-git props: %+v", gitExt.Props)
	}

	// Broken extension is surfaced transparently with status=error.
	brokenExt, err := st.Get(ctx, domain.Ref{Kind: "extension", ID: "ext-broken"})
	if err != nil {
		t.Fatalf("get ext-broken: %v", err)
	}
	if brokenExt.StringProp("status") != domain.ExtensionStatusError || !strings.Contains(brokenExt.StringProp("lastError"), "boom") {
		t.Fatalf("unexpected ext-broken props: %+v", brokenExt.Props)
	}

	// Synced cli_action records exist and are related to ext-git.
	actRec, err := st.Get(ctx, domain.Ref{Kind: "cli_action", ID: "cli-git-sync"})
	if err != nil {
		t.Fatalf("get cli-git-sync: %v", err)
	}
	if actRec.StringProp("extensionId") != "ext-git" || actRec.StringProp("actionId") != "git.sync" {
		t.Fatalf("unexpected cli-git-sync props: %+v", actRec.Props)
	}
	rels, err := st.Related(ctx, gitExt.Ref(), edgeProvidesAction)
	if err != nil || len(rels) != 2 {
		t.Fatalf("expected 2 provides relations on ext-git, got %d err=%v", len(rels), err)
	}

	// CLIActionSpecs projects enabled cli_actions cleanly.
	specs := disp.CLIActionSpecs(ctx)
	if len(specs) != 2 {
		t.Fatalf("expected 2 CLIActionSpecs, got %d", len(specs))
	}
}

func TestExtensionDiscoverSkipsExecUnderBrightNoExec(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	dir := t.TempDir()
	_ = writeFakeExecutable(t, dir, "mabuchii-demo", 0o755)

	report, err := DiscoverPATHExtensions(context.Background(), []string{dir}, nil)
	if err != nil {
		t.Fatalf("DiscoverPATHExtensions under MABUCHII_NO_EXEC: %v", err)
	}
	if !report.SkippedExec {
		t.Fatal("expected report.SkippedExec=true when MABUCHII_NO_EXEC=1 and runner is nil")
	}
	if len(report.Extensions) != 0 {
		t.Fatalf("expected 0 executed extensions when skipped, got %d", len(report.Extensions))
	}
}

func TestExtensionRunPassesJSONArgsAndParsesJSONResult(t *testing.T) {
	ctx := context.Background()
	disp, st := newExtensionTestDispatcher(t)

	extSpec := domain.ExtensionSpec{
		ID:      "ext-deploy",
		Name:    "deploy",
		Title:   "Deploy Extension",
		Binary:  "mabuchii-deploy",
		Path:    "/usr/local/bin/mabuchii-deploy",
		Enabled: true,
		Status:  domain.ExtensionStatusReady,
		Actions: []domain.ExtensionActionSpec{
			{
				ID:         "deploy.rollout",
				Name:       "rollout",
				Noun:       "deploy",
				Verb:       "rollout",
				Title:      "Rollout",
				OutputMode: domain.CLIActionOutputCapture,
				Params: []catalog.ParamSpec{
					{Name: "env", Type: "string", Required: true, Enum: []string{"staging", "prod"}},
					{Name: "dryRun", Type: "bool", Default: false},
				},
			},
		},
	}
	if _, err := st.Upsert(ctx, "extension", extSpec.ID, extSpec.ToProps()); err != nil {
		t.Fatalf("upsert ext-deploy: %v", err)
	}

	var gotReq ExtensionExecRequest
	restore := SetExtensionExecRunner(func(_ context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
		gotReq = req
		return ExtensionExecResult{
			Stdout:   `{"deployed":true,"release":"r42"}`,
			ExitCode: 0,
		}, nil
	})
	defer restore()

	res, err := disp.Execute(ctx, "extension.run", map[string]any{
		"extension": "deploy",
		"action":    "rollout",
		"args":      map[string]any{"env": "staging"},
	})
	if err != nil {
		t.Fatalf("extension.run: %v", err)
	}
	if gotReq.Binary != "/usr/local/bin/mabuchii-deploy" || len(gotReq.Args) != 2 || gotReq.Args[0] != "rollout" {
		t.Fatalf("unexpected exec request: %+v", gotReq)
	}
	if !strings.Contains(gotReq.Args[1], `"env":"staging"`) || !strings.Contains(gotReq.Args[1], `"dryRun":false`) {
		t.Fatalf("expected JSON args with defaults, got %q", gotReq.Args[1])
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map Data, got %T", res.Data)
	}
	parsed, ok := data["json"].(map[string]any)
	if !ok || parsed["release"] != "r42" {
		t.Fatalf("expected parsed JSON release=r42, got %+v", data["json"])
	}

	// Missing required param fails before exec.
	if _, err := disp.Execute(ctx, "extension.run", map[string]any{
		"extension": "deploy",
		"action":    "rollout",
		"args":      map[string]any{},
	}); err == nil || !strings.Contains(err.Error(), "missing required parameter") {
		t.Fatalf("expected missing required parameter error, got %v", err)
	}
}

func TestCLIActionRunModesCaptureSnippetInteractiveAndDisabled(t *testing.T) {
	ctx := context.Background()
	disp, st := newExtensionTestDispatcher(t)

	_, err := st.Create(ctx, "cli_action", "cli-greet", map[string]any{
		"title":      "Greet Target",
		"actionId":   "greet.target",
		"command":    "echo hello $who --env $env",
		"outputMode": "capture",
		"enabled":    true,
		"params":     `[{"name":"who","type":"string","required":true},{"name":"env","type":"string","default":"dev"}]`,
	})
	if err != nil {
		t.Fatalf("create cli_action: %v", err)
	}

	var lastReq ExtensionExecRequest
	restore := SetExtensionExecRunner(func(_ context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
		lastReq = req
		return ExtensionExecResult{
			Stdout:   "hello world --env prod\n",
			ExitCode: 0,
		}, nil
	})
	defer restore()

	// 1. capture mode (resolved by canonical actionId as well as record ID).
	res, err := disp.Execute(ctx, "cli_action.run", map[string]any{
		"id":   "greet.target",
		"args": map[string]any{"who": "world", "env": "prod"},
	})
	if err != nil {
		t.Fatalf("cli_action.run capture: %v", err)
	}
	if lastReq.Command != "echo hello 'world' --env 'prod'" {
		t.Fatalf("unexpected expanded command: %q", lastReq.Command)
	}
	data := res.Data.(map[string]any)
	if data["stdout"] != "hello world --env prod\n" || data["outputMode"] != domain.CLIActionOutputCapture {
		t.Fatalf("unexpected capture data: %+v", data)
	}

	// 2. snippet mode persists a linked snippet record, and a % in the title stays as it is.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "cli_action", ID: "cli-greet"}, "title", "Greet 100% %s"); err != nil {
		t.Fatal(err)
	}
	snipRes, err := disp.Execute(ctx, "cli_action.run", map[string]any{
		"id":         "cli-greet",
		"outputMode": "snippet",
		"args":       map[string]any{"who": "world"},
	})
	if err != nil {
		t.Fatalf("cli_action.run snippet: %v", err)
	}
	snipData := snipRes.Data.(map[string]any)
	snipID, _ := snipData["snippetId"].(string)
	if snipID == "" {
		t.Fatalf("expected snippetId in snippet mode response: %+v", snipData)
	}
	if want := "Ran Greet 100% %s (exit 0) -> snippet:" + snipID; snipRes.Message != want {
		t.Fatalf("snippet message = %q, want %q", snipRes.Message, want)
	}
	snipRec, err := st.Get(ctx, domain.Ref{Kind: "snippet", ID: snipID})
	if err != nil {
		t.Fatalf("get created snippet: %v", err)
	}
	if !strings.Contains(snipRec.StringProp("body"), "hello world") {
		t.Fatalf("unexpected snippet body: %q", snipRec.StringProp("body"))
	}

	// 3. interactive mode spawns/records a shell pane with the expanded command.
	interRes, err := disp.Execute(ctx, "cli_action.run", map[string]any{
		"id":         "cli-greet",
		"outputMode": "interactive",
		"args":       map[string]any{"who": "alice"},
	})
	if err != nil {
		t.Fatalf("cli_action.run interactive: %v", err)
	}
	paneRec, ok := interRes.Data.(domain.Record)
	if !ok || paneRec.Kind != "pane" || paneRec.StringProp("command") != "echo hello 'alice' --env 'dev'" {
		t.Fatalf("expected interactive shell pane with expanded command, got %+v", interRes.Data)
	}

	// 4. Disabling setting:extensions.enabled blocks execution cleanly.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingExtensionsEnabled}, "value", false); err != nil {
		t.Fatalf("disable extensions.enabled: %v", err)
	}
	if _, err := disp.Execute(ctx, "cli_action.run", map[string]any{
		"id":   "cli-greet",
		"args": map[string]any{"who": "world"},
	}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected disabled error when extensions.enabled=false, got %v", err)
	}
}

func TestExtensionDiscoverSyncsPagesBindingsNounsAndArbitraryBinaries(t *testing.T) {
	ctx := context.Background()
	disp, st := newExtensionTestDispatcher(t)

	// Opt-out setting ui.extension_pages is seeded true.
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.extension_pages"}); err != nil || !rec.BoolProp("value") {
		t.Fatalf("expected seeded setting:ui.extension_pages=true, got %+v err=%v", rec, err)
	}

	dir := t.TempDir()
	jsonBin := writeFakeExecutable(t, dir, "o-json-v3", 0o755)
	customBin := writeFakeExecutable(t, dir, "my-viewer", 0o755)

	// Pre-seed a user-remapped binding to ensure discovery never overwrites user overrides.
	if _, err := st.Upsert(ctx, "binding", "ext.o-json-v3.json-flatten", map[string]any{
		"key": "alt+f", "mode": "minor.tool.o-json-v3", "action": "json.flatten", "enabled": true,
	}); err != nil {
		t.Fatal(err)
	}

	restore := SetExtensionExecRunner(func(_ context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
		switch req.Binary {
		case jsonBin:
			return ExtensionExecResult{
				Stdout: `{
					"name": "o-json-v3", "title": "JSON Studio",
					"pages": [{"id": "pg-o-json", "title": "JSON Studio", "pageKind": "extension"}],
					"bindings": [{"key": "F", "action": "json.flatten", "label": "Flatten"}],
					"nouns": [{"kind": "json_schema", "plural": "JSON Nodes"}]
				}`,
			}, nil
		case customBin:
			return ExtensionExecResult{
				Stdout: `{"name": "my-viewer", "title": "My Viewer", "pages": [{"id": "pg-viewer", "title": "Viewer", "pageKind": "pane", "command": "my-viewer"}]}`,
			}, nil
		default:
			return ExtensionExecResult{ExitCode: 1, Stderr: "unexpected " + req.Binary}, nil
		}
	})
	defer restore()

	if _, err := disp.Execute(ctx, "extension.discover", map[string]any{
		"pathDirs": dir,
		"binaries": []string{customBin},
	}); err != nil {
		t.Fatalf("extension.discover: %v", err)
	}

	pg, err := st.Get(ctx, domain.Ref{Kind: "page", ID: "pg-o-json"})
	if err != nil || pg.StringProp("pageKind") != "extension" || pg.StringProp("binary") != jsonBin {
		t.Fatalf("expected synced extension page pg-o-json, got %+v err=%v", pg, err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "page", ID: "pg-viewer"}); err != nil {
		t.Fatalf("expected explicit binary page pg-viewer, got %v", err)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "json_schema"}); err != nil {
		t.Fatalf("expected synced noun json_schema, got %v", err)
	}
	bindRec, err := st.Get(ctx, domain.Ref{Kind: "binding", ID: "ext.o-json-v3.json-flatten"})
	if err != nil || bindRec.StringProp("key") != "alt+f" {
		t.Fatalf("expected preserved user key remap alt+f, got %+v err=%v", bindRec, err)
	}

	// page.create also supports kind=extension and kind=pane.
	if _, err := disp.Execute(ctx, "page.create", map[string]any{
		"title": "CSV Sheet", "slug": "csv-sheet", "kind": "extension", "binary": "o-csv-v3", "args": []string{"sales.csv"},
	}); err != nil {
		t.Fatalf("page.create kind=extension: %v", err)
	}
}

func TestCLIActionRunBlocksShellInjectionEndToEnd(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "")
	t.Setenv("MAB_NO_EXEC", "")
	ctx := context.Background()
	disp, st := newExtensionTestDispatcher(t)

	marker := filepath.Join(t.TempDir(), "pwned")
	templates := []struct {
		id      string
		command string
		prefix  string
		suffix  string
	}{
		{id: "cli-inject-unquoted", command: "printf '%s' {{msg}}"},
		{id: "cli-inject-dquoted", command: `printf '%s' "{{msg}}"`},
		{id: "cli-inject-dquoted-wrap", command: `printf '%s' "pre-{{msg}}-post"`, prefix: "pre-", suffix: "-post"},
		{id: "cli-inject-squoted", command: `printf '%s' '{{msg}}'`},
		{id: "cli-inject-dollar", command: "printf '%s' $msg"},
	}
	payloads := []string{
		"ok; touch " + marker,
		"ok && touch " + marker,
		"ok | touch " + marker,
		"$(touch " + marker + ")",
		"`touch " + marker + "`",
		`"$(touch ` + marker + `)"`,
		`'; touch ` + marker + `; echo '`,
		"line1\ntouch " + marker,
	}

	for _, tmpl := range templates {
		if _, err := st.Create(ctx, "cli_action", tmpl.id, map[string]any{
			"title":      tmpl.id,
			"actionId":   "test." + tmpl.id,
			"command":    tmpl.command,
			"outputMode": "capture",
			"enabled":    true,
			"params":     `[{"name":"msg","type":"string","required":true}]`,
		}); err != nil {
			t.Fatalf("create %s: %v", tmpl.id, err)
		}
		for _, payload := range payloads {
			res, err := disp.Execute(ctx, "cli_action.run", map[string]any{
				"id":   tmpl.id,
				"args": map[string]any{"msg": payload},
			})
			if err != nil {
				t.Fatalf("%s with payload %q: %v", tmpl.id, payload, err)
			}
			data := res.Data.(map[string]any)
			wantOut := tmpl.prefix + payload + tmpl.suffix
			if gotOut, _ := data["stdout"].(string); gotOut != wantOut {
				t.Fatalf("%s stdout = %q, want %q", tmpl.id, gotOut, wantOut)
			}
			if _, statErr := os.Stat(marker); statErr == nil {
				t.Fatalf("shell injection executed for %s with payload %q", tmpl.id, payload)
			}
		}
	}
}

package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

func TestShellRunnerDialogPreviewsContextualCWDAndSubmitsModes(t *testing.T) {
	ctx := context.Background()
	a, st, m := newRealShellTestApp(t)

	projDir := t.TempDir()
	proj, err := st.Create(ctx, "project", "proj-tui-sh", map[string]any{
		"title": "TUI Shell Proj",
		"cwd":   projDir,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	// Configure default output mode via setting.
	if _, err := st.Upsert(ctx, "setting", dispatch.SettingShellDefaultOutputMode, map[string]any{
		"title": "Shell Default Output Mode",
		"value": dispatch.ShellOutputTempArtifact,
	}); err != nil {
		t.Fatalf("upsert setting: %v", err)
	}
	a.ui.activeProjectFilter = proj.ID
	a.reloadCache()

	// Open the shell runner dialog and inspect its fields & CWD preview.
	a.openShellRunnerDialog()
	fp, ok := formPage(a)
	if !ok {
		t.Fatalf("expected open form dialog for shell runner, got overlay=%q", a.ui.overlay)
	}
	title := fp.Record().Title()
	if !strings.Contains(title, "(project)") {
		t.Fatalf("expected contextual CWD source preview in title, got %q", title)
	}
	fields := fp.Fields()
	if len(fields) < 3 {
		t.Fatalf("expected at least 3 fields (command, outputMode, cwd), got %d", len(fields))
	}
	if fields[0].Name != "command" || fields[1].Name != "outputMode" || fields[2].Name != "cwd" {
		t.Fatalf("unexpected field order: %+v", fields)
	}
	if domain.FormatValue(fields[1].Value) != dispatch.ShellOutputTempArtifact {
		t.Fatalf("default outputMode = %v, want %q", fields[1].Value, dispatch.ShellOutputTempArtifact)
	}
	if domain.FormatValue(fields[2].Value) != filepath.Clean(projDir) {
		t.Fatalf("preview cwd = %v, want %q", fields[2].Value, filepath.Clean(projDir))
	}

	// Submit temp_artifact via injectable runner.
	restore := dispatch.SetShellExecRunner(func(ctx context.Context, cwd, command string) (dispatch.ShellExecResult, error) {
		return dispatch.ShellExecResult{
			Output:   "captured from dialog: " + command,
			ExitCode: 0,
			Duration: 11 * time.Millisecond,
		}, nil
	})
	defer restore()

	// Edit field 0 (command) and submit with ctrl+s.
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	typeKeys(a, "echo hello-dialog")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+s"})

	if a.over.dialogOpen() {
		t.Fatalf("expected shell runner dialog closed after submit")
	}
	snips, err := st.List(ctx, domain.Query{Kind: "snippet", Limit: 50})
	if err != nil {
		t.Fatalf("list snippets: %v", err)
	}
	foundSnip := false
	for _, s := range snips {
		if s.Title() == "$ echo hello-dialog" && s.BoolProp("temporary") && s.StringProp("cwd") == filepath.Clean(projDir) {
			foundSnip = true
			break
		}
	}
	if !foundSnip {
		t.Fatalf("expected temporary snippet created from dialog submit, got %+v", snips)
	}

	// Verify prompt_save submission creates a saved command record.
	a.runShellRunnerSubmission(map[string]any{
		"command":    "git diff --stat",
		"outputMode": dispatch.ShellOutputPromptSave,
		"cwd":        projDir,
		"title":      "Diff Stat",
	}, "", "", proj.ID)

	cmds, err := st.List(ctx, domain.Query{Kind: "command", Limit: 50})
	if err != nil {
		t.Fatalf("list commands: %v", err)
	}
	foundCmd := false
	for _, c := range cmds {
		if c.Title() == "Diff Stat" && c.StringProp("command") == "git diff --stat" {
			foundCmd = true
			break
		}
	}
	if !foundCmd {
		t.Fatalf("expected saved command created from prompt_save submit, got %+v", cmds)
	}

	// Verify interactive submission spawns a live pane in mux.
	a.runShellRunnerSubmission(map[string]any{
		"command":    "echo LIVE_TUI_SHELL",
		"outputMode": dispatch.ShellOutputInteractive,
		"cwd":        projDir,
	}, "", "", proj.ID)

	if len(m.List()) == 0 {
		t.Fatalf("expected live shell pane spawned for interactive mode")
	}
}

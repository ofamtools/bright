package tailorpanes

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

type fakeRotateMux struct {
	mu           sync.Mutex
	panes        map[string]mux.PaneInfo
	statusSeq    []string
	clearedTexts []string
	sentLines    []string
}

func (f *fakeRotateMux) SetDirtyCallback(func(string))              {}
func (f *fakeRotateMux) SetStateChangeCallback(mux.StateChangeFunc) {}
func (f *fakeRotateMux) Spawn(mux.SpawnOptions) (mux.PaneInfo, error) {
	return mux.PaneInfo{}, nil
}
func (f *fakeRotateMux) Write(string, []byte) error { return nil }
func (f *fakeRotateMux) SendLine(_ string, text string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sentLines = append(f.sentLines, text)
	return nil
}
func (f *fakeRotateMux) ClearAndDeliver(_ string, text string, _ bool) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearedTexts = append(f.clearedTexts, text)
	return true, nil
}
func (f *fakeRotateMux) Resize(string, int, int) error { return nil }
func (f *fakeRotateMux) Stop(string) error             { return nil }
func (f *fakeRotateMux) Close(string) error            { return nil }
func (f *fakeRotateMux) StopAll()                      {}
func (f *fakeRotateMux) Detach() error                 { return nil }
func (f *fakeRotateMux) IsRemote() bool                { return false }
func (f *fakeRotateMux) List() []mux.PaneInfo          { return nil }
func (f *fakeRotateMux) Get(id string) (mux.PaneInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.panes[id]
	if ok && len(f.statusSeq) > 0 {
		p.Status = f.statusSeq[0]
		f.statusSeq = f.statusSeq[1:]
		f.panes[id] = p
	}
	return p, ok
}
func (f *fakeRotateMux) SnapshotCells(string, []vt.Cell) (vt.Snapshot, error) {
	return vt.Snapshot{}, nil
}
func (f *fakeRotateMux) SnapshotText(string) (string, error)       { return "", nil }
func (f *fakeRotateMux) RecentLines(string, int) ([]string, error) { return nil, nil }

func openRotateTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	_, _ = st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: SettingPaneRotateResetWaitMs}, "value", 0)
	_, _ = st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: SettingPaneRotatePollMs}, "value", 10)
	return st
}

func TestPaneRotateValidation(t *testing.T) {
	st := openRotateTestStore(t)
	ctx := t.Context()
	pane, err := st.Create(ctx, "pane", "p-dead", map[string]any{"title": "Worker", "harness": "claude", "runStatus": "exited"})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}
	fm := &fakeRotateMux{panes: map[string]mux.PaneInfo{
		pane.ID: {ID: pane.ID, Title: "Worker", Harness: "claude", Alive: false, Status: "exited"},
	}}
	env := tailorkit.Env{Store: st, Mux: fm}

	if _, err := Run(ctx, env, "pane.rotate", map[string]any{}); err == nil || !strings.Contains(err.Error(), "id is required") {
		t.Fatalf("missing id error = %v, want id is required", err)
	}
	if _, err := Run(ctx, env, "pane.rotate", map[string]any{"id": pane.ID, "mode": "wipe"}); err == nil || !strings.Contains(err.Error(), "invalid mode") {
		t.Fatalf("invalid mode error = %v, want invalid mode", err)
	}
	if _, err := Run(ctx, env, "pane.rotate", map[string]any{"id": pane.ID}); err == nil || !strings.Contains(err.Error(), "pane.resume_new") || !strings.Contains(err.Error(), "pane.restart") {
		t.Fatalf("exited pane error = %v, want suggestion for pane.resume_new/pane.restart", err)
	}
}

func TestBuildRotatePromptComposition(t *testing.T) {
	dir := t.TempDir()
	handoff := filepath.Join(dir, "handoff.md")
	if err := os.WriteFile(handoff, []byte("# Handoff\nResume step 3."), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := buildRotatePrompt("Keep going", "", dir)
	if err != nil || got != "Keep going" {
		t.Fatalf("prompt only = (%q, %v)", got, err)
	}

	got, err = buildRotatePrompt("", handoff, dir)
	if err != nil || !strings.Contains(got, handoff) || !strings.Contains(got, "resume") {
		t.Fatalf("handoff only = (%q, %v)", got, err)
	}

	got, err = buildRotatePrompt("Focus on tests", "handoff.md", dir)
	if err != nil || !strings.Contains(got, "handoff.md") || !strings.Contains(got, "Focus on tests") {
		t.Fatalf("combined relative handoff = (%q, %v)", got, err)
	}

	if _, err := buildRotatePrompt("", filepath.Join(dir, "missing.md"), dir); err == nil {
		t.Fatal("expected error for missing handoff file")
	}
	if _, err := buildRotatePrompt("", dir, dir); err == nil {
		t.Fatal("expected error when handoff path is a directory")
	}
}

func TestPaneRotateClearAndCompactDispatch(t *testing.T) {
	st := openRotateTestStore(t)
	ctx := t.Context()
	dir := t.TempDir()
	handoff := filepath.Join(dir, "handoff.md")
	if err := os.WriteFile(handoff, []byte("Resume from commit abc."), 0o600); err != nil {
		t.Fatal(err)
	}
	pane, err := st.Create(ctx, "pane", "p-live", map[string]any{
		"title": "Builder", "harness": "claude", "runStatus": "idle", "cwd": dir,
	})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}

	// 1. Default clear mode waits for running -> idle, sends /clear, waits idle, delivers handoff resume prompt.
	fm := &fakeRotateMux{
		panes: map[string]mux.PaneInfo{
			pane.ID: {ID: pane.ID, Title: "Builder", Harness: "claude", Alive: true, Status: "running", Cwd: dir},
		},
		// Initial Get (liveness) -> running; pre-clear poll 1 -> running; pre-clear poll 2 -> idle; post-clear poll -> idle.
		statusSeq: []string{"running", "running", "idle", "idle"},
	}
	var sentArgs []map[string]any
	env := tailorkit.Env{
		Store: st,
		Mux:   fm,
		Execute: func(_ context.Context, actionID string, args map[string]any) (tailorkit.Outcome, error) {
			if actionID != "pane.send" {
				t.Fatalf("unexpected Execute action %q", actionID)
			}
			sentArgs = append(sentArgs, args)
			return tailorkit.Outcome{Message: "Sent", Done: domain.Record{Kind: "turn", ID: "turn-1"}}, nil
		},
	}

	out, err := Run(ctx, env, "pane.rotate", map[string]any{
		"id":          pane.ID,
		"handoffPath": handoff,
		"prompt":      "Continue shipping",
	})
	if err != nil {
		t.Fatalf("pane.rotate clear: %v", err)
	}
	if len(fm.clearedTexts) != 1 || fm.clearedTexts[0] != "/clear" {
		t.Fatalf("clearedTexts = %v, want [/clear]", fm.clearedTexts)
	}
	if len(sentArgs) != 1 || sentArgs[0]["id"] != pane.ID {
		t.Fatalf("pane.send args = %+v", sentArgs)
	}
	sentText, _ := sentArgs[0]["text"].(string)
	if !strings.Contains(sentText, handoff) || !strings.Contains(sentText, "Continue shipping") {
		t.Fatalf("resume prompt = %q, want handoff + prompt", sentText)
	}
	updated, err := st.Get(ctx, pane.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if updated.StringProp("lastRotateMode") != "clear" || updated.StringProp("lastRotatedAt") == "" {
		t.Fatalf("pane rotate metadata = mode:%q at:%q", updated.StringProp("lastRotateMode"), updated.StringProp("lastRotatedAt"))
	}
	if out.Data != nil {
		t.Fatalf("mutating action should set Done, not Data: %+v", out)
	}

	// 2. Compact mode without prompt sends /compact and records a done system turn without calling pane.send.
	fm.clearedTexts = nil
	fm.statusSeq = []string{"idle", "idle", "running", "idle"}
	sentArgs = nil
	out, err = Run(ctx, env, "pane.rotate", map[string]any{
		"id":   pane.ID,
		"mode": "compact",
	})
	if err != nil {
		t.Fatalf("pane.rotate compact: %v", err)
	}
	if len(fm.clearedTexts) != 1 || fm.clearedTexts[0] != "/compact" {
		t.Fatalf("clearedTexts = %v, want [/compact]", fm.clearedTexts)
	}
	if len(sentArgs) != 0 {
		t.Fatalf("expected no pane.send without prompt/handoff, got %+v", sentArgs)
	}
	updated, _ = st.Get(ctx, pane.Ref())
	if updated.StringProp("lastRotateMode") != "compact" {
		t.Fatalf("lastRotateMode = %q, want compact", updated.StringProp("lastRotateMode"))
	}
	if !strings.Contains(out.Message, "/compact") {
		t.Fatalf("unexpected message: %q", out.Message)
	}
	turns, err := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": pane.ID}})
	if err != nil || len(turns) != 1 || turns[0].StringProp("prompt") != "/compact" || turns[0].StringProp("status") != "done" {
		t.Fatalf("expected 1 done /compact rotation turn, got %+v (err=%v)", turns, err)
	}
}

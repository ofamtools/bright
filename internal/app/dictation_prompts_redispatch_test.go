package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
)

func TestPromptSendWorksOnFocusedPaneLiveOrDetachedAndInTextbox(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueOff)

	p1, _ := st.Create(ctx, "pane", "pane-one", map[string]any{"title": "Worker One", "harness": "claude"})
	p2, _ := st.Create(ctx, "pane", "pane-two", map[string]any{"title": "Worker Two", "harness": "codex"})
	m.panes = append(m.panes,
		mux.PaneInfo{ID: p1.ID, Title: "Worker One", Harness: "claude", Status: "running", Alive: true},
		mux.PaneInfo{ID: p2.ID, Title: "Worker Two", Harness: "codex", Status: "running", Alive: true},
	)
	_, _ = st.Create(ctx, "prompt", "pr-1", map[string]any{"title": "Check Build", "body": "Run go build now"})
	_, _ = st.Create(ctx, domain.DictationKind, "dict-1", map[string]any{"title": "Voice Fix", "transcript": "Fix the flake"})

	// 1. Non-live focused pane on Agents: alt+' opens unified picker and sends selected dictation to focused pane.
	a.ui.page = pageAgents
	a.reloadCache()
	var sink bytes.Buffer
	a.RenderFrame(&sink)
	a.tell(pageAgents, page.Select{Index: 1}) // focus Worker Two (non-live)
	a.HandleKeyForTest(keymap.Key{Name: "alt+'"})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected alt+' to open Saved Prompts & Dictations picker, got overlay=%q", a.ui.overlay)
	}
	items := pickerItems(a)
	if len(items) < 3 {
		t.Fatalf("expected Record + prompt + dictation in picker, got %+v", items)
	}
	// Pick "Voice Fix" (filter & enter).
	typeText(a, "Voice Fix")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.sent) != 1 || m.sent[0] != "pane-two|Fix the flake" {
		t.Fatalf("expected dictation sent to focused non-live pane-two, got %+v", m.sent)
	}

	// 2. Live PTY mode on Worker Two: ctrl+a p opens picker and sends saved prompt to Worker Two.
	a.ui.attachTerminal(p2.ID)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected ctrl+a p from live PTY to open picker, got overlay=%q", a.ui.overlay)
	}
	typeText(a, "Check Build")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.sent) != 2 || m.sent[1] != "pane-two|Run go build now" {
		t.Fatalf("expected prompt sent to live focused pane-two, got %+v", m.sent)
	}

	// 3. Live PTY mode on Worker Two: ctrl+a ' opens Dictation modal targeting Worker Two!
	a.ui.attachTerminal(p2.ID)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "'", Rune: '\''})
	if !a.over.dictationOpen() {
		t.Fatalf("expected ctrl+a ' from live PTY to open dictation modal, got overlay=%q", a.ui.overlay)
	}
	if f := dictationShown(t, a); f.Extra["route"] != domain.DictationRoutePane {
		t.Fatalf("expected dictation route=pane from live pane, got %+v", f.Extra)
	}
	pressKeys(a, "esc")

	// 4. Focused textbox (Feed composer) via ctrl+x p inserts selected prompt/dictation into composer.
	a.ui.page = pageFeed
	a.reloadCache()
	a.RenderFrame(&sink)
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+x"})
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected ctrl+x p to open Saved Prompts & Dictations picker, got overlay=%q", a.ui.overlay)
	}
	typeText(a, "Voice Fix")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if got := a.composer.Text(); !strings.Contains(got, "Fix the flake") {
		t.Fatalf("expected dictation inserted into composer, got %q", got)
	}
}

func TestRecordingAutoSavesDictationAndMirrorsAsPrompt(t *testing.T) {
	a, _ := newDictationApp(t)
	a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})
	pressKeys(a, "r")
	waitForDictation(t, a, domain.DictationRecording)
	pressKeys(a, "r")
	waitForDictation(t, a, domain.DictationReady)
	// Even if user closes with Esc without pressing Enter, recorded dictation is already in the bank & prompts!
	pressKeys(a, "esc")

	dicts, err := a.store.List(t.Context(), domain.Query{Kind: domain.DictationKind})
	if err != nil || len(dicts) != 1 || dicts[0].StringProp("transcript") != "hello world" {
		t.Fatalf("expected recorded dictation auto-saved to bank, got %+v (%v)", dicts, err)
	}
	if pid := dicts[0].StringProp("promptId"); pid == "" {
		t.Fatalf("expected auto-saved dictation mirrored as prompt, props=%+v", dicts[0].Props)
	}
}

func TestTaskRedispatchPickerOffersNotifyAndSpawn(t *testing.T) {
	ctx := context.Background()
	a, st, m := newFeedTestRig(t)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueOff)

	tk, _ := st.Create(ctx, "task", "tk-redisp", map[string]any{"title": "Main Feature", "status": "in_progress"})
	sub, _ := st.Create(ctx, "task", "tk-sub-new", map[string]any{"title": "New Subtask", "status": "todo", "level": 2, "parentId": tk.ID})
	activePane, _ := st.Create(ctx, "pane", "pane-active", map[string]any{"title": "Original Agent", "harness": "claude", "taskId": tk.ID})
	m.panes = append(m.panes, mux.PaneInfo{ID: activePane.ID, Title: "Original Agent", Harness: "claude", TaskID: tk.ID, Status: "running", Alive: true})

	a.ui.page = pageTasks
	a.reloadCache()
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	// Triggering task.dispatch_agent on an already-dispatched task opens the 2-option picker.
	a.executeActionForTarget("task.dispatch_agent", nil, tk, true)
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected re-dispatch choice picker, got overlay=%q", a.ui.overlay)
	}
	items := pickerItems(a)
	if len(items) != 2 || items[0].ID != "notify" || items[1].ID != "spawn" {
		t.Fatalf("expected notify/spawn choices, got %+v", items)
	}

	// Pick row 0 (notify): notifies active pane without spawning a second pane.
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 0 {
		t.Fatalf("notify choice must not spawn a new pane, spawned=%d", len(m.spawned))
	}
	if len(m.sent) != 1 || !strings.HasPrefix(m.sent[0], activePane.ID+"|") || !strings.Contains(m.sent[0], sub.ID) {
		t.Fatalf("expected notification sent to %s mentioning %s, got %+v", activePane.ID, sub.ID, m.sent)
	}

	// Trigger again and pick row 1 (spawn): opens launch dialog, enter spawns peer + notifies original.
	a.executeActionForTarget("task.dispatch_agent", nil, tk, true)
	typeText(a, "spawn")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if _, ok := a.over.activeLaunchPage(); !ok {
		t.Fatalf("expected Launch modal after picking spawn, got overlay=%q", a.ui.overlay)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(m.spawned) != 1 {
		t.Fatalf("expected 1 new peer pane spawned, got %d", len(m.spawned))
	}
	if !strings.Contains(m.spawned[0].InitialPrompt, activePane.ID) {
		t.Fatalf("expected spawned peer prompt to name %s", activePane.ID)
	}
	if len(m.sent) != 2 || !strings.HasPrefix(m.sent[1], activePane.ID+"|") {
		t.Fatalf("expected heads-up sent to %s, got %+v", activePane.ID, m.sent)
	}
}

package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/pipeline"
)

// pickByFilter types into the filter of the open picker, leaves the filter and picks the first row.
func pickByFilter(a *App, text string) {
	if !a.ui.overlayInsert {
		pressKeys(a, "/")
	}
	typeText(a, text)
	pressKeys(a, "enter", "enter")
}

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
	for i := range 2 { // focus Worker Two (non-live), wherever the list has it
		if a.tell(pageAgents, page.Select{Index: i}); a.focusedPaneID() == p2.ID {
			break
		}
	}
	if rec, _ := a.focusedRecord(); rec.ID != p2.ID {
		t.Fatalf("the page has %s focused, want %s", rec.ID, p2.ID)
	}
	a.HandleKeyForTest(keymap.Key{Name: "alt+'"})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected alt+' to open Saved Prompts & Dictations picker, got overlay=%q", a.ui.overlay)
	}
	items := pickerItems(a)
	if len(items) < 3 {
		t.Fatalf("expected Record + prompt + dictation in picker, got %+v", items)
	}
	// Pick "Voice Fix" (filter & enter).
	pickByFilter(a, "Voice Fix")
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
	pickByFilter(a, "Check Build")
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
	pressKeys(a, "i")
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+x"})
	a.HandleKeyForTest(keymap.Key{Name: "p", Rune: 'p'})
	if a.ui.overlay != overlayPicker {
		t.Fatalf("expected ctrl+x p to open Saved Prompts & Dictations picker, got overlay=%q", a.ui.overlay)
	}
	pickByFilter(a, "Voice Fix")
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

// The page below the live pane has another pane focused: the text still goes to the live one.
func TestLivePaneKeysSendToTheLivePane(t *testing.T) {
	a, st, m := newFeedTestRig(t)
	_, _ = st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueOff)
	for _, id := range []string{"pane-live", "pane-focused"} {
		_, _ = st.Create(t.Context(), "pane", id, map[string]any{"title": id, "harness": "claude"})
		m.add(id, id, "", "running")
	}
	_, _ = st.Create(t.Context(), "prompt", "pr-1", map[string]any{"title": "Check Build", "body": "Run go build now"})
	for _, id := range []pageID{pageAgents, pageFeed} { // the feed has a textbox as well
		for _, key := range []string{"p", "'"} {
			m.sent = nil
			a.ui.page = id
			a.reloadCache()
			a.RenderFrame(&bytes.Buffer{})
			live := "pane-live"
			if a.focusedPaneID() == live {
				live = "pane-focused"
			}
			a.ui.attachTerminal(live)
			pressKeys(a, "ctrl+a", key)
			if key == "p" {
				pickByFilter(a, "Check Build")
			} else {
				a.tellDictation(page.DictationLoaded{Transcript: "Run go build now"})
				pressKeys(a, "enter")
			}
			if len(m.sent) != 1 || m.sent[0] != live+"|Run go build now" {
				t.Errorf("%s, ctrl+a %s: sent %q, want it in %s", id, key, m.sent, live)
			}
		}
	}
}

func TestTextFromTheBankIsNotSavedAgain(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	ctx := t.Context()
	if _, err := a.dispatcher.Execute(ctx, "dictation.save", map[string]any{"transcript": "Fix the flake"}); err != nil {
		t.Fatal(err)
	}
	voice, _ := st.List(ctx, domain.Query{Kind: domain.DictationKind})
	mirror := domain.Ref{Kind: "prompt", ID: voice[0].StringProp("promptId")}
	_, _ = st.Patch(ctx, mirror, map[string]any{"title": "My flake prompt"})
	_, _ = st.Create(ctx, "prompt", "pr-1", map[string]any{"title": "Check Build", "body": "Run go build now"})
	count := func(kind string) int {
		recs, err := st.List(ctx, domain.Query{Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		return len(recs)
	}
	prompts := count("prompt")
	reuse := func(title string, edit ...string) {
		t.Helper()
		a.reloadCache()
		a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})
		pressKeys(a, "b")
		pickByFilter(a, title)
		if dictationShown(t, a).EditText == "" {
			t.Fatalf("%q was not loaded", title)
		}
		pressKeys(a, append(edit, "enter")...)
	}
	check := func(what string, dictations, more int) {
		t.Helper()
		if d, p := count(domain.DictationKind), count("prompt"); d != dictations || p != prompts+more {
			t.Fatalf("%s: %d dictations and %d prompts, want %d and %d", what, d, p, dictations, prompts+more)
		}
	}
	reuse("My flake prompt")
	reuse("Check Build")
	check("sent as they were", 1, 0)
	if rec, _ := st.Get(ctx, mirror); rec.Title() != "My flake prompt" {
		t.Errorf("sending it again renamed the prompt to %q", rec.Title())
	}

	reuse("My flake prompt", "i", "!", "esc")
	check("a changed dictation", 1, 0)
	if rec, _ := st.Get(ctx, mirror); rec.StringProp("body") != "Fix the flake!" {
		t.Errorf("the change did not reach the prompt: %q", rec.StringProp("body"))
	}
	reuse("Check Build", "i", "!", "esc")
	check("a changed prompt is a new text", 2, 1)
	if rec, _ := st.Get(ctx, domain.Ref{Kind: "prompt", ID: "pr-1"}); rec.StringProp("body") != "Run go build now" {
		t.Errorf("the saved prompt was changed to %q", rec.StringProp("body"))
	}
}

// noEnterMux is a hubMux that also records which panes got text without enter.
type noEnterMux struct {
	*hubMux
	noEnter []string
}

func (m *noEnterMux) SendLine(id, text string, submit bool) error {
	err := m.hubMux.SendLine(id, text, submit)
	if err == nil && !submit {
		m.noEnter = append(m.noEnter, id)
	}
	return err
}

func TestPromptSendToANamedPane(t *testing.T) {
	_, st, hub := newFeedTestRig(t)
	m := &noEnterMux{hubMux: hub}
	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, m, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, m, pipe)})
	a.SetSize(140, 42)
	ctx := t.Context()
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueOff)
	_, _ = st.Create(ctx, "pane", "pane-one", map[string]any{"title": "Worker One", "harness": "claude"})
	m.add("pane-one", "Worker One", "", "running")
	a.ui.page = pageFeed
	a.reloadCache()
	a.RenderFrame(&bytes.Buffer{})
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if _, ok := a.activeTextTarget(true); !ok {
		t.Fatal("no textbox is focused")
	}
	args := map[string]any{"text": "Run it", "paneId": "pane-one", "submit": false}
	if _, handled, err := a.handleUIAction("prompt.send", args); !handled || err != nil {
		t.Fatalf("handled %v, %v", handled, err)
	}
	if len(m.sent) != 1 || m.sent[0] != "pane-one|Run it" || len(m.noEnter) != 1 || a.composer.Text() != "" {
		t.Fatalf("sent %q, without enter %q, composer %q", m.sent, m.noEnter, a.composer.Text())
	}
	m.sendErr = errors.New("the pane is gone")
	if _, handled, err := a.handleUIAction("prompt.send", args); !handled || !errors.Is(err, m.sendErr) {
		t.Fatalf("handled %v, err = %v, want the error of the pane", handled, err)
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
	pickByFilter(a, "spawn")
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

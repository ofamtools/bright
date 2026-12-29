package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

// newDictationApp has a recorder and a transcriber that are small scripts. The transcriber
// waits while the file that hold names is there.
func newDictationApp(t *testing.T) (a *App, hold string) {
	t.Helper()
	bin := t.TempDir()
	hold = filepath.Join(bin, "hold")
	for name, script := range map[string]string{
		"ffmpeg":      "#!/bin/sh\nfor wav; do :; done\nhead -c 4096 /dev/zero > \"$wav\"\nexec cat > /dev/null\n",
		"mlx_whisper": "#!/bin/sh\nwhile [ -e '" + hold + "' ]; do sleep 0.02; done\necho 'hello world'\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	a = newTestAppWithStore(t, st)
	a.SetSize(140, 40)
	t.Cleanup(a.endDictation)
	return a, hold
}

func dictationShown(t *testing.T, a *App) page.Facts {
	t.Helper()
	p, ok := a.hosted.dialogOf(overlayDictation)
	if !ok || !a.over.dictationOpen() {
		t.Fatal("the dictation modal is not open")
	}
	return p.Facts(newPageSnapshot(a))
}

func waitForDictation(t *testing.T, a *App, state string) page.Facts {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		a.drainAudioEvents()
		if f := dictationShown(t, a); f.Extra["state"] == state {
			return f
		}
	}
	t.Fatalf("dictation is %s, want %s", dictationShown(t, a).Extra["state"], state)
	return page.Facts{}
}

func (a *App) microphoneOnForTest() bool {
	on, _, _ := a.dispatcher.AudioService().IsRecording()
	return on
}

func TestDictationKeysReachTheModalAndLeaveThePageModeAlone(t *testing.T) {
	a, _ := newDictationApp(t)
	for _, mode := range []string{"normal", "insert"} {
		a.ui.majorMode = mode
		a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})
		for _, step := range []struct{ key, route string }{
			{"1", domain.DictationRouteFocused}, {"2", domain.DictationRoutePane}, {"3", domain.DictationRouteBank},
			{"h", domain.DictationRoutePane}, {"right", domain.DictationRouteBank},
		} {
			pressKeys(a, step.key)
			if got := dictationShown(t, a).Extra["route"]; got != step.route {
				t.Errorf("%s: route %s, want %s", step.key, got, step.route)
			}
		}
		pressKeys(a, "i", "1", "h")
		if f := dictationShown(t, a); !a.ui.overlayInsert || f.EditText != "1h" {
			t.Errorf("typing: insert %v, text %q", a.ui.overlayInsert, f.EditText)
		}
		pressKeys(a, "esc")
		if a.ui.overlayInsert || a.ui.majorMode != mode {
			t.Errorf("after esc: insert %v, the page is in %s, want %s", a.ui.overlayInsert, a.ui.majorMode, mode)
		}
		pressKeys(a, "i", "alt+enter")
		if a.over.dialogOpen() || a.ui.majorMode != mode {
			t.Errorf("after sending: open %v, the page is in %s, want %s", a.over.dialogOpen(), a.ui.majorMode, mode)
		}
	}
}

func TestACancelledTranscriptionDoesNotReachTheNextDictation(t *testing.T) {
	a, hold := newDictationApp(t)
	if err := os.WriteFile(hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})
	pressKeys(a, "r")
	waitForDictation(t, a, domain.DictationRecording)
	pressKeys(a, "r")
	waitForDictation(t, a, domain.DictationTranscribing)
	pressKeys(a, "r")
	if a.microphoneOnForTest() || dictationShown(t, a).Extra["state"] != domain.DictationTranscribing {
		t.Error("r during a transcription started something new")
	}

	// The old answer is ready, but not applied, when the modal is closed and opened again.
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if late := a.audio.take(); len(late) > 0 {
			pressKeys(a, "esc")
			a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})
			for _, fn := range late {
				a.audio.later(fn)
			}
			break
		}
	}
	a.drainAudioEvents()
	if f := dictationShown(t, a); f.EditText != "" || f.Extra["state"] != domain.DictationIdle {
		t.Errorf("the new modal shows %q, %s", f.EditText, f.Extra["state"])
	}
}

func TestARecordingStopsByItself(t *testing.T) {
	a, _ := newDictationApp(t)
	if _, err := a.store.Create(t.Context(), "setting", domain.DictationMaxSecondsSetting, map[string]any{"title": "Longest", "value": 30}); err != nil {
		t.Fatal(err)
	}
	record := func() {
		t.Helper()
		a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})
		pressKeys(a, "r")
		waitForDictation(t, a, domain.DictationRecording)
	}

	record()
	a.watchDictation(time.Now().Add(25 * time.Second))
	if !a.microphoneOnForTest() {
		t.Fatal("stopped before the longest time")
	}
	a.watchDictation(time.Now().Add(31 * time.Second))
	if f := waitForDictation(t, a, domain.DictationReady); f.EditText != "hello world" || a.microphoneOnForTest() {
		t.Errorf("after the longest time: %q, microphone %v", f.EditText, a.microphoneOnForTest())
	}
	pressKeys(a, "esc")

	record()
	a.ui.overlay = overlayPalette // takes the place of the modal
	a.drainAudioEvents()
	if a.microphoneOnForTest() {
		t.Error("the microphone is on without its modal")
	}
}

func TestDictationPreservesTypedTextAndSupportsRegisterInsert(t *testing.T) {
	a, _ := newDictationApp(t)
	a.openDictationModal(map[string]any{"route": domain.DictationRouteBank})

	// 1. Register insert inside Dictation [INSERT] textbox must succeed (never "No active textbox").
	a.storeRegister("a", domain.RegisterEntry{
		Kind: domain.RegisterText,
		Text: "/tmp/shot.png",
	})
	pressKeys(a, "i", "h", "i")
	a.insertRegisterIntoActiveTarget("a")
	if strings.Contains(a.ui.statusMsg, "No active textbox") {
		t.Fatalf("dictation insert textbox rejected register insert: %q", a.ui.statusMsg)
	}
	if got := dictationShown(t, a).EditText; got != "hi/tmp/shot.png" {
		t.Fatalf("after register insert in dictation = %q, want %q", got, "hi/tmp/shot.png")
	}

	// 2. Subsequent dictation transcription must APPEND/INSERT at caret — NEVER wipe out typed text!
	pressKeys(a, "esc", "r")
	waitForDictation(t, a, domain.DictationRecording)
	pressKeys(a, "r")
	got := waitForDictation(t, a, domain.DictationReady).EditText
	if got != "hi/tmp/shot.png hello world" {
		t.Fatalf("transcription wiped out existing text: got %q, want %q", got, "hi/tmp/shot.png hello world")
	}
}

func TestUsageSummaryRoutesToUsageDashboardWhenEnabled(t *testing.T) {
	a, _ := newDictationApp(t)
	a.switchPage(pageTasks)
	a.showAnswer("usage.summary", nil, dispatch.Result{ActionID: "usage.summary", Message: "ok"})
	if a.ui.currentPage() != pageUsage {
		t.Fatalf("usage.summary with ui.usage_dashboard_page=true landed on %q, want %q", a.ui.currentPage(), pageUsage)
	}
}

func TestResultPlainObjectRowPopulatesInspector(t *testing.T) {
	a, _ := newDictationApp(t)
	a.SetSize(180, 40)
	a.ui.inspectorOpen = true
	a.tell(pageResult, page.Answered{Answer: page.Answer{
		Action: "custom.report",
		Title:  "Custom summary",
		Data: map[string]any{
			"rows": []map[string]any{
				{"title": "Google · Gemini", "status": "ok", "tokensUsed": 2154939},
				{"title": "Anthropic · Claude", "status": "ok", "tokensUsed": 71848400764},
			},
		},
	}})
	a.switchPage(pageResult)
	rec, ok := a.focusedRecord()
	if !ok {
		t.Fatal("expected plain Result row to populate focusedRecord so Inspector is never blank")
	}
	if rec.Title() != "Google · Gemini" || rec.StringProp("status") != "ok" {
		t.Fatalf("unexpected focused Result record: title=%q props=%+v", rec.Title(), rec.Props)
	}
}

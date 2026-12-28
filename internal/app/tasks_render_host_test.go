package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
)

func (u *hubUI) inlineNotesSetting() bool {
	u.t.Helper()
	rec, err := u.st.Get(context.Background(), domain.Ref{Kind: "setting", ID: "ui.tasks_inline_notes"})
	if err != nil {
		u.t.Fatal(err)
	}
	return rec.BoolProp("value")
}

// z n opens the notes of the focused task only, on the page and in the modal. Only --global
// changes the setting for every task.
func TestTaskNotesToggleActsOnTheFocusedTask(t *testing.T) {
	for _, modal := range []bool{false, true} {
		u := newHub(t, 160, 50)
		for _, id := range []string{"one", "two"} {
			u.add("task", id, map[string]any{"title": "Task " + id, "status": "in_progress", "notes": "a\nb\nc\nd\ne\n" + id + "-6\n" + id + "-7"})
		}
		u.set("setting", "ui.tasks_hub_notes", "value", false)
		u.selectTask("one")
		if modal {
			u.press("T")
			if !u.a.ui.tasksModalOpen() {
				t.Fatal("T did not open the Tasks modal")
			}
		}
		u.wantNoText("before z n", u.region(0, u.w), "more note lines")
		u.press("z", "n")
		if u.inlineNotesSetting() {
			t.Fatalf("modal=%v: z n changed the setting for every task", modal)
		}
		if got := strings.Count(u.region(0, u.w), "more note lines"); got != 1 {
			t.Fatalf("modal=%v: z n opened the notes of %d tasks, want 1:\n%s", modal, got, u.region(0, u.w))
		}
		if _, err := u.a.dispatcher.Execute(context.Background(), "task.toggle_notes", map[string]any{"global": true}); err != nil {
			t.Fatal(err)
		}
		if !u.inlineNotesSetting() {
			t.Fatalf("modal=%v: --global did not change the setting", modal)
		}
	}
}

// The linked records come from the index of the page, which knows every noun.
func TestTaskNotesShowALinkedContextRecord(t *testing.T) {
	u := newHub(t, 160, 50)
	u.task("one", "Task one", "in_progress")
	u.add("context", "ctx", map[string]any{"title": "Endpoint facts", "contextType": "note", "taskId": "one"})
	u.set("setting", "ui.tasks_hub_notes", "value", false)
	u.selectTask("one")
	u.press("z", "n")
	if got := u.region(0, u.w); !strings.Contains(got, "◈ Endpoint facts") {
		t.Fatalf("z n does not show the linked context record:\n%s", got)
	}
}

func TestArchivingIdlePanesLetsGoOfTheComposerTarget(t *testing.T) {
	u := newHub(t, 160, 50)
	u.add("pane", "idle", map[string]any{"title": "Idle", "runStatus": "idle"})
	u.a.composer.SetTarget("idle")
	for _, step := range []struct {
		dryRun bool
		want   string
	}{{true, "idle"}, {false, ""}} {
		if err := u.a.runAction("pane.archive_idle", map[string]any{"dryRun": step.dryRun}); err != nil {
			t.Fatal(err)
		}
		if got := u.a.composer.Target(); got != step.want {
			t.Fatalf("dryRun=%v: the target is %q, want %q", step.dryRun, got, step.want)
		}
	}
}

// The gradient moves by itself in the Tasks modal too: the main loop asks the modal when to
// redraw. A shell that runs a command is not an agent and wakes nothing.
func TestTasksModalWakesTheLoopForARunningAgent(t *testing.T) {
	for harness, want := range map[string]bool{"claude": true, "zsh": false} {
		u := newHub(t, 160, 50)
		u.task("busy", "Busy", "in_progress")
		u.add("pane", "worker", map[string]any{"title": "Worker", "harness": harness, "alive": true, "runStatus": "running", "taskId": "busy"})
		u.press("T")
		u.outliner()
		later := time.Now().Add(time.Second)
		if got := u.a.over.modalWakeDue(later); got != want {
			t.Fatalf("%s: modalWakeDue = %v, want %v", harness, got, want)
		}
		if u.a.over.hostedWakeDue(later) {
			t.Fatalf("%s: the covered page must not ask for frames", harness)
		}
	}
}

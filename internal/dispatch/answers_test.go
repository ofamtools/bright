package dispatch

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// newAnswerRig has a plain shell that belongs to the pane of an agent, and one more agent.
func newAnswerRig(t *testing.T) *messageRig {
	r := newMessageRig(t)
	r.set("setting", domain.MessageQueueSetting, "value", domain.QueueAway)
	r.desk.panes = []mux.PaneInfo{
		{ID: "shell", Title: "zsh", Harness: "shell", Alive: true, Shell: mux.ShellPrompt},
		{ID: "claude", Title: "Claude Code", Harness: "claude", Alive: true},
		{ID: "codex", Title: "Codex", Harness: "codex", Alive: true},
	}
	for _, p := range r.desk.panes {
		if _, err := r.st.Create(t.Context(), "pane", p.ID, map[string]any{"title": p.Title}); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *messageRig) question(id, pane string) {
	r.t.Helper()
	if _, err := r.st.Create(r.t.Context(), "question", id, map[string]any{"title": "Which layout?", "paneId": pane, "status": "open", "direction": "from_agent"}); err != nil {
		r.t.Fatal(err)
	}
}

func TestAnswerGoesToTheAgentThatAsked(t *testing.T) {
	for name, asked := range map[string]func(*messageRig){
		"the parent of the shell":        func(r *messageRig) { r.set("pane", "shell", "parentId", "codex") },
		"another pane with the question": func(r *messageRig) { r.question("q2", "codex") },
		"the agent of the task": func(r *messageRig) {
			r.set("pane", "shell", "taskId", "t1")
			r.set("pane", "codex", "taskId", "t1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAnswerRig(t)
			r.question("qst-1", "shell")
			asked(r)
			r.must(true, "question.answer", map[string]any{"id": "qst-1", "answer": "both"})
			if strings.Join(r.desk.to, " ") != "codex" || !strings.Contains(r.desk.sent[0], "Which layout?") {
				t.Fatalf("sent %q to %q", r.desk.sent, r.desk.to)
			}
		})
	}
}

func TestAnswerWithoutACertainAgentWaitsForTheChoice(t *testing.T) {
	r := newAnswerRig(t)
	r.question("qst-1", "shell")
	res := r.must(true, "question.answer_batch", map[string]any{"answers": map[string]any{"qst-1": "both"}})
	ids, _ := res.Meta[MetaNoPane].([]string)
	if len(ids) != 1 {
		t.Fatalf("no choice: %+v", res)
	}
	r.rounds()
	r.must(true, "message.move", map[string]any{"id": ids[0], "paneId": "claude"})
	r.rounds("About the question “Which layout?”: both")
	if strings.Join(r.desk.to, " ") != "claude" {
		t.Fatalf("it went to %q", r.desk.to)
	}
}

func TestOldMessageForAPlainShellNeedsAnOkayAgain(t *testing.T) {
	r := newAnswerRig(t)
	r.desk.typed, r.desk.panes[0].Box = true, mux.BoxUnsure
	id := r.must(true, "pane.send", map[string]any{"id": "shell", "text": "ls"}).Data.(domain.Record).ID
	note := func(want string) {
		t.Helper()
		rec, _ := r.st.Get(t.Context(), domain.Ref{Kind: "message", ID: id})
		if got := rec.StringProp("note"); got != want {
			t.Fatalf("note %q, want %q", got, want)
		}
	}
	r.rounds()
	note("Mabuchii cannot tell if the line of that shell is empty") // an okayed message says it too

	r.desk.typed, r.desk.panes[0].Shell = false, mux.ShellProgram
	r.clock = r.clock.Add(time.Hour)
	r.rounds()
	note(domain.NoteTooLate)
	if got := r.state(id); got != domain.MessageWaiting {
		t.Fatalf("it is %s", got)
	}
}

// The courier has listed the message for the old pane when the user moves it.
func TestMovedMessageNeverReachesTheOldPane(t *testing.T) {
	for _, mode := range []string{domain.QueueAsk, domain.QueueAway} {
		t.Run(mode, func(t *testing.T) {
			r := newAnswerRig(t)
			r.set("setting", domain.MessageQueueSetting, "value", mode)
			id := r.must(false, "pane.send", map[string]any{"id": "codex", "text": "hello"}).Data.(domain.Record).ID
			if mode == domain.QueueAsk {
				r.must(true, "message.approve", map[string]any{"id": id})
			}
			moved := false
			r.desk.during = func() {
				moved = true
				r.must(true, "message.move", map[string]any{"id": id, "paneId": "claude"})
			}
			r.rounds("hello")
			if got := strings.Join(r.desk.to, " "); !moved || got != "claude" || r.state(id) != domain.MessageSent {
				t.Fatalf("moved %v, it went to %q and is %s", moved, got, r.state(id))
			}
		})
	}
}

// An archived pane is found by its ID, but it can never get a message.
func TestMessageDoesNotWaitForAnArchivedPane(t *testing.T) {
	r := newAnswerRig(t)
	r.set("setting", domain.MessageQueueSetting, "value", domain.QueueAsk)
	id := r.must(false, "pane.send", map[string]any{"id": "codex", "text": "hello"}).Data.(domain.Record).ID
	archive := func(pane string) {
		t.Helper()
		r.must(true, "record.delete", map[string]any{"kind": "pane", "id": pane})
	}

	archive("claude")
	if _, err := r.run(t.Context(), true, "message.move", map[string]any{"id": id, "paneId": "claude"}); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Fatalf("the move to an archived pane gives %v", err)
	}
	if got := r.state(id); got != domain.MessageWaiting {
		t.Fatalf("after the refused move it is %s", got)
	}

	r.must(true, "message.approve", map[string]any{"id": id})
	archive("codex") // after the okay
	r.rounds()
	rec, _ := r.st.Get(t.Context(), domain.Ref{Kind: "message", ID: id})
	if rec.StringProp("state") != domain.MessageWaiting || rec.StringProp("note") != domain.NotePaneEnded {
		t.Fatalf("it is %s: %q", rec.StringProp("state"), rec.StringProp("note"))
	}
}

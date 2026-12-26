package dispatch

import (
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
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
	note("Bright cannot tell if the line of that shell is empty") // an okayed message says it too

	r.desk.typed, r.desk.panes[0].Shell = false, mux.ShellProgram
	r.clock = r.clock.Add(time.Hour)
	r.rounds()
	note(domain.NoteTooLate)
	if got := r.state(id); got != domain.MessageWaiting {
		t.Fatalf("it is %s", got)
	}
}

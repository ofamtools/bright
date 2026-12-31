package signals

import (
	"context"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
	"ofam.dev/mabuchii/internal/turntext"
)

// claudeTalk is a pane with Claude: its hooks, and the file that it writes.
type claudeTalk struct {
	hookPane
	talk faketalk.Talk
}

func newClaudeTalk(t *testing.T) claudeTalk {
	p, home := atHome(t)
	return claudeTalk{p, faketalk.New(t, home, "s1")}
}

// tell is the hook of a message. run is the work during which it was sent.
func (c claudeTalk) tell(run, text string) {
	c.event(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt_id": run, "prompt": text, "transcript_path": c.talk.Path()})
}

func (c claudeTalk) ask(run, text string) {
	c.talk.Ask(run, text, time.Now())
	c.tell(run, text)
}

func (c claudeTalk) wait(run, text string) {
	c.talk.Wait(text, time.Now())
	c.tell(run, text)
}

func (c claudeTalk) stopped(run, text string) {
	c.event(map[string]any{"hook_event_name": "Stop", "prompt_id": run, "last_assistant_message": text, "transcript_path": c.talk.Path(), "background_tasks": []any{}})
}

func (c claudeTalk) answers(want ...string) []domain.Record {
	c.t.Helper()
	turns := c.turns(len(want))
	for i, tr := range turns {
		if got := tr.StringProp("response"); got != want[i] || tr.StringProp("answeredWith") != "" {
			c.t.Errorf("message %d has %q (with %q), want %q", i+1, got, tr.StringProp("answeredWith"), want[i])
		}
	}
	return turns
}

// The person sends a message while the agent writes its last words. Claude tells it with the ID of
// the work that it is at, and begins with it when that is over.
func TestMessageThatWaitedInLineHasItsOwnAnswer(t *testing.T) {
	for name, late := range map[string]bool{"stop in time": false, "stop handled late": true} {
		t.Run(name, func(t *testing.T) {
			c := newClaudeTalk(t)
			c.ask("a", "Please count the boats")
			c.wait("a", "Now count the ducks too")
			c.talk.Answer("m1", "Four boats.")
			if late {
				c.talk.Ask("b", "Now count the ducks too", time.Now())
			}
			c.stopped("a", "Four boats.")
			turns := c.answers("Four boats.", "")
			if turns[0].StringProp("overBy") != "next" || turns[1].StringProp("textState") != "open" || !turns[1].BoolProp("hookOpen") {
				t.Errorf("after the first stop: %v / %v", turns[0].Props, turns[1].Props)
			}
			if !late {
				c.talk.Ask("b", "Now count the ducks too", time.Now())
			}
			c.ex.Settle(context.Background(), "p")
			c.answers("Four boats.", "")
			c.talk.Answer("m2", "Nine ducks.")
			c.stopped("b", "Nine ducks.")
			turns = c.answers("Four boats.", "Nine ducks.")
			if turns[1].StringProp("promptId") != "b" || turns[1].StringProp("overBy") != "agent" {
				t.Errorf("after the second stop: %v", turns[1].Props)
			}
		})
	}
}

// The agent woke up by itself: no message has the ID of that work but the one that waits.
func TestMessageThatWaitedForWorkWithoutAMessage(t *testing.T) {
	c := newClaudeTalk(t)
	c.ask("a", "Please count the boats")
	c.talk.Answer("m1", "I sent somebody.")
	c.stopped("a", "I sent somebody.")
	c.talk.Ask("n", "<task-notification>he is back</task-notification>", time.Now())
	c.tell("n", "<task-notification>he is back</task-notification>")
	c.wait("n", "Now count the ducks too")
	c.talk.Answer("m2", "Four boats.")
	c.stopped("n", "Four boats.")
	turns := c.answers("I sent somebody.", "", "Four boats.")
	if turns[0].StringProp(domain.TurnPhaseProp) != domain.TurnPhaseStart ||
		turns[2].StringProp(domain.TurnParentIDProp) != turns[0].ID ||
		turns[2].StringProp(domain.TurnPhaseProp) != domain.TurnPhaseEnd {
		t.Errorf("continuation link: root=%v child=%v", turns[0].Props, turns[2].Props)
	}
	c.talk.Ask("b", "Now count the ducks too", time.Now())
	c.talk.Answer("m3", "Nine ducks.")
	c.stopped("b", "Nine ducks.")
	c.answers("I sent somebody.", "Nine ducks.", "Four boats.")
}

// Of the messages that the agent took in during one run the last has the answer, also when Mabuchii
// missed the stop. A message that the person took back has none, and says so.
func TestMessagesOfOneRunAndOneTakenBack(t *testing.T) {
	for _, missed := range []bool{false, true} {
		c := newClaudeTalk(t)
		c.ask("a", "Please count the boats")
		c.wait("a", "And the ducks beside them")
		c.talk.Queue("q", "And the ducks beside them", time.Now())
		c.wait("a", "No, count the geese there")
		c.talk.TakeBack()
		c.talk.Answer("m1", "Four boats, nine ducks.")
		if missed {
			c.talk.Ask("b", "And what is the total now", time.Now())
			c.ex.Settle(context.Background(), "p")
		} else {
			c.stopped("a", "Four boats, nine ducks.")
		}
		turns := c.turns(3)
		if turns[0].StringProp("answeredWith") != turns[1].ID {
			t.Errorf("missed %v: the first: %v", missed, turns[0].Props)
		}
		if got := turntext.Whole(context.Background(), c.st, turns[1]).StringProp("response"); got != "Four boats, nine ducks." {
			t.Errorf("missed %v: the second has %q", missed, got)
		}
		third := turntext.Whole(context.Background(), c.st, turns[2])
		if third.StringProp("response") != "" || !missed && third.StringProp("textNote") != turntext.ErrTakenBack.Error() {
			t.Errorf("missed %v: taken back: %v", missed, third.Props)
		}
	}
}

// The same words twice are two messages, and the file tells them apart by their time.
func TestSameWordsSentAgainAreAnotherMessage(t *testing.T) {
	c := newClaudeTalk(t)
	c.ask("a", "Please go on with it")
	time.Sleep(30 * time.Millisecond)
	c.typed("t2", "Please go on with it")
	c.wait("a", "Please go on with it")
	c.talk.Answer("m1", "Part one.")
	c.stopped("a", "Part one.")
	c.answers("Part one.", "")
	c.talk.Ask("b", "Please go on with it", time.Now())
	c.talk.Answer("m2", "Part two.")
	c.stopped("b", "Part two.")
	c.answers("Part one.", "Part two.")
}

// The tool ended with a message in line. When the agent begins with a newer one, that one is lost.
func TestMessageThatTheToolLostIsNotWaitedFor(t *testing.T) {
	c := newClaudeTalk(t)
	c.ask("a", "Please count the boats")
	c.wait("a", "Now count the ducks too")
	c.talk.Answer("m1", "Four boats.")
	c.stopped("a", "Four boats.")
	c.ask("b", "And what about the geese")
	c.talk.Answer("m2", "No geese.")
	c.stopped("b", "No geese.")
	turns := c.answers("Four boats.", "", "No geese.")
	if turns[1].StringProp("textState") != "screen" || turns[1].BoolProp("hookOpen") {
		t.Errorf("the lost one: %v", turns[1].Props)
	}
}

// Nothing in the file says when the agent began with a message. A wrong answer is worse than none.
func TestMessageWithoutAPlaceGetsNoAnswer(t *testing.T) {
	c := newClaudeTalk(t)
	c.ask("a", "Please count the boats")
	c.talk.Answer("m1", "Four boats.")
	c.stopped("a", "Four boats.")
	c.tell("n", "Now count the ducks too")
	c.stopped("n", "Somebody is back.")
	c.answers("Four boats.", "")
}

// A pane ends while the agent goes on with a message whose place is too far back in its file.
func TestAnswerOfAHookIsWholeWhenThePaneEnds(t *testing.T) {
	c := newClaudeTalk(t)
	c.ask("a", "Please count the boats")
	c.stopped("a", "Seven boats.")
	turn := c.answers("Seven boats.")[0]
	c.set("turn", turn.ID, map[string]any{"textState": "open", "hookOpen": true, "transcriptPath": c.talk.Path() + ".gone"})
	c.set("pane", "p", map[string]any{"runStatus": "exited"})
	c.ex.Settle(context.Background(), "p")
	if tr := c.answers("Seven boats.")[0]; !domain.TurnIsWhole(tr) || tr.BoolProp("hookOpen") || tr.StringProp("overBy") != "pane" {
		t.Errorf("turn: %v", tr.Props)
	}
}

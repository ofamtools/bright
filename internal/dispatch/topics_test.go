package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/topics"
	"ofam.dev/mabuchii/internal/workers"
)

type topicRig struct {
	*messageRig
	sorter *workers.TopicSorter
	inputs []string
	answer string // what the model says next
	at     time.Time
}

func newTopicRig(t *testing.T) *topicRig {
	r := &topicRig{messageRig: newMessageRig(t), at: time.Now()}
	r.sorter = r.courier.topics
	r.sorter.SetAsker(func(_ context.Context, input string, _ workers.AICall) (string, error) {
		r.inputs = append(r.inputs, input)
		if r.answer == "" {
			return "", topics.ErrNoAnswer
		}
		raw, _ := json.Marshal(map[string]any{"result": r.answer, "total_cost_usd": 0.01})
		return string(raw), nil
	})
	return r
}

func (r *topicRig) turn(text string, more map[string]any) domain.Record {
	r.t.Helper()
	r.at = r.at.Add(time.Second)
	props := map[string]any{"prompt": text, "response": "Done.", "paneId": "p1", "status": "answered", "textState": "whole", "overBy": "agent"}
	for k, v := range more {
		props[k] = v
	}
	rec, err := r.st.Create(r.t.Context(), "turn", "", props)
	if err == nil {
		rec, err = r.st.Patch(r.t.Context(), rec.Ref(), map[string]any{"createdAt": r.at.Add(time.Minute).UTC().Format(time.RFC3339)})
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return rec
}

func (r *topicRig) round(answer string) int {
	r.t.Helper()
	r.answer = answer
	n, _ := r.sorter.Round(store.Automatic(r.t.Context()), time.Now())
	return n
}

// about names the topics of a turn, with who linked them.
func (r *topicRig) about(turn domain.Record) string {
	var out []string
	for _, link := range workers.TopicLinksOf(r.t.Context(), r.st, turn.ID) {
		topic, _ := r.st.Get(r.t.Context(), domain.Ref{Kind: "topic", ID: link.TopicID})
		text := topic.Title() + " by " + link.By
		for _, p := range link.Parts {
			text += fmt.Sprintf(" %q", p.Words)
		}
		out = append(out, text)
	}
	slices.Sort(out)
	return strings.Join(out, "; ")
}

func (r *topicRig) expect(turn domain.Record, want string) {
	r.t.Helper()
	if got := r.about(turn); got != want {
		r.t.Errorf("%s is about %s, want %s", turn.StringProp("prompt"), got, want)
	}
}

func newTopicAnswer(title string) string {
	return fmt.Sprintf(`{"exchanges":[{"n":1,"parts":[{"topic":"a"}]}],"new":[{"id":"a","title":%q,"about":"a thing"}]}`, title)
}

func TestFinishedTurnsAreSortedOnce(t *testing.T) {
	r := newTopicRig(t)
	working := r.turn("still being written", map[string]any{"textState": "open", "status": "working", "paneId": "p2"})
	first := r.turn("the export makes a zip", nil)
	if n := r.round(newTopicAnswer("Project export")); n != 1 {
		t.Fatalf("took %d turns", n)
	}
	okay := r.turn("yep do it", nil)
	r.round("")
	r.expect(first, "Project export by model")
	r.expect(okay, "Project export by model")
	r.expect(working, "")
	if r.round("x"); len(r.inputs) != 1 {
		t.Errorf("%d calls for one exchange and an okay", len(r.inputs))
	}
	if _, err := r.st.Undo(t.Context()); err == nil {
		if topics := listKind(t.Context(), r.st, "topic"); len(topics) != 1 {
			t.Error("undo took a topic that the model made")
		}
	}
	// A name that means the same makes no second topic.
	again := r.turn("exports of projects are slow", nil)
	r.round(newTopicAnswer("Project exports page"))
	r.expect(again, "Project export by model")
}

// Sorted again with the same outcome, a turn adds nothing to the history.
func TestALinkIsWrittenOnce(t *testing.T) {
	r := newTopicRig(t)
	turn := r.turn("the export makes a zip", nil)
	r.round(newTopicAnswer("Project export"))
	written := 0
	defer r.st.Subscribe(func(ev domain.Event) {
		if strings.HasPrefix(ev.Kind, "relation.") {
			written++
		}
	})()
	r.must(true, "topic.sort", map[string]any{"turnId": turn.ID})
	r.round(newTopicAnswer("Project export"))
	r.expect(turn, "Project export by model")
	if written != 0 {
		t.Errorf("the same link was written %d more times", written)
	}
}

func TestWhatYouChangeStays(t *testing.T) {
	r := newTopicRig(t)
	turn := r.turn("the export makes a zip, and the footer is too tall", nil)
	r.round(`{"exchanges":[{"n":1,"parts":[{"topic":"a","first":"the export makes a zip","last":"makes a zip"},{"topic":"b","first":"the footer is too tall","last":"is too tall"}]}],"new":[{"id":"a","title":"Export"},{"id":"b","title":"Footer"}]}`)
	r.expect(turn, `Export by model "the export makes a zip,"; Footer by model "the footer is too tall"`)

	id := func(title string) string {
		all, _ := (topicBook{r.st}).all(t.Context())
		rec, _ := all.byName(title)
		return rec.ID
	}
	export := id("Export")
	r.must(true, "topic.rename", map[string]any{"id": export, "title": "Project archive"})
	r.must(true, "topic.unlink", map[string]any{"turnId": turn.ID, "id": id("Footer")})
	r.must(true, "topic.sort", map[string]any{"turnId": turn.ID})
	// The model says the same again, with a topic number and with the old name.
	r.round(`{"exchanges":[{"n":1,"parts":[{"topic":"a","first":"the export makes a zip","last":"makes a zip"},{"topic":"b","first":"the footer is too tall","last":"is too tall"}]}],"new":[{"id":"a","title":"Export"},{"id":"b","title":"Footer"}]}`)
	r.expect(turn, `Project archive by model "the export makes a zip,"`)

	// A wrong topic is changed for a part, and stays so.
	r.must(true, "topic.change", map[string]any{"turnId": turn.ID, "id": export, "topic": "Zip files", "words": "makes a zip"})
	r.expect(turn, `Zip files by owner "the export makes a zip,"`)
	r.must(true, "topic.sort", map[string]any{"turnId": turn.ID})
	r.round(newTopicAnswer("Project archive"))
	r.expect(turn, `Zip files by owner "the export makes a zip,"`)

	// Merged, its links and names go along, also those taken off.
	r.must(true, "topic.create", map[string]any{"title": "Zip parts", "under": id("Zip files")})
	r.must(true, "topic.merge", map[string]any{"id": id("Zip files"), "into": export})
	r.expect(turn, `Project archive by owner "the export makes a zip,"`)
	if parts, _ := r.st.Get(t.Context(), domain.Ref{Kind: "topic", ID: id("Zip parts")}); parts.StringProp("parentId") != export {
		t.Error("a part of the merged topic lost its place")
	}
	other := r.turn("zip files are big", nil)
	r.round(newTopicAnswer("Zip file"))
	r.expect(other, "Project archive by model")

	// A deleted topic does not come back.
	r.must(true, "record.delete", map[string]any{"kind": "topic", "id": id("Footer")})
	third := r.turn("the footer again", nil)
	r.round(newTopicAnswer("Footer"))
	r.expect(third, "")

	if _, err := r.run(t.Context(), true, "topic.move", map[string]any{"id": export, "under": id("Zip parts")}); err == nil {
		t.Error("a topic became a part of its own part")
	}
	said := r.must(true, "topic.turns", map[string]any{"id": export}).Data.(saidRows)
	if len(said) != 2 || said[0].Said[0] != "the export makes a zip," {
		t.Errorf("said about it: %+v", said)
	}
}

func TestTheModelIsNotAskedTooOften(t *testing.T) {
	r := newTopicRig(t)
	r.set("setting", domain.TopicsPerHourSetting, "value", 2)
	first := r.turn("the export", nil)
	if r.round(""); len(r.inputs) != 1 {
		t.Fatalf("%d calls", len(r.inputs))
	}
	if r.round(""); len(r.inputs) != 1 {
		t.Error("it asks again at once after a problem")
	}
	r.sorter.ResetRest()
	for i := range 8 {
		r.turn(fmt.Sprintf("thing number %d", i), map[string]any{"paneId": fmt.Sprintf("p%d", i)})
	}
	if n := r.round(newTopicAnswer("Export")); n != workers.SortBundle {
		t.Errorf("a bundle has %d", n)
	}
	r.expect(first, "Export by model")
	if r.round("x"); len(r.inputs) != 2 {
		t.Error("the limit per hour does not hold")
	}
	r.set("setting", domain.TopicsPerHourSetting, "value", 100)
	r.set("setting", domain.TopicsSetting, "value", false)
	if r.round("x"); len(r.inputs) != 2 {
		t.Error("it asks although it is off")
	}
}

func TestOlderTurnsAreSortedOnlyWhenAsked(t *testing.T) {
	r := newTopicRig(t)
	old := r.turn("the old export", nil)
	if _, err := r.st.Patch(t.Context(), old.Ref(), map[string]any{"createdAt": "2026-01-01T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if r.round("x"); len(r.inputs) != 0 {
		t.Fatal("an old turn went to the model")
	}
	plan := r.must(true, "topic.sort_older", nil)
	if r.round("x"); len(r.inputs) != 0 || !strings.HasPrefix(plan.Message, "1 older exchange(s), about 1 model call(s)") {
		t.Fatalf("the plan did something: %s", plan.Message)
	}
	r.must(true, "topic.sort_older", map[string]any{"run": true})
	r.set("setting", domain.TopicsSetting, "value", false) // what you asked for goes on
	r.round(newTopicAnswer("Export"))
	r.expect(old, "Export by model")
	if plan := r.must(true, "topic.sort_older", nil); !strings.HasPrefix(plan.Message, "0 older") {
		t.Error(plan.Message)
	}
	if status := r.must(true, "topic.status", nil); !strings.Contains(status.Message, "1 exchange(s) in 1 calls today, $0.01 at API prices") {
		t.Error(status.Message)
	}
}

func TestStuckOpenTurnsDoNotStarveOtherPanes(t *testing.T) {
	r := newTopicRig(t)
	// Fill more than the TurnsToSort query window (10 * sortBundle = 60) with older stuck
	// open shell turns and follow-up turns on those same panes.
	for i := range 5 {
		pane := fmt.Sprintf("shell-%d", i)
		r.turn(fmt.Sprintf("open cmd %d", i), map[string]any{
			"paneId": pane, "harness": "shell", "status": "answered", "textState": "open",
		})
		for j := range 13 {
			r.turn(fmt.Sprintf("later shell %d-%d", i, j), map[string]any{
				"paneId": pane, "harness": "shell", "status": "answered", "textState": "screen",
			})
		}
	}
	laterOnBlockedPane := r.turn("still behind open on shell-0", map[string]any{
		"paneId": "shell-0", "harness": "shell", "status": "answered", "textState": "whole",
	})
	finished := r.turn("ship the topic sorter fix", map[string]any{
		"paneId": "agent-1", "harness": "claude", "status": "done", "textState": "whole", "overBy": "agent",
	})

	if n := r.round(newTopicAnswer("Topic Sorter")); n != 1 {
		t.Fatalf("took %d turns, want 1 (other pane's finished turn must not be starved)", n)
	}
	r.expect(finished, "Topic Sorter by model")
	r.expect(laterOnBlockedPane, "")
}

// A turn read off the screen waits as long as its status is unfinished, as domain.TurnIsOver says.
func TestAnUnfinishedScreenTurnHoldsOnlyItsPane(t *testing.T) {
	r := newTopicRig(t)
	r.turn("asks something", map[string]any{"paneId": "shell", "status": "needs_input", "textState": "screen"})
	r.turn("later on that pane", map[string]any{"paneId": "shell"})
	other := r.turn("on another pane", nil)
	turns, err := r.st.TurnsToSort(t.Context(), time.Now().Add(-time.Hour), time.Now(), 10)
	if err != nil || len(turns) != 1 || turns[0].ID != other.ID {
		t.Errorf("%d turns to sort, want only the one on another pane (%v)", len(turns), err)
	}
}

func TestAnArchivedTurnYouAskedForDoesNotWaitForever(t *testing.T) {
	r := newTopicRig(t)
	turn := r.turn("the old export", nil)
	r.must(true, "topic.sort", map[string]any{"turnId": turn.ID})
	r.set("turn", turn.ID, "archived", true)
	r.round("x")
	if n, err := r.st.CountAskedTopicSorts(t.Context()); n != 0 || err != nil || len(r.inputs) != 0 {
		t.Errorf("%d still wait, %d calls (%v)", n, len(r.inputs), err)
	}
}

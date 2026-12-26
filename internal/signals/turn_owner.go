package signals

import (
	"context"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/transcript"
	"bright/internal/turntext"
)

// owners says which turn of a pane has the answer that the agent wrote. It is the only place that
// decides this, for all agents. What it knows of the conversation comes from the reader of the
// file, which Bright tells when the agent stopped (domain.StoppedAtProp).
type owners struct {
	finder *turntext.Finder
	turns  []domain.Record
	asked  map[string]string // the turn of each prompt
}

func newOwners(finder *turntext.Finder, turns []domain.Record) *owners {
	o := &owners{finder: finder, turns: turns, asked: map[string]string{}}
	for _, tr := range slices.Backward(turns) {
		if id := tr.StringProp("promptId"); id != "" {
			o.note(tr.StringProp("sessionId"), id, tr.ID)
		}
	}
	return o
}

// note keeps the turn of a prompt. The last turn of a run is noted first, and stays.
func (o *owners) note(session, prompt, turnID string) {
	if place := session + "/" + prompt; o.asked[place] == "" {
		o.asked[place] = turnID
	}
}

// changed takes in a turn that was written.
func (o *owners) changed(turn domain.Record) {
	for i, tr := range o.turns {
		if tr.ID == turn.ID {
			o.turns[i] = turn
		}
	}
}

// of is the turn that has the answer to a message: "" for the message itself, and another one
// when the agent took the message in during that work and that turn really has the text. Of the
// messages of one run the last has the answer.
func (o *owners) of(turn domain.Record, session string, x transcript.Exchange) string {
	text := strings.TrimSpace(x.Answer())
	if text == "" {
		return ""
	}
	with := ""
	if x.With() != "" {
		with = o.turnOf(session, x.With())
	}
	for _, tr := range slices.Backward(o.turns) {
		switch {
		case tr.ID == turn.ID:
			if with == "" {
				return ""
			}
		case tr.ID == with && o.has(tr, text):
			return with
		case with == "" && sameRun(tr, turn) && o.at(tr, x) && (o.has(tr, text) || tr.StringProp(domain.TextStateProp) == domain.TextOpen):
			return tr.ID // an open one gets it when it is settled
		}
	}
	return ""
}

// at reports whether a turn is at the place of an exchange in the file.
func (o *owners) at(turn domain.Record, x transcript.Exchange) bool {
	found, err := o.finder.Find(turn)
	there := found.Exchange()
	return err == nil && there.ID() == x.ID()
}

// has reports whether a reader of a turn finds a text there, stored or in the file.
func (o *owners) has(turn domain.Record, text string) bool {
	if turn.StringProp(domain.AnsweredWithProp) != "" {
		return false // its answer is with another one
	}
	if stored := turn.StringProp("response"); readsStored(turn) && !turntext.CutShort(stored) {
		return strings.Contains(stored, text)
	}
	found, err := o.finder.Find(turn)
	x := found.Exchange()
	return err == nil && strings.Contains(x.Answer(), text)
}

// readsStored reports whether readers take what is stored of a turn, and not the file.
func readsStored(turn domain.Record) bool {
	return domain.PromptFromAgent(turn) && domain.AnswerFromAgent(turn)
}

// turnOf is the turn of a prompt. A turn that a hook made may not know its place yet.
func (o *owners) turnOf(session, prompt string) string {
	for _, tr := range o.turns {
		if o.asked[session+"/"+prompt] != "" {
			break
		}
		if tr.StringProp("promptId") != "" || tr.StringProp("sessionId") != session || tr.StringProp("transcriptPath") == "" {
			continue
		}
		if found, err := o.finder.Find(tr); err == nil {
			x := found.Exchange()
			o.note(session, x.ID(), tr.ID)
		}
	}
	return o.asked[session+"/"+prompt]
}

// sameRun reports whether a tool gave two messages one ID, because it took in the second while it
// worked on the first. The last of them gets the answer.
func sameRun(a, b domain.Record) bool {
	id := a.StringProp("promptId")
	return id != "" && id == b.StringProp("promptId") && a.StringProp("sessionId") == b.StringProp("sessionId")
}

// runBegan notes that the agent stopped its work on a turn before a message, also when no event
// said so. That is so for Antigravity: it has no event for a message that it takes in while it
// works, as Claude and Codex have. The time is that of the message in the file, because the clock
// there has only seconds.
func (e *Extractor) runBegan(ctx context.Context, before domain.Record, ev HookEvent) {
	if hookTool(ev.Harness) != "antigravity" || ev.TranscriptPath == "" {
		return
	}
	at := e.now()
	message := domain.Record{Kind: "turn", CreatedAt: at, Props: map[string]any{"prompt": ev.Prompt, "harness": ev.Harness, "transcriptPath": ev.TranscriptPath}}
	finder := turntext.NewFinder(ctx, e.store, transcript.Tail)
	if found, err := finder.Find(message); err == nil && found.Last() {
		x := found.Exchange()
		at = x.At()
	}
	if was, err := time.Parse(time.RFC3339Nano, before.StringProp(domain.StoppedAtProp)); err != nil || was.After(at) {
		_, _ = e.patchTurn(ctx, before, map[string]any{domain.StoppedAtProp: at.UTC().Format(time.RFC3339Nano)})
	}
}

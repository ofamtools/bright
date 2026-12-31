package signals

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/o-agentkit/transcript"
)

// owners says which turn of a pane has the answer that the agent wrote. It is the only place that
// decides this, for all agents. What it knows of the conversation comes from the reader of the
// file, which Mabuchii tells when the agent stopped (domain.StoppedAtProp).
type owners struct {
	finder *turntext.Finder
	turns  []domain.Record
	asked  map[string]string // the turn of each prompt
	places map[string]place  // where each turn is in its file
}

// place is where a turn is in the file of the agent, or why it is not there.
type place struct {
	found turntext.Found
	err   error
}

func (p place) at() (turntext.Found, error) { return p.found, p.err }

func newOwners(finder *turntext.Finder, turns []domain.Record) *owners {
	o := &owners{finder: finder, turns: turns, asked: map[string]string{}, places: map[string]place{}}
	for _, tr := range slices.Backward(turns) {
		if id := tr.StringProp("promptId"); id != "" && !fromHook(tr) {
			o.note(tr.StringProp("sessionId"), id, tr.ID)
		}
	}
	return o
}

// note keeps the turn of a prompt.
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

// placeOf finds a turn in the file, once.
func (o *owners) placeOf(turn domain.Record) (turntext.Found, error) {
	known, ok := o.places[turn.ID]
	if !ok {
		found, err := o.finder.Find(turn)
		known = place{found, err}
		o.places[turn.ID] = known
	}
	return known.at()
}

// of is the turn that has the answer to a message: "" for the message itself, and another one
// when the agent took the message in during that work and that turn really has the text. Of the
// messages of one run that hooks told of, the last has the answer.
func (o *owners) of(turn domain.Record, session string, x transcript.Exchange) string {
	text := strings.TrimSpace(x.Answer())
	if text == "" {
		return ""
	}
	with := ""
	if x.With() != "" {
		with = o.turnOf(session, x.With())
	}
	rootID := domain.TurnRootID(turn)
	for _, tr := range slices.Backward(o.turns) {
		switch {
		case tr.ID == turn.ID:
			if with == "" || fromHook(turn) && x.Run() != "" && !o.given(with, x.Run(), text) {
				return ""
			}
		case domain.TurnRootID(tr) == rootID:
			continue
		case tr.ID == with && o.has(tr, text):
			return with
		case fromHook(turn) && o.inRun(tr, x.Run()) && (o.has(tr, text) || o.writes(tr, text)):
			return tr.ID
		}
	}
	return ""
}

// inRun reports whether the agent took in the message of a turn in a run. Hooks told of it.
func (o *owners) inRun(turn domain.Record, run string) bool {
	if run == "" || !fromHook(turn) {
		return false
	}
	found, err := o.placeOf(turn)
	x := found.Exchange()
	return err == nil && x.Run() == run
}

// writes reports whether the file has a text for a turn whose answer is with no other one.
func (o *owners) writes(turn domain.Record, text string) bool {
	found, err := o.placeOf(turn)
	x := found.Exchange()
	return err == nil && turn.StringProp(domain.AnsweredWithProp) == "" && strings.Contains(x.Answer(), text)
}

// given reports whether a hook already gave a text to a turn of a run, or that turn is not from a
// hook.
func (o *owners) given(turnID, run, text string) bool {
	for _, tr := range o.turns {
		if tr.ID == turnID {
			return !fromHook(tr) || o.inRun(tr, run) && hasOwnAnswer(tr) && strings.Contains(tr.StringProp("response"), text)
		}
	}
	return false
}

// has reports whether a reader of a turn finds a text there, stored or in the file.
func (o *owners) has(turn domain.Record, text string) bool {
	if turn.StringProp(domain.AnsweredWithProp) != "" {
		return false // its answer is with another one
	}
	if stored := turn.StringProp("response"); readsStored(turn) && stored != "" && !turntext.CutShort(stored) {
		return strings.Contains(stored, text)
	}
	return o.writes(turn, text)
}

// readsStored reports whether readers take what is stored of a turn, and not the file.
func readsStored(turn domain.Record) bool {
	return domain.PromptFromAgent(turn) && domain.AnswerFromAgent(turn)
}

func fromHook(turn domain.Record) bool { return turn.StringProp("promptSource") == domain.FromHook }

// turnOf is the turn of a prompt. A turn that a hook made may not know its place yet: the ID that
// a hook gives is that of the work during which the message was sent.
func (o *owners) turnOf(session, prompt string) string {
	for _, tr := range o.turns {
		if o.asked[session+"/"+prompt] != "" {
			break
		}
		if !fromHook(tr) && tr.StringProp("promptId") != "" || tr.StringProp("sessionId") != session || tr.StringProp("transcriptPath") == "" {
			continue
		}
		if found, err := o.placeOf(tr); err == nil {
			x := found.Exchange()
			o.note(session, x.ID(), tr.ID)
		}
	}
	return o.asked[session+"/"+prompt]
}

// stopped says which turn the agent worked on when it stopped, as its event tells, and which ones
// it had not begun with then. known is false when neither the event nor the file tells it; then
// nobody gets the answer.
type stopped struct {
	turn  domain.Record
	later map[string]error // why each is in no place of the file; nil when it is after the work
	known bool
}

func (s *stopped) work() (turn domain.Record, known bool) { return s.turn, s.known }

func (s *stopped) at(turn domain.Record, known bool) { s.turn, s.known = turn, known }
func (s *stopped) notYet(turnID string, why error)   { s.later[turnID] = why }

// before reports whether the agent stopped before it began with a turn.
func (s *stopped) before(turn domain.Record) bool {
	_, later := s.later[turn.ID]
	return later
}

// goesOn reports whether the agent has another message to begin with.
func (s *stopped) goesOn() bool {
	for _, why := range s.later {
		if !errors.Is(why, turntext.ErrTakenBack) {
			return true
		}
	}
	return false
}

// stoppedOn reads from the order in the file which turn an event is about. The event names the run
// of the agent. A message that waited in line until that run was over has its ID too, but its place
// in the file is after it, or it is in no place yet. ok is false when there is no turn.
func (o *owners) stoppedOn(ev HookEvent) (s *stopped, ok bool) {
	s = &stopped{later: map[string]error{}}
	unsure := ""
	for _, tr := range slices.Backward(o.turns) {
		if domain.TurnRootID(tr) != tr.ID || ev.PromptID == "" || !fromHook(tr) || tr.StringProp("transcriptPath") == "" || ev.SessionID != "" && tr.StringProp("sessionId") != ev.SessionID {
			continue
		}
		found, err := o.placeOf(tr)
		x := found.Exchange()
		named := tr.StringProp("promptId") == ev.PromptID
		switch {
		case errors.Is(err, turntext.ErrWaits), errors.Is(err, turntext.ErrTakenBack):
			s.notYet(tr.ID, err)
			continue
		case errors.Is(err, turntext.ErrGone), err == nil && x.Run() == "":
			turn, ok := answeredTurn(o.without(s), ev)
			s.at(turn, true)
			return s, ok
		case err != nil:
			if unsure == "" {
				unsure = tr.ID
			}
			continue
		}
		here, there := found.Began(x.Run()), found.Began(ev.PromptID)
		if there > 0 && here > there || there == 0 && named {
			s.notYet(tr.ID, nil)
			continue
		}
		if unsure != "" && here != there {
			break // the agent may have gone on with this one, or not
		}
		if unsure != "" {
			s.notYet(unsure, nil)
		}
		s.at(tr, true)
		return s, true
	}
	turn, ok := answeredTurn(o.without(s), ev)
	s.at(turn, unsure == "" || !o.saw(ev.PromptID))
	return s, ok
}

// saw reports whether the file has a turn before the run of an event, so that a message of that
// run would be in the part that was read.
func (o *owners) saw(run string) bool {
	return slices.ContainsFunc(o.turns, func(tr domain.Record) bool {
		known, ok := o.places[tr.ID]
		if !ok {
			return false
		}
		found, err := known.at()
		x := found.Exchange()
		return err == nil && fromHook(tr) && x.Run() != run
	})
}

func (o *owners) without(s *stopped) []domain.Record {
	return slices.DeleteFunc(slices.Clone(o.turns), s.before)
}

// lost reports whether the agent will not begin with a message that waited in line.
func (o *owners) lost(turn domain.Record) bool {
	if !fromHook(turn) || !turn.BoolProp(domain.HookOpenProp) || turn.StringProp("transcriptPath") == "" {
		return false
	}
	_, err := o.placeOf(turn)
	return errors.Is(err, turntext.ErrTakenBack)
}

// sameRun reports whether the agent took in two messages in one run. The last of them gets the
// answer.
func (o *owners) sameRun(a, b domain.Record) bool {
	if found, err := o.placeOf(b); err == nil {
		if x := found.Exchange(); x.Run() != "" {
			return o.inRun(a, x.Run())
		}
	}
	id := a.StringProp("promptId")
	return id != "" && id == b.StringProp("promptId") && a.StringProp("sessionId") == b.StringProp("sessionId")
}

// ownID is the ID that the file gives to the work on a message, when a hook gave another one: "" for
// none.
func (o *owners) ownID(turn domain.Record) string {
	if known, ok := o.places[turn.ID]; ok && fromHook(turn) {
		found, err := known.at()
		if x := found.Exchange(); err == nil && x.ID() == x.Run() && x.ID() != turn.StringProp("promptId") {
			return x.ID()
		}
	}
	return ""
}

// stoppedOn waits a moment for the file when it does not tell yet.
func (e *Extractor) stoppedOn(ctx context.Context, turns []domain.Record, ev HookEvent) (*owners, *stopped, bool) {
	for try := 0; ; try++ {
		o := newOwners(turntext.NewFinder(ctx, e.store, transcript.Tail), slices.Clone(turns))
		s, ok := o.stoppedOn(ev)
		if _, known := s.work(); known || !ok || try == fileTries {
			return o, s, ok
		}
		time.Sleep(fileWait)
	}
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

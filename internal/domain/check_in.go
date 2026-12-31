package domain

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
)

// States of a check-in: what Mabuchii asks the agent of a step that is not done yet.
const (
	CheckInPlanned  = "planned"  // dueAt says when, and without it nothing is asked
	CheckInWaiting  = "waiting"  // its message waits until the agent is free
	CheckInAsked    = "asked"    // the agent has it
	CheckInAnswered = "answered" // also when the agent said it without being asked
	CheckInDropped  = "dropped"  // it never went to the agent
)

// CheckInStates are all states of a check-in.
func CheckInStates() []string {
	return []string{CheckInPlanned, CheckInWaiting, CheckInAsked, CheckInAnswered, CheckInDropped}
}

// CheckInFields say when and how Mabuchii asks the agent of a step how it goes. What is not set is as
// in DefaultCheckIns.
type CheckInFields struct {
	NoCheckIns   bool   `json:"noCheckIns,omitempty"`
	AskDoneAfter []int  `json:"askDoneAfter,omitzero"` // minutes; an empty list asks none of these
	AskDoneText  string `json:"askDoneText,omitempty"`
	AskLongAfter int    `json:"askLongAfter,omitempty"` // minutes
	AskLongEvery int    `json:"askLongEvery,omitempty"` // minutes
	AskLongText  string `json:"askLongText,omitempty"`
	// In the next three, 0 is a choice of its own, so what is not set has no number.
	AskStuckAfter *int   `json:"askStuckAfter,omitempty"` // minutes; 0 never asks this
	AskStuckEvery *int   `json:"askStuckEvery,omitempty"` // minutes; 0 asks it once
	AskStuckAgain *int   `json:"askStuckAgain,omitempty"` // minutes of rest after the owner let the agent go on
	AskStuckText  string `json:"askStuckText,omitempty"`
}

// DefaultCheckIns is the one place with the usual times and texts.
func DefaultCheckIns() CheckInFields {
	return CheckInFields{
		AskDoneAfter: []int{10, 20},
		AskDoneText:  "Are you done? If so, hand it in. If not, keep going.",
		AskLongAfter: 30,
		AskLongEvery: 10,
		AskLongText:  "What's taking so long? What are you doing now, what holds it up, and how much is left?",

		AskStuckAfter: new(40), AskStuckEvery: new(10), AskStuckAgain: new(40),
		AskStuckText: "You have been on this for long. Are you stuck?",
	}
}

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }

// setMinutes is a number that somebody set, or nil.
func setMinutes(rec Record, prop string) *int {
	if value, has := rec.Props[prop]; !has || value == nil || value == "" {
		return nil
	}
	return new(max(0, rec.IntProp(prop)))
}

func readCheckIns(rec Record) CheckInFields {
	f := CheckInFields{
		NoCheckIns:  rec.BoolProp("noCheckIns"),
		AskDoneText: rec.StringProp("askDoneText"), AskLongText: rec.StringProp("askLongText"),
		AskLongAfter: rec.IntProp("askLongAfter"), AskLongEvery: rec.IntProp("askLongEvery"),
		AskStuckAfter: setMinutes(rec, "askStuckAfter"), AskStuckEvery: setMinutes(rec, "askStuckEvery"),
		AskStuckAgain: setMinutes(rec, "askStuckAgain"), AskStuckText: rec.StringProp("askStuckText"),
	}
	readProp(rec, "askDoneAfter", &f.AskDoneAfter)
	if text := strings.TrimSpace(rec.StringProp("askDoneAfter")); f.AskDoneAfter == nil && text != "" {
		_ = json.Unmarshal([]byte("["+text+"]"), &f.AskDoneAfter) // typed as "10, 20"
	}
	return f
}

// CheckInQuestion is one question, and how long the step has been running when it comes.
type CheckInQuestion struct {
	After time.Duration
	Text  string
	Long  bool // it wants an answer, and goes to an agent at work as well
	Stuck bool // it asks for a word if the agent is stuck
}

func (f CheckInFields) filled() CheckInFields {
	usual := DefaultCheckIns()
	if f.AskDoneAfter == nil {
		f.AskDoneAfter = usual.AskDoneAfter
	}
	f.AskDoneText, f.AskLongText = cmp.Or(strings.TrimSpace(f.AskDoneText), usual.AskDoneText), cmp.Or(strings.TrimSpace(f.AskLongText), usual.AskLongText)
	if f.AskLongAfter <= 0 {
		f.AskLongAfter = usual.AskLongAfter
	}
	if f.AskLongEvery <= 0 {
		f.AskLongEvery = usual.AskLongEvery
	}
	f.AskStuckText = cmp.Or(strings.TrimSpace(f.AskStuckText), usual.AskStuckText)
	f.AskStuckAfter, f.AskStuckEvery = cmp.Or(f.AskStuckAfter, usual.AskStuckAfter), cmp.Or(f.AskStuckEvery, usual.AskStuckEvery)
	f.AskStuckAgain = cmp.Or(f.AskStuckAgain, usual.AskStuckAgain)
	return f
}

// stuckFrom is when the questions if it is stuck begin. They take the place of the ones before.
func (f CheckInFields) stuckFrom() time.Duration {
	if *f.AskStuckAfter <= 0 {
		return math.MaxInt64
	}
	return minutes(*f.AskStuckAfter)
}

func (f CheckInFields) doneAt(at time.Duration) CheckInQuestion {
	return CheckInQuestion{After: at, Text: f.AskDoneText}
}

func (f CheckInFields) longAt(at time.Duration) CheckInQuestion {
	return CheckInQuestion{After: at, Text: f.AskLongText, Long: true}
}

func (f CheckInFields) stuckAt(at time.Duration) CheckInQuestion {
	return CheckInQuestion{After: at, Text: f.AskStuckText, Long: true, Stuck: true}
}

// doneTimes end where another question begins.
func (f CheckInFields) doneTimes() (out []time.Duration) {
	for _, n := range slices.Sorted(slices.Values(f.AskDoneAfter)) {
		if at := minutes(n); at > 0 && at < min(minutes(f.AskLongAfter), f.stuckFrom()) {
			out = append(out, at)
		}
	}
	return out
}

// Next is the first question that comes later than after. One without a time is none.
func (f CheckInFields) Next(after time.Duration) CheckInQuestion {
	f = f.filled()
	for _, at := range f.doneTimes() {
		if at > after {
			return f.doneAt(at)
		}
	}
	long, stuck := minutes(f.AskLongAfter), f.stuckFrom()
	if after >= long {
		every := minutes(f.AskLongEvery)
		long += ((after-long)/every + 1) * every
	}
	if long < stuck {
		return f.longAt(long)
	}
	if after >= stuck {
		every := minutes(*f.AskStuckEvery)
		if every == 0 {
			return CheckInQuestion{}
		}
		stuck += ((after-stuck)/every + 1) * every
	}
	return f.stuckAt(stuck)
}

// Last is the newest question that has come by then. It is false when none has.
func (f CheckInFields) Last(by time.Duration) (last CheckInQuestion, ok bool) {
	f = f.filled()
	if stuck := f.stuckFrom(); by >= stuck {
		if every := minutes(*f.AskStuckEvery); every > 0 {
			stuck += (by - stuck) / every * every
		}
		return f.stuckAt(stuck), true
	}
	if long, every := minutes(f.AskLongAfter), minutes(f.AskLongEvery); by >= long {
		return f.longAt(long + (by-long)/every*every), true
	}
	for _, at := range f.doneTimes() {
		if at <= by {
			last, ok = f.doneAt(at), true
		}
	}
	return last, ok
}

// AnswerWithin is how long the agent has for an answer before the owner hears of it.
func (f CheckInFields) AnswerWithin(stuck bool) time.Duration {
	f = f.filled()
	if stuck {
		return minutes(cmp.Or(*f.AskStuckEvery, *DefaultCheckIns().AskStuckEvery))
	}
	return minutes(f.AskLongEvery)
}

// Rest is how long Mabuchii asks nothing after the owner let the agent go on.
func (f CheckInFields) Rest() time.Duration { return minutes(*f.filled().AskStuckAgain) }

// What the owner can choose for a step that takes too long.
const (
	StepGoesOn     = "Let it go on"
	StepGetsText   = "Write to it"
	StepFreshAgent = "Give it to a fresh agent"
	StepPaneOpens  = "Open its pane"
)

// StillStuck reports whether a check-in says that its agent is stuck, and the owner did not
// decide yet.
func StillStuck(checkIn, decision Record) bool {
	return checkIn.StringProp("state") == CheckInAnswered && checkIn.BoolProp("stuck") && NeedsAnswer(decision)
}

// CheckInTime is a time as a check-in has it, or zero.
func CheckInTime(rec Record, prop string) time.Time {
	at, _ := time.Parse(time.RFC3339, rec.StringProp(prop))
	return at
}

// CheckInMoment is when the last thing happened with a check-in, or when it is due.
func CheckInMoment(rec Record) time.Time {
	for _, prop := range []string{"answeredAt", "askedAt", "dueAt"} {
		if at := CheckInTime(rec, prop); !at.IsZero() {
			return at
		}
	}
	return rec.CreatedAt
}

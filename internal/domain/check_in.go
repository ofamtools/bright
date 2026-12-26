package domain

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// States of a check-in: what Bright asks the agent of a step that is not done yet.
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

// CheckInFields say when and how Bright asks the agent of a step how it goes. What is not set is as
// in DefaultCheckIns.
type CheckInFields struct {
	NoCheckIns   bool   `json:"noCheckIns,omitempty"`
	AskDoneAfter []int  `json:"askDoneAfter,omitzero"` // minutes; an empty list asks none of these
	AskDoneText  string `json:"askDoneText,omitempty"`
	AskLongAfter int    `json:"askLongAfter,omitempty"` // minutes
	AskLongEvery int    `json:"askLongEvery,omitempty"` // minutes
	AskLongText  string `json:"askLongText,omitempty"`
}

// DefaultCheckIns is the one place with the usual times and texts.
func DefaultCheckIns() CheckInFields {
	return CheckInFields{
		AskDoneAfter: []int{10, 20},
		AskDoneText:  "Are you done? If so, hand it in. If not, keep going.",
		AskLongAfter: 30,
		AskLongEvery: 10,
		AskLongText:  "What's taking so long? What are you doing now, what holds it up, and how much is left?",
	}
}

func readCheckIns(rec Record) CheckInFields {
	f := CheckInFields{
		NoCheckIns:  rec.BoolProp("noCheckIns"),
		AskDoneText: rec.StringProp("askDoneText"), AskLongText: rec.StringProp("askLongText"),
		AskLongAfter: rec.IntProp("askLongAfter"), AskLongEvery: rec.IntProp("askLongEvery"),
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
	Long  bool // it wants an answer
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
	return f
}

// Next is the first question that comes later than after. The questions if it is done end where the
// other one begins.
func (f CheckInFields) Next(after time.Duration) CheckInQuestion {
	f = f.filled()
	long := time.Duration(f.AskLongAfter) * time.Minute
	for _, minutes := range slices.Sorted(slices.Values(f.AskDoneAfter)) {
		if at := time.Duration(minutes) * time.Minute; at > max(0, after) && at < long {
			return CheckInQuestion{After: at, Text: f.AskDoneText}
		}
	}
	if after >= long {
		every := time.Duration(f.AskLongEvery) * time.Minute
		long += ((after-long)/every + 1) * every
	}
	return CheckInQuestion{After: long, Text: f.AskLongText, Long: true}
}

// Last is the newest question that has come by then. It is false when none has.
func (f CheckInFields) Last(by time.Duration) (last CheckInQuestion, ok bool) {
	long := time.Duration(f.filled().AskLongAfter) * time.Minute
	next := f.Next(0)
	if by >= long { // the one before the next is found without counting them all
		every := time.Duration(f.filled().AskLongEvery) * time.Minute
		next = f.Next(long + (by-long)/every*every - 1)
	}
	for next.After <= by {
		last, ok = next, true
		next = f.Next(next.After)
	}
	return last, ok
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

package domain

import (
	"strings"
	"time"
)

// TurnTextSetting says where the texts of agent turns come from.
const (
	TurnTextSetting = "signals.turn_text"
	TurnTextAgent   = "agent"
	TurnTextScreen  = "screen"
)

// The property textState of a turn says how far its texts can be trusted.
const (
	TextStateProp = "textState"
	TextOpen      = "open"   // the agent is at work, or Mabuchii still looks for its texts
	TextWhole     = "whole"  // finished; the agent has all of prompt and answer: stored, or in its file
	TextScreen    = "screen" // finished, but read off the screen: maybe cut
)

// AnsweredWithProp names the turn that has the answer to a message which the agent took in while
// it was at work, and answered together with another one. The message has no answer of its own.
const AnsweredWithProp = "answeredWith"

// ShowSharedAnswerSetting controls whether turns answered together with another turn
// (answeredWith) display the shared answer on both turns (true, default) or only on the
// primary turn with a pointer note (false).
const ShowSharedAnswerSetting = "turns.show_shared_answer"

// Memory budget settings for in-memory TUI turn-text and query caches.
const (
	TurnTextCacheMBSetting     = "turns.text_cache_mb"
	TurnPlainCacheMBSetting    = "turns.plain_cache_mb"
	FindCacheMaxEntriesSetting = "cache.find_max_entries"
)

// HookOpenProp is on while the agent works on a turn, or waits for helpers that it started.
const HookOpenProp = "hookOpen"

// StoppedAtProp is when the agent said that it stopped working on a turn, or began anew with the
// next message. It is empty while it works. A message after that has an answer of its own.
const StoppedAtProp = "stoppedAt"

// TurnQuietSetting is after how many minutes without anything new a turn that waits for helpers
// of its agent is over. 0 is never.
const TurnQuietSetting = "signals.turn_quiet_minutes"

// The property overBy says how Mabuchii knows that a turn is over. It is empty when nothing said
// so; then the turn is over when it stayed unchanged for a while.
const (
	OverByProp  = "overBy"
	OverByAgent = "agent" // the agent stopped, and nothing goes on in the background
	OverByNext  = "next"  // the agent has begun with a later message
	OverByPane  = "pane"  // the pane ended
	OverByQuiet = "quiet" // it waited for helpers, and nothing new came for a long time
)

// The properties promptSource and captureSource say who gave the prompt and the answer.
const (
	FromHook       = "hook"
	FromTranscript = "transcript"
	FromScreen     = "vt"
)

// TextNoteProp is on the copy of a turn that a page gets when its text could not be read
// from the agent's file. It says why, and that the text is what Mabuchii had saved. It is
// never stored.
const TextNoteProp = "textNote"

// AnswerWithNote is the answer for a place that shows all of it: the line that says how many
// replies came before it, the answer, then the note as a last paragraph. Without an answer
// it is the note alone.
func AnswerWithNote(turn Record) string {
	answer, note := turn.StringProp("response"), turn.StringProp(TextNoteProp)
	if earlier := turn.StringProp(EarlierRepliesProp); earlier != "" {
		answer = earlier + "\n\n" + answer
	}
	if note == "" {
		return answer
	}
	return strings.TrimSpace(answer + "\n\n(" + note + ")")
}

// TurnIsWhole reports whether a turn is finished and its whole texts can be had. They are not
// always stored: turntext.Whole gives them. The property wholeAt has the time; an agent that
// goes on later makes the turn whole again.
func TurnIsWhole(turn Record) bool { return turn.StringProp(TextStateProp) == TextWhole }

// KnownWhole corrects the copy of a turn that is marked as read off the screen although the agent
// itself gave prompt and answer. An earlier Mabuchii did that when a pane ended and the place of the
// turn in a long conversation was not found.
func KnownWhole(turn Record) Record {
	if turn.StringProp(TextStateProp) != TextScreen || !PromptFromAgent(turn) || !AnswerFromAgent(turn) || strings.TrimSpace(turn.StringProp("response")) == "" {
		return turn
	}
	turn = turn.Clone()
	turn.Props[TextStateProp] = TextWhole
	return turn
}

// TurnIsOver reports whether nothing more is to come in a turn, so that it can be summarized and
// sorted. It is the only place that decides this. quiet counts for agents that do not say
// whether helpers of theirs still run, and for texts off the screen.
func TurnIsOver(turn Record, now time.Time, quiet time.Duration) bool {
	rested := now.Sub(turn.UpdatedAt) >= quiet
	switch turn.StringProp(TextStateProp) {
	case TextOpen:
		return false
	case TextWhole:
		return !turn.BoolProp(HookOpenProp) && (turn.StringProp(OverByProp) != "" || rested)
	}
	return !UnfinishedStatus(turn.StringProp("status")) && rested
}

// backgroundCounts is how long the background work of an agent that stopped counts as its work. A
// server that it left running never ends.
const backgroundCounts = time.Hour

// TurnWaitsForBackground reports whether the agent stopped and said that work which it started in
// the background still runs, so that it goes on by itself. Agents that do not say so have none.
func TurnWaitsForBackground(turn Record, now time.Time) bool {
	_, until, said := TurnBackgroundWork(turn)
	return said && now.Before(until)
}

// TurnBackgroundWork says since when a turn waits for work in the background, and until when that
// counts as work. said is false for a turn that waits for none.
func TurnBackgroundWork(turn Record) (since, until time.Time, said bool) {
	if !turn.BoolProp(HookOpenProp) || turn.StringProp("status") == "failed" {
		return time.Time{}, time.Time{}, false
	}
	stopped := TurnStoppedAt(turn)
	if stopped.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	return stopped, stopped.Add(backgroundCounts), true
}

// TurnStoppedAt is when the agent said that it stopped working on a turn, or zero. A whole last
// message says so too, also without a stoppedAt.
func TurnStoppedAt(turn Record) time.Time {
	stopped, _ := time.Parse(time.RFC3339Nano, turn.StringProp(StoppedAtProp))
	if whole, _ := time.Parse(time.RFC3339Nano, turn.StringProp("wholeAt")); TurnIsWhole(turn) && whole.After(stopped) {
		stopped = whole
	}
	return stopped
}

// AnswerFromAgent reports whether the agent itself gave the answer, whole and in Markdown.
func AnswerFromAgent(turn Record) bool { return fromAgent(turn.StringProp("captureSource")) }

// PromptFromAgent reports whether the agent itself gave the prompt.
func PromptFromAgent(turn Record) bool { return fromAgent(turn.StringProp("promptSource")) }

func fromAgent(source string) bool { return source == FromHook || source == FromTranscript }

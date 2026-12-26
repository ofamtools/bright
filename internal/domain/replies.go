package domain

import (
	"fmt"
	"strings"
	"time"
)

// A turn can hold several replies: an agent that goes on after background work answers more
// than once, and JoinAnswers puts each reply after the one before. The last reply is the
// answer of the turn. The earlier ones are what the agent said on the way.
const (
	// AllRepliesSetting on shows all replies of a turn joined, as before.
	AllRepliesSetting = "turns.all_replies"
	// EarlierRepliesProp is on the copy of a turn for reading: how many replies came before
	// the answer, in words. It is never stored.
	EarlierRepliesProp = "earlierReplies"
	// ReplyTimesProp holds when each reply came, as far as Bright saw it come.
	ReplyTimesProp = "replyAt"
	// RepliesKey opens and closes the earlier replies (the action turn.toggle_replies).
	RepliesKey = "Z"
)

// Replies are the replies in a response, oldest first.
func Replies(response string) []string {
	var out []string
	for _, reply := range strings.Split(response, answerGoesOn) {
		if reply = strings.TrimSpace(reply); reply != "" {
			out = append(out, reply)
		}
	}
	return out
}

// SeveralReplies reports whether a response holds more than one reply.
func SeveralReplies(response string) bool { return strings.Contains(response, answerGoesOn) }

// LastReply is the answer of a turn: the last of the replies in its response.
func LastReply(response string) string {
	if at := strings.LastIndex(response, answerGoesOn); at >= 0 {
		response = response[at+len(answerGoesOn):]
	}
	return strings.TrimSpace(response)
}

// AddReplyTime is the times of a turn's replies with one more.
func AddReplyTime(turn Record, at time.Time) []string {
	return append(RecordStringSlice(turn.Props[ReplyTimesProp]), at.UTC().Format(time.RFC3339))
}

// WithLastReply is a copy of a turn for reading whose response is its answer. It says how
// many replies came before. A turn with one reply is returned as it is.
func WithLastReply(turn Record) Record {
	return repliesCopy(turn, false)
}

// WithEarlierReplies is the copy with the earlier replies opened: each under a line that
// says which one it is and when it came, then the answer. LastReply of it is still the answer.
func WithEarlierReplies(turn Record) Record {
	return repliesCopy(turn, true)
}

func repliesCopy(turn Record, open bool) Record {
	replies := Replies(turn.StringProp("response"))
	if len(replies) < 2 {
		return turn
	}
	n := len(replies) - 1
	said := fmt.Sprintf("%d earlier replies", n)
	if n == 1 {
		said = "1 earlier reply"
	}
	out := turn.Clone()
	if !open {
		out.Props["response"] = replies[n]
		out.Props[EarlierRepliesProp] = "▸ " + said + " (" + RepliesKey + " opens)"
		return out
	}
	times := RecordStringSlice(turn.Props[ReplyTimesProp])
	for i := range replies[:n] { // the answer has no line above it: it stays the last reply
		head := fmt.Sprintf("*Reply %d of %d", i+1, len(replies))
		if len(times) == len(replies) {
			if at, err := time.Parse(time.RFC3339, times[i]); err == nil {
				head += " · " + at.Local().Format("15:04")
			}
		}
		replies[i] = head + "*\n\n" + replies[i]
	}
	out.Props["response"] = strings.Join(replies, answerGoesOn)
	out.Props[EarlierRepliesProp] = "▾ " + said + " (" + RepliesKey + " closes)"
	return out
}

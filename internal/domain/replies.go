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
	// AllRepliesHarnessesSetting lists comma-separated harnesses (default "antigravity") whose
	// intermediate replies are shown automatically even while turns.all_replies is false.
	AllRepliesHarnessesSetting = "turns.all_replies_harnesses"
	// DefaultAllRepliesHarnesses keeps Neon/Antigravity's concise progress updates visible.
	DefaultAllRepliesHarnesses = "antigravity"
	// EarlierRepliesProp is on the copy of a turn for reading: how many replies came before
	// the answer, in words. It is never stored.
	EarlierRepliesProp = "earlierReplies"
	// ReplyTimesProp holds when each reply came, as far as Mabuchii saw it come.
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

// MatchesHarnessList reports whether harness matches any comma/space-separated entry in list
// (case-insensitive; "*" or "all" matches every harness; "agy" aliases "antigravity").
func MatchesHarnessList(harness, list string) bool {
	h := normalizeHarnessAlias(harness)
	if h == "" || strings.TrimSpace(list) == "" {
		return false
	}
	for _, raw := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == ';' }) {
		tok := normalizeHarnessAlias(raw)
		if tok == "*" || tok == "all" || tok == h {
			return true
		}
	}
	return false
}

func normalizeHarnessAlias(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	if v == "agy" {
		return "antigravity"
	}
	return v
}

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

// WithEarlierReplies is the copy with the earlier replies opened: each reply under a quiet
// line that says which one it is and when it came, the answer last.
func WithEarlierReplies(turn Record) Record {
	return repliesCopy(turn, true)
}

// AnswerOf is the answer of a turn, or of a copy of it for reading.
func AnswerOf(turn Record) string {
	if answer := turn.StringProp(lastReplyProp); answer != "" {
		return answer
	}
	return LastReply(turn.StringProp("response"))
}

const (
	// lastReplyProp is on a copy for reading: the answer, also while the earlier replies
	// are open and the response holds all of them.
	lastReplyProp = "lastReply"
	// EarlierShortProp is on a closed copy whose answer is one short line: "+2 earlier",
	// for a card that has no room for more.
	EarlierShortProp = "earlierShort"
	shortAnswer      = 100
)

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
	out.Props[lastReplyProp] = replies[n]
	if !open {
		out.Props["response"] = replies[n]
		out.Props[EarlierRepliesProp] = "▸ " + said + " (" + RepliesKey + " opens)"
		if len(replies[n]) < shortAnswer && !strings.Contains(replies[n], "\n") {
			out.Props[EarlierShortProp] = fmt.Sprintf("+%d earlier", n)
		}
		return out
	}
	times := RecordStringSlice(turn.Props[ReplyTimesProp])
	for i := range replies {
		head := fmt.Sprintf("Reply %d of %d", i+1, len(replies))
		if i == n {
			head = "Answer"
		}
		if len(times) == len(replies) {
			if at, err := time.Parse(time.RFC3339, times[i]); err == nil {
				head += " · " + at.Local().Format("15:04")
			}
		}
		replies[i] = "*" + head + "*\n\n" + replies[i]
	}
	out.Props["response"] = strings.Join(replies, "\n\n")
	out.Props[EarlierRepliesProp] = "▾ " + said + " (" + RepliesKey + " closes)"
	return out
}

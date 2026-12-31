package domain

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// TopicEdge links a turn to a topic. Its meta says who made the link and which parts of the
// turn are about the topic; no parts means all of it.
const TopicEdge = "about"

const (
	TopicsSetting        = "topics.sort"
	TopicsModelSetting   = "topics.model"
	TopicsHarnessSetting = "topics.harness"
	TopicsPerHourSetting = "topics.calls_per_hour"
)

// Who made a link. A link without a name was made by hand, and only TopicByModel may be
// changed by the model.
const (
	TopicByModel = "model"
	TopicByOwner = "owner"
)

// TopicLink is one turn's link to a topic.
type TopicLink struct {
	TurnID, TopicID string
	By              string
	Parts           []TopicPart
}

// ReadTopicLink is false for a relation that links no turn to a topic.
func ReadTopicLink(rel Relation) (TopicLink, bool) {
	if rel.Edge != TopicEdge || rel.From.Kind != "turn" || rel.To.Kind != "topic" {
		return TopicLink{}, false
	}
	link := TopicLink{TurnID: rel.From.ID, TopicID: rel.To.ID, By: TopicByOwner}
	if by, _ := rel.Meta["by"].(string); by != "" {
		link.By = by
	}
	switch parts := rel.Meta["parts"].(type) {
	case []TopicPart:
		link.Parts = parts
	case []any:
		for _, raw := range parts {
			if m, ok := raw.(map[string]any); ok {
				link.Parts = append(link.Parts, readTopicPart(m))
			}
		}
	}
	return link, true
}

func readTopicPart(m map[string]any) TopicPart {
	text := func(key string) string { s, _ := m[key].(string); return s }
	number := func(key string) int {
		if n, ok := m[key].(float64); ok {
			return int(n)
		}
		n, _ := m[key].(int)
		return n
	}
	return TopicPart{In: text("in"), At: number("at"), Len: number("len"), Words: text("words"), Last: text("last")}
}

// Meta is how the link is kept in its relation.
func (l TopicLink) Meta() map[string]any {
	meta := map[string]any{"by": l.By}
	if len(l.Parts) > 0 {
		meta["parts"] = l.Parts
	}
	return meta
}

// Same reports whether another link of the same turn and topic says the same.
func (l TopicLink) Same(other TopicLink) bool {
	return l.By == other.By && slices.Equal(l.Parts, other.Parts)
}

// With adds the parts of another link of the same turn and topic. All of the turn and a part
// of it is all of it.
func (l TopicLink) With(parts []TopicPart) TopicLink {
	if len(l.Parts) == 0 || len(parts) == 0 {
		l.Parts = nil
		return l
	}
	l.Parts = slices.Clone(l.Parts)
	for _, p := range parts {
		if !slices.Contains(l.Parts, p) {
			l.Parts = append(l.Parts, p)
		}
	}
	slices.SortStableFunc(l.Parts, func(a, b TopicPart) int { // the prompt comes before the response
		return cmp.Or(cmp.Compare(a.In, b.In), cmp.Compare(a.At, b.At))
	})
	return l
}

// TopicNames are the title of a topic and its other names.
func TopicNames(topic Record) []string {
	return append([]string{topic.Title()}, SplitTopicNames(topic.StringProp("otherNames"))...)
}

// SplitTopicNames reads names that are separated by commas or lines.
func SplitTopicNames(text string) []string {
	var out []string
	for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' }) {
		if name = strings.Join(strings.Fields(name), " "); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// AddTopicNames adds names to a list of other names, without the title and without doubles.
func AddTopicNames(title, others string, more ...string) string {
	var out []string
	seen := map[string]bool{strings.ToLower(title): true}
	for _, name := range append(SplitTopicNames(others), SplitTopicNames(strings.Join(more, ","))...) {
		if key := strings.ToLower(name); !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	return strings.Join(out, ", ")
}

// topicFillers say nothing about which topic is meant, so "the By pane page" is "By pane".
var topicFillers = map[string]bool{
	"a": true, "an": true, "the": true, "page": true, "of": true, "for": true, "and": true, "in": true,
	"on": true, "to": true, "with": true, "feature": true, "screen": true, "tab": true, "view": true,
}

// topicKey is equal for two names of the same thing: word order, plurals and filler words
// do not count.
func topicKey(name string) []string {
	words := strings.FieldsFunc(strings.ToLower(strings.ReplaceAll(name, "'s", "")), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var key []string
	for _, w := range words {
		if !topicFillers[w] {
			key = append(key, singular(w))
		}
	}
	if len(key) == 0 {
		key = words
	}
	slices.Sort(key)
	return slices.Compact(key)
}

func singular(word string) string {
	switch {
	case len(word) > 4 && strings.HasSuffix(word, "ies"):
		return word[:len(word)-3] + "y"
	case len(word) > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") && !strings.HasSuffix(word, "us"):
		return word[:len(word)-1]
	}
	return word
}

// SameTopicName reports whether two names mean the same topic. One wrong letter in a long
// word does not matter.
func SameTopicName(a, b string) bool {
	x, y := topicKey(a), topicKey(b)
	if slices.Equal(x, y) || strings.Join(strings.Fields(strings.ToLower(a)), "") == strings.Join(strings.Fields(strings.ToLower(b)), "") {
		return len(x) > 0
	}
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] && (len(x[i]) < 6 || !oneLetterApart(x[i], y[i])) {
			return false
		}
	}
	return true
}

func oneLetterApart(a, b string) bool {
	x, y := []rune(a), []rune(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(y)-len(x) > 1 {
		return false
	}
	i := 0
	for i < len(x) && x[i] == y[i] {
		i++
	}
	if len(x) == len(y) {
		return i == len(x) || slices.Equal(x[i+1:], y[i+1:]) ||
			i+1 < len(x) && x[i] == y[i+1] && x[i+1] == y[i] && slices.Equal(x[i+2:], y[i+2:])
	}
	return slices.Equal(x[i:], y[i+1:])
}

// broadTopics are areas and activities. Nobody finds a conversation again by them.
var broadTopics = []string{
	"ui", "ux", "tasks", "agents", "agent", "bugs", "bug fix", "bug fixes", "fixes", "general", "misc", "other", "code", "coding", "design",
	"tests", "testing", "planning", "work", "project", "status", "status update", "progress", "changes", "improvements", "features",
	"feedback", "question", "questions", "approval", "instructions", "next steps", "settings", "review", "code review", "documentation",
	"docs", "performance", "refactoring", "release", "git", "terminal", "app", "mabuchii", "conversation", "topic", "unknown", "none",
}

// BroadTopicName is true for a name that is too wide to be a topic.
func BroadTopicName(name string) bool {
	return slices.Contains(broadTopics, strings.Join(strings.Fields(strings.ToLower(name)), " "))
}

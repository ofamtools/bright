package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTopicNamesThatMeanTheSame(t *testing.T) {
	for _, same := range [][2]string{{"By pane page", "by pane"}, {"The message police", "Message Polices"}, {"What's new", "whats new page"}, {"topics of prompts", "Prompt topics"}} {
		if !SameTopicName(same[0], same[1]) {
			t.Errorf("%q and %q are two topics", same[0], same[1])
		}
	}
	if !SameTopicName("message police", "mesage police") {
		t.Error("one wrong letter makes a new topic")
	}
	for _, other := range [][2]string{{"By pane page", "Pane colors"}, {"message police", "message queue"}, {"Task page", "Today page"}} {
		if SameTopicName(other[0], other[1]) {
			t.Errorf("%q and %q are one topic", other[0], other[1])
		}
	}
	if !BroadTopicName(" Bug  fixes ") || BroadTopicName("Tasks page") {
		t.Error("wrong idea of a broad name")
	}
	if got := AddTopicNames("By pane", "catch up", "By Pane", "Catch up, pane view"); got != "catch up, pane view" {
		t.Errorf("names are %q", got)
	}
}

func TestAPartIsFoundAgain(t *testing.T) {
	text := "Please fix the menu. Also the menu: it flickers when I press j.\nAnd make the  footer smaller."
	from := strings.Index(text, "Also")
	part := NewTopicPart("prompt", text, from, strings.Index(text, "\n"))
	raw, _ := json.Marshal(map[string]any{"by": "model", "parts": []TopicPart{part}})
	var meta map[string]any
	_ = json.Unmarshal(raw, &meta)
	link, ok := ReadTopicLink(Relation{From: Ref{"turn", "t"}, Edge: TopicEdge, To: Ref{"topic", "x"}, Meta: meta})
	if !ok || link.By != TopicByModel || len(link.Parts) != 1 || link.Parts[0] != part {
		t.Fatalf("read back as %+v", link)
	}
	corrected := "One more thing first. " + strings.ReplaceAll(text, "it flickers", "it\n   flickers")
	for name, now := range map[string]string{"as it was": text, "corrected": corrected} {
		from, to, ok := link.Parts[0].Find(now)
		if got := strings.Join(strings.Fields(now[from:to]), " "); !ok || got != "Also the menu: it flickers when I press j." {
			t.Errorf("%s: found %q %v", name, got, ok)
		}
	}
	if _, _, ok := part.Find("Something else entirely, about lanes and tasks."); ok {
		t.Error("found in a text that does not have it")
	}
	long := strings.Repeat("Größe zählt hier. ", 300) + "The end of it."
	place := NewTopicPart("response", long, 0, len(long))
	if raw, _ := json.Marshal(place); len(raw) > 220 {
		t.Errorf("a long text is copied: %d bytes", len(raw))
	}
	from, to, ok := place.Find(long)
	if !ok || from != 0 || to != len(long) {
		t.Errorf("a long part is %d to %d of %d", from, to, len(long))
	}
	if from, to, ok := place.Find("Well. " + long); !ok || from != 6 || to != len(long)+6 {
		t.Errorf("moved, a long part is %d to %d of %d", from, to, len(long))
	}
	if _, to, ok := FindWords(text, "make the footers smaller", 0); !ok || to != len(text) {
		t.Error("the nearest words were not found")
	}
}

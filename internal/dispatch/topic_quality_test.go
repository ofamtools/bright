package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
)

type topicSample struct {
	Topics []struct{ Title, Also, About string }

	Exchanges []struct {
		Pane, Text, Answer string
		Want               []struct{ Topic, Words string }
	}
}

// apart is false when two topics share the same words of a text.
func apart(text, a, b string) bool {
	x, y := strings.Index(text, a), strings.Index(text, b)
	return a != "" && b != "" && (x+len(a) <= y || y+len(b) <= x)
}

// TestTopicQuality measures the real model on made-up conversations. It costs money, so it
// runs only when asked: BRIGHT_TEST_EXEC_SUMMARY=1 go test -run TopicQuality -v. Set
// TOPIC_SAMPLES to another file, and TOPIC_BUNDLE to sort several exchanges in one call.
func TestTopicQuality(t *testing.T) {
	if os.Getenv("BRIGHT_TEST_EXEC_SUMMARY") != "1" {
		t.Skip("asks a real model")
	}
	name := os.Getenv("TOPIC_SAMPLES")
	if name == "" {
		name = "exchanges.json"
	}
	raw, err := os.ReadFile("../topics/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var sample topicSample
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	r := newMessageRig(t)
	titles := map[string]string{} // topic ID -> title
	for _, topic := range sample.Topics {
		rec, err := r.st.Create(t.Context(), "topic", "", map[string]any{"title": topic.Title, "otherNames": topic.Also, "description": topic.About})
		if err != nil {
			t.Fatal(err)
		}
		titles[rec.ID] = rec.Title()
	}
	ask := r.courier.topics.ask
	r.courier.topics.ask = func(ctx context.Context, input string, call aiCall) (string, error) {
		out, err := ask(ctx, input, call)
		if os.Getenv("TOPIC_SHOW") != "" {
			t.Logf("%s\n%s", input, out)
		}
		return out, err
	}
	bundle := 1
	_, _ = fmt.Sscan(os.Getenv("TOPIC_BUNDLE"), &bundle)
	var turns []domain.Record
	start := time.Now().Add(-time.Hour)
	for i, ex := range sample.Exchanges {
		turn, err := r.st.Create(t.Context(), "turn", "", map[string]any{
			"title": domain.FirstLine(ex.Text), "prompt": ex.Text, "response": ex.Answer, "paneId": "pane-" + ex.Pane, "status": "answered",
		})
		if err == nil {
			turn, err = r.st.Patch(t.Context(), turn.Ref(), map[string]any{"createdAt": start.Add(time.Duration(i) * time.Second).UTC().Format(time.RFC3339)})
		}
		if err != nil {
			t.Fatal(err)
		}
		turns = append(turns, turn)
	}
	began := time.Now()
	for at := 0; at < len(turns); {
		took := 0
		for left := turns[at:min(at+bundle, len(turns))]; took < len(left); {
			ready := r.courier.topics.bundle(t.Context(), left[took:], time.Now().Add(time.Hour))
			if len(ready) > 0 {
				if err := r.courier.topics.sort(t.Context(), ready); err != nil {
					t.Errorf("exchange %d: %v", at+took+1, err)
				}
			}
			took = len(left)
			// an okay behind turns of this bundle was left for the next round
			for _, turn := range left {
				if len(topicLinksOf(t.Context(), r.st, turn.ID)) == 0 {
					_ = r.courier.topics.bundle(t.Context(), []domain.Record{turn}, time.Now().Add(time.Hour))
				}
			}
		}
		at += took
	}
	calls, _ := r.st.TopicCallsSince(t.Context(), start)

	recs := listKind(t.Context(), r.st, "topic")
	for _, rec := range recs {
		titles[rec.ID] = rec.Title()
	}
	// A new topic is the one that most exchanges with that label got.
	votes := map[string]map[string]int{}
	covers := func(turn domain.Record, link domain.TopicLink, words string) bool {
		if len(link.Parts) == 0 || words == "" {
			return true
		}
		text := turn.StringProp("prompt")
		for _, p := range link.Parts {
			from, to, ok := p.Find(text)
			at := strings.Index(text, words)
			if both := min(to, at+len(words)) - max(from, at); ok && p.In == "prompt" && both*2 >= len(words) {
				return true
			}
		}
		return false
	}
	for i, ex := range sample.Exchanges {
		for _, want := range ex.Want {
			for _, link := range topicLinksOf(t.Context(), r.st, turns[i].ID) {
				if strings.HasPrefix(want.Topic, "NEW ") && covers(turns[i], link, want.Words) {
					if votes[want.Topic] == nil {
						votes[want.Topic] = map[string]int{}
					}
					votes[want.Topic][link.TopicID]++
				}
			}
		}
	}
	means := map[string]string{}
	for _, rec := range recs {
		if rec.StringProp("madeBy") != domain.TopicByModel {
			means[rec.Title()] = rec.ID
		}
	}
	for label, ids := range votes {
		most := 0
		for id, n := range ids {
			if n > most {
				means[label], most = id, n
			}
		}
	}
	hits, misses, extra, wide := 0, 0, 0, 0
	for i, ex := range sample.Exchanges {
		links := topicLinksOf(t.Context(), r.st, turns[i].ID)
		right := map[string]bool{}
		for _, want := range ex.Want {
			found := false
			for _, link := range links {
				if link.TopicID == means[want.Topic] {
					right[link.TopicID] = true
					found = found || covers(turns[i], link, want.Words)
				}
			}
			for _, other := range ex.Want { // its part must not hold the part of another topic
				if link, ok := topicLink(t.Context(), r.st, turns[i].ID, means[want.Topic]); found && ok && other.Topic != want.Topic && apart(ex.Text, want.Words, other.Words) && covers(turns[i], link, other.Words) {
					wide++
					t.Logf("WIDE %2d %s holds %q", i+1, want.Topic, other.Words)
				}
			}
			if found {
				hits++
				continue
			}
			misses++
			var got []string
			for _, link := range links {
				got = append(got, titles[link.TopicID])
			}
			t.Logf("MISS %2d %s (%s), got %q: %s", i+1, want.Topic, want.Words, got, ex.Text)
		}
		for _, link := range links {
			if !right[link.TopicID] {
				extra++
				t.Logf("EXTRA %2d %s: %s", i+1, titles[link.TopicID], ex.Text)
			}
		}
	}
	used := map[string]bool{}
	for _, id := range means {
		used[id] = true
	}
	doubles := 0
	for _, rec := range recs {
		if rec.StringProp("madeBy") == domain.TopicByModel {
			if !used[rec.ID] {
				doubles++
			}
			t.Logf("NEW TOPIC %q (%s) under %q, wanted %v", rec.Title(), rec.StringProp("description"), titles[rec.StringProp("parentId")], used[rec.ID])
		}
	}
	t.Logf("%d of %d parts right, %d missed, %d links too many, %d parts too wide, %d new topics too many; %d calls, $%.4f, %s",
		hits, hits+misses, misses, extra, wide, doubles, calls.Calls, calls.Cost, time.Since(began).Round(time.Second))
	if hits*100 < 85*(hits+misses) {
		t.Errorf("only %d of %d parts are right", hits, hits+misses)
	}
}

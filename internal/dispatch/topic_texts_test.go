package dispatch

import (
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
	"ofam.dev/mabuchii/internal/workers"
)

// The record has the end of an answer, off the screen; the agent's file has all of it.
func TestTopicsAreSortedInTheTextOfTheFile(t *testing.T) {
	r := newTopicRig(t)
	home := filepath.Dir(r.st.Path())
	t.Setenv("HOME", home)
	lost := "The export makes a zip now, and it leaves out every folder that Git ignores, however deep it lies below the project. " +
		"MIDDLE of it that must not be stored anywhere. " + strings.Repeat("It has more to say about zips. ", 20) + "That is all about the export."
	kept := "The footer has one line less, so the page has room."
	whole := lost + "\n\n" + kept
	talk := faketalk.New(t, home, "s1")
	turn := r.turn("jjPlease do the export", map[string]any{"harness": "claude", "response": kept + " ctx 60%", "captureSource": "vt", "transcriptPath": talk.Path(), "promptId": "p1"})
	talk.Ask("p1", "Please do the export", turn.CreatedAt)
	talk.Answer("m1", whole)
	// A part from before, saved from the text in the record.
	old := domain.NewTopicPart("response", kept+" ctx 60%", 0, len(kept))
	if _, err := r.st.Create(t.Context(), "topic", "footer", map[string]any{"title": "Footer"}); err != nil {
		t.Fatal(err)
	}
	link := domain.TopicLink{By: domain.TopicByOwner, Parts: []domain.TopicPart{old}}
	if _, err := r.st.Relate(t.Context(), turn.Ref(), domain.TopicEdge, domain.Ref{Kind: "topic", ID: "footer"}, link.Meta()); err != nil {
		t.Fatal(err)
	}

	r.round("") // the model has no answer, so the turn waits
	r.sorter.ResetRest()
	if n := r.round(`{"exchanges":[{"n":1,"parts":[{"topic":"a","first":"do the export","answer":[1]}]}],"new":[{"id":"a","title":"Project export","about":"a zip"}]}`); n != 1 {
		t.Fatalf("took %d turns", n)
	}
	if in := r.inputs[1]; !strings.Contains(in, "The export makes a zip now") || strings.Contains(in, "jjPlease") {
		t.Errorf("the model got: %s", in)
	}
	found := map[string]string{}
	for _, link := range workers.TopicLinksOf(t.Context(), r.st, turn.ID) {
		for _, part := range link.Parts {
			if from, to, ok := part.Find(whole); ok && part.In == "response" {
				found[link.By] = whole[from:to]
			}
		}
	}
	if found[domain.TopicByModel] != lost || found[domain.TopicByOwner] != kept {
		t.Errorf("found again: %q", found)
	}
	said := r.must(true, "topic.turns", map[string]any{"id": "footer"}).Data.(saidRows)
	if len(said) != 1 || len(said[0].Answer) != 1 || said[0].Answer[0] != kept {
		t.Errorf("topic.turns: %+v", said)
	}
	rows := []string{}
	recs, _ := r.st.List(t.Context(), domain.Query{IncludeArchived: true})
	for _, rec := range recs {
		for _, v := range rec.Props {
			rows = append(rows, domain.FormatValue(v))
		}
	}
	rels, _ := r.st.AllRelations(t.Context())
	for _, rel := range rels {
		rows = append(rows, domain.FormatValue(rel.Meta))
	}
	if strings.Contains(strings.Join(rows, "\n"), "MIDDLE") {
		t.Error("the text of the file was stored")
	}
}

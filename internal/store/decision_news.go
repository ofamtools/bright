package store

import (
	"context"
	"errors"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func decisionNewsSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.DecisionBorderSetting: {
			"title": "New Decisions: Border of the Pane", "value": domain.BorderGradient, "valueType": "enum", "category": "appearance",
			"options":     []string{domain.BorderGradient, domain.BorderGradientAmber, domain.BorderGradientTeal, domain.BorderPlain, domain.BorderOff},
			"description": "The border of a pane whose agent asked something that you have not seen. gradient: from violet to pink. gradient_amber: from amber to pink. gradient_teal: from teal to pink. plain: all pink. off: the border stays as it is. It goes before the border colour of waiting messages, which keep their background and their count.",
		},
		domain.DecisionMovementSetting: {
			"title": "New Decisions: Colour Runs", "value": true, "valueType": "bool", "category": "appearance",
			"description": "When a decision comes in, the gradient runs for 5 seconds: around the pane that asked, and over Decisions in the list of pages, on whatever page you are. Off: nothing moves.",
		},
		domain.DecisionTopRowSetting: {
			"title": "New Decisions: Top Row", "value": domain.TopRowWords, "valueType": "enum", "category": "appearance",
			"options":     []string{domain.TopRowWords, domain.TopRowBadge},
			"description": "words: the top row says \"◆ 2 new decisions\". badge: only \"◆ 2\". After you have seen them it is the quiet \"? 2Q\" again.",
		},
	}
}

// seedDecisionNews adds the property that says whether a decision was seen. What was open in an
// older database before Mabuchii kept this is not new.
func seedDecisionNews(ctx context.Context, s *Store) error {
	ref := domain.Ref{Kind: "noun", ID: "decision"}
	noun, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	if _, has := noun.NounSchema().PropertySpec(domain.SeenAtProp); has {
		return nil
	}
	if err := addProperties(ctx, s, ref.ID, []map[string]any{{
		"name": domain.SeenAtProp, "label": "Seen", "type": string(domain.PropDateTime), "history": domain.HistoryLatest,
		"description": "When you first had it on the screen. Empty: it is new to you.",
	}}); err != nil {
		return err
	}
	open, err := s.List(ctx, domain.Query{Kind: ref.ID})
	for _, rec := range open {
		if domain.IsNewDecision(rec) {
			err = errors.Join(err, s.NoteOn(ctx, rec.Ref(), domain.DecisionSeen(time.Now())))
		}
	}
	return err
}

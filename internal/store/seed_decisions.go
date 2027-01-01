package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func decisionNoun() domain.NounSchema { return nounInFiles("decision") }

func queueEntryOfDecision() domain.PropertySpec {
	return domain.PropertySpec{Name: "queueEntryId", Label: "Waits in the Queue", Type: domain.PropRef, TargetKind: "queue_entry", Description: "What waits in a queue until this is decided"}
}

func decisionModeProps() map[string]any {
	return map[string]any{
		"title":       "Decision Mode",
		"targetKind":  "decision",
		"enabled":     true,
		"priority":    75,
		"description": "Decision actions: answer (the answer goes to the waiting agent), dismiss, open again.",
	}
}

// seedDecisions adds the noun, and files the records that belong to it there.
func seedDecisions(ctx context.Context, s *Store) error {
	n := decisionNoun()
	isNew, err := ensureCounted(ctx, s, "noun", n.Kind, map[string]any{
		"title": n.Plural, "labelProp": n.LabelProp, "plural": n.Plural, "icon": n.Icon, "color": n.Color,
		"description": n.Description, "minorMode": n.MinorMode, "columns": n.Columns, "properties": n.Properties,
	})
	if err != nil {
		return err
	}
	entry := queueEntryOfDecision()
	if err := addProperties(ctx, s, n.Kind, []map[string]any{{
		"name": entry.Name, "label": entry.Label, "type": entry.Type, "targetKind": entry.TargetKind, "description": entry.Description,
	}}); err != nil {
		return err
	}
	if err := ensure(ctx, s, "mode", n.MinorMode, modeSyncProps(decisionModeProps())); err != nil {
		return err
	}
	if isNew {
		if err := questionsAreTheOwners(ctx, s); err != nil {
			return err
		}
	}
	if err := repairOwnerQuestions(ctx, s); err != nil {
		return err
	}
	if err := fileDecisions(ctx, s); err != nil {
		return err
	}
	return seedDecisionNews(ctx, s)
}

// questionsAreTheOwners updates the question noun of an older database, once. What the user
// changed in it stays.
func questionsAreTheOwners(ctx context.Context, s *Store) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "question"})
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	patch := map[string]any{}
	if rec.StringProp(domain.OpensOnProp) == "questions" {
		patch[domain.OpensOnProp] = "my_questions decisions"
	}
	if rec.StringProp("plural") == "Questions & Q&A" {
		patch["plural"], patch["title"] = "My Questions", "My Questions"
		patch["description"] = "What you asked, in your own words, with the answer. What agents ask you is a decision."
	}
	owners := map[string][2]string{"questionKind": {"for_me", "my_question"}, "direction": {"from_agent", "from_user"}}
	if props, ok := rec.Props["properties"].([]any); ok {
		for _, raw := range props {
			spec, _ := raw.(map[string]any)
			name, _ := spec["name"].(string)
			if change, has := owners[name]; has && spec["default"] == change[0] {
				spec["default"] = change[1]
				patch["properties"] = props
			}
		}
	}
	if len(patch) == 0 {
		return nil
	}
	_, err = s.Patch(ctx, rec.Ref(), patch)
	return err
}

// repairOwnerQuestions puts the owner's questions right that were saved as an agent's: only
// their direction was given, and the kind was filled in as "for_me". IDs, links and dates stay,
// and a second run finds nothing to do.
func repairOwnerQuestions(ctx context.Context, s *Store) error {
	return eachQuestion(ctx, s, func(q domain.Record) error {
		if domain.AskKind(q) != domain.AskQuestion || q.StringProp("questionKind") != "for_me" {
			return nil
		}
		return s.CorrectStatus(ctx, q, "questionKind", "my_question")
	})
}

// fileDecisions moves what agents asked from question to decision. The ID, dates, tags, stars
// and groups stay, all links move along, and Undo steps over it. Text that was read off a
// screen stays a question. A second run finds nothing to do.
func fileDecisions(ctx context.Context, s *Store) error {
	var failed error
	err := eachQuestion(ctx, s, func(q domain.Record) error {
		if domain.FiledAs(q.Kind, q.ID, q.Props) == q.Kind {
			return nil
		}
		if _, err := s.Patch(ctx, q.Ref(), map[string]any{
			"kind": "decision", "updatedAt": q.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}); err != nil {
			failed = errors.Join(failed, fmt.Errorf("move %s to decision: %w", q.Ref(), err))
		}
		return nil
	})
	return errors.Join(err, failed)
}

func eachQuestion(ctx context.Context, s *Store, do func(domain.Record) error) error {
	recs, err := s.List(ctx, domain.Query{Kind: "question", IncludeArchived: true})
	if err != nil {
		return err
	}
	for _, q := range recs {
		if err := do(q); err != nil {
			return err
		}
	}
	return nil
}

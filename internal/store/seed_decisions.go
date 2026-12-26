package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bright/internal/domain"
)

func decisionSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.DecisionsPageSetting: {
			"title": "Decisions and My Questions Pages", "value": true, "valueType": "bool", "category": "display",
			"description": "What agents ask you is on the Decisions page (8), what you asked is on the My questions page (g Q). Off: both are on the one Questions page (8), as before.",
		},
		domain.ScreenQuestionsSetting: {
			"title": "Collect Questions From the Screen", "value": false, "valueType": "bool", "category": "signals",
			"description": "Off: only real questions are saved, those an agent asks with a tool or a hook. On: lines on a terminal that look like questions are saved too, under Read off the screen on the Decisions page. What was collected before stays there.",
		},
	}
}

func decisionNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "decision",
		LabelProp:   "title",
		Plural:      "Decisions",
		Icon:        "?",
		Color:       "amber",
		Description: "What an agent wants you to decide: a short explanation, the options, and the one it suggests.",
		MinorMode:   "minor.decision",
		Columns:     []string{"title", "status", "answer", "taskId", "paneId"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "details", Label: "Explanation", Type: domain.PropText},
			{Name: "choices", Label: "Options", Type: domain.PropJSON},
			{Name: "recommended", Label: "Suggested", Type: domain.PropString},
			{Name: domain.SeveralProp, Label: "More Than One May Be Picked", Type: domain.PropBool, Default: false},
			{Name: "status", Type: domain.PropEnum, Options: []string{"open", "answered", "dismissed"}, Default: "open"},
			{Name: "answer", Type: domain.PropText},
			{Name: domain.PickedProp, Label: "Picked Options", Type: domain.PropJSON},
			{Name: "notes", Label: "Your Notes", Type: domain.PropText},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
			{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
			queueEntryOfDecision(),
			{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
			{Name: "groupId", Type: domain.PropString},
			{Name: "groupTitle", Type: domain.PropString},
			{Name: "groupOrder", Type: domain.PropInt},
			{Name: "batchId", Type: domain.PropString},
			{Name: "batchTitle", Type: domain.PropString},
			{Name: "batchIndex", Type: domain.PropInt},
			{Name: "batchTotal", Type: domain.PropInt},
			{Name: "prompt", Type: domain.PropText},
			{Name: "default", Type: domain.PropString},
			{Name: "required", Type: domain.PropBool, Default: false},
			{Name: "unread", Type: domain.PropBool, Default: false},
			{Name: "batchSubmittedAt", Type: domain.PropDateTime},
			{Name: "deliveredAt", Type: domain.PropDateTime},
			{Name: "source", Type: domain.PropString},
			{Name: "wants", Label: "Wants To", Type: domain.PropString, Description: "What an agent wants to do with a program or a place on the disk: stop, kill, free or trim, or allow or revoke the commands of a tool"},
			{Name: "programId", Label: "Program Number", Type: domain.PropInt},
			{Name: "programStarted", Label: "Program Started", Type: domain.PropDateTime},
			{Name: "placeId", Label: "Place on the Disk", Type: domain.PropString},
			{Name: "starred", Type: domain.PropBool, Default: false},
			{Name: "pinned", Type: domain.PropBool, Default: false},
			{Name: "tags", Type: domain.PropTags},
		},
	}
}

func queueEntryOfDecision() domain.PropertySpec {
	return domain.PropertySpec{Name: "queueEntryId", Label: "Waits in the Queue", Type: domain.PropRef, TargetKind: "queue_entry", Description: "What waits in a queue until this is decided"}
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
	if err := ensure(ctx, s, "mode", n.MinorMode, map[string]any{
		"title": "Decision Mode", "targetKind": n.Kind, "enabled": true, "priority": 75,
		"description": "Decision actions: answer (the answer goes to the waiting agent), dismiss, open again.",
	}); err != nil {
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

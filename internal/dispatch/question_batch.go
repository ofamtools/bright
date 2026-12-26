package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchQuestionBatchAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "question.ask_batch":
		res, err := d.dispatchQuestionAskBatch(ctx, actionID, args)
		return res, true, err
	case "question.submit_batch":
		res, err := d.dispatchQuestionSubmitBatch(ctx, actionID, args)
		return res, true, err
	default:
		return Result{}, false, nil
	}
}

func (d *Dispatcher) dispatchQuestionAskBatch(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	items, err := domain.ParseBatchQuestions(args["questions"])
	if err != nil {
		return Result{}, err
	}

	batchID := strings.TrimSpace(strArg(args, "batchId"))
	if batchID == "" {
		batchID = domain.NewQuestionBatchID()
	}
	batchTitle := strings.TrimSpace(strArg(args, "title"))
	if batchTitle == "" {
		batchTitle = fmt.Sprintf("Questionnaire (%s)", batchID)
	}

	taskID := strings.TrimSpace(strArg(args, "taskId"))
	paneID := strings.TrimSpace(strArg(args, "paneId"))
	if paneID == "" {
		paneID = strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID"))
	}
	laneID := strings.TrimSpace(strArg(args, "laneId"))
	explicitProjects := parseStringListArg(args["projectId"])

	total := len(items)
	created := make([]domain.Record, 0, total)
	for i, item := range items {
		props := map[string]any{
			"title":        item.Title,
			"status":       "open",
			"questionKind": "for_me",
			"direction":    "from_agent",
			"unread":       true,
			"batchId":      batchID,
			"batchTitle":   batchTitle,
			"batchIndex":   i + 1,
			"batchTotal":   total,
			"groupId":      batchID,
			"groupTitle":   batchTitle,
			"groupOrder":   i + 1,
			"required":     item.Required,
		}
		if item.Prompt != "" {
			props["prompt"] = item.Prompt
		}
		if details := cmp.Or(item.Details, item.Prompt); details != "" {
			props["details"] = details
		}
		if len(item.Choices) > 0 {
			props["choices"] = item.Choices
		}
		if item.Default != "" {
			props["default"] = item.Default
		}
		if item.Kind != "" {
			props["fieldKind"] = item.Kind
		}
		if taskID != "" {
			props["taskId"] = taskID
		}
		if paneID != "" {
			props["paneId"] = paneID
		}
		if laneID != "" {
			props["laneId"] = laneID
		}

		rec, err := d.store.Create(ctx, "question", "", props)
		if err != nil {
			return Result{}, err
		}
		var parentRefs []domain.Ref
		if taskID != "" {
			tRef := domain.Ref{Kind: "task", ID: taskID}
			_, _ = d.store.Relate(ctx, tRef, "asks", rec.Ref(), nil)
			parentRefs = append(parentRefs, tRef)
		}
		if paneID != "" {
			pRef := domain.Ref{Kind: "pane", ID: paneID}
			_, _ = d.store.Relate(ctx, pRef, "captured", rec.Ref(), nil)
			parentRefs = append(parentRefs, pRef)
		}
		if laneID != "" {
			lRef := domain.Ref{Kind: "lane", ID: laneID}
			_, _ = d.store.Relate(ctx, lRef, "asks", rec.Ref(), nil)
			parentRefs = append(parentRefs, lRef)
		}
		d.applyInheritedProjects(ctx, rec, explicitProjects, parentRefs...)
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		created = append(created, rec)
	}

	data := map[string]any{
		"batchId":   batchID,
		"title":     batchTitle,
		"count":     len(created),
		"questions": created,
	}
	if taskID != "" {
		data["taskId"] = taskID
	}
	if paneID != "" {
		data["paneId"] = paneID
	}
	if laneID != "" {
		data["laneId"] = laneID
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Created batch questionnaire %q (%s · %d question(s))", batchTitle, batchID, len(created)),
		Data:     data,
	}, nil
}

func (d *Dispatcher) dispatchQuestionSubmitBatch(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	batchID := strings.TrimSpace(strArg(args, "batchId"))
	if batchID == "" {
		return Result{}, errors.New("batchId is required")
	}
	answerMap, err := domain.ParseBatchAnswers(args["answers"])
	if err != nil {
		return Result{}, err
	}

	rawQs, err := d.store.List(ctx, domain.Query{
		Kind:    "question",
		Filters: map[string]string{"batchId": batchID},
		Limit:   500,
	})
	if err != nil {
		return Result{}, err
	}
	batchQs := domain.NormalizeBatchQuestionRecords(rawQs)
	if len(batchQs) == 0 {
		return Result{}, fmt.Errorf("question batch %q not found", batchID)
	}

	// Validate required questions before mutating any record.
	var missingRequired []string
	matched := 0
	for _, q := range batchQs {
		ans, hasNew := answerMap[q.ID]
		if hasNew && strings.TrimSpace(ans) != "" {
			matched++
			continue
		}
		if q.BoolProp("required") && strings.TrimSpace(q.StringProp("answer")) == "" {
			missingRequired = append(missingRequired, fmt.Sprintf("%s (%s)", q.Title(), q.ID))
		}
	}
	if len(missingRequired) > 0 {
		return Result{}, fmt.Errorf("required question(s) unanswered: %s", strings.Join(missingRequired, ", "))
	}
	if matched == 0 {
		return Result{}, fmt.Errorf("none of the provided answers matched questions in batch %q", batchID)
	}

	submittedAt := time.Now().UTC().Format(time.RFC3339)
	updatedQs := make([]domain.Record, 0, len(batchQs))
	answeredIDs := make([]string, 0, matched)

	var batchTitle, taskID, paneID, laneID string
	for _, q := range batchQs {
		if batchTitle == "" {
			batchTitle = cmp.Or(strings.TrimSpace(q.StringProp("batchTitle")), strings.TrimSpace(q.StringProp("groupTitle")))
		}
		if taskID == "" {
			taskID = strings.TrimSpace(q.StringProp("taskId"))
		}
		if paneID == "" {
			paneID = strings.TrimSpace(q.StringProp("paneId"))
		}
		if laneID == "" {
			laneID = strings.TrimSpace(q.StringProp("laneId"))
		}

		if ans, ok := answerMap[q.ID]; ok && strings.TrimSpace(ans) != "" {
			patched, err := d.patchWithRules(ctx, q.Ref(), map[string]any{
				"answer":           strings.TrimSpace(ans),
				"status":           "answered",
				"unread":           false,
				"batchSubmittedAt": submittedAt,
			})
			if err != nil {
				return Result{}, err
			}
			d.scanUserPrompt(ctx, cmp.Or(patched.StringProp("paneId"), paneID), cmp.Or(patched.StringProp("taskId"), taskID), strings.TrimSpace(ans))
			updatedQs = append(updatedQs, patched)
			answeredIDs = append(answeredIDs, patched.ID)
		} else {
			updatedQs = append(updatedQs, q)
		}
	}
	if batchTitle == "" {
		batchTitle = batchID
	}

	items := make([]domain.BatchAnswerItem, 0, len(updatedQs))
	for i, q := range updatedQs {
		ans := strings.TrimSpace(q.StringProp("answer"))
		if ans == "" {
			continue
		}
		idx := q.IntProp("batchIndex")
		if idx <= 0 {
			idx = i + 1
		}
		items = append(items, domain.BatchAnswerItem{
			ID:       q.ID,
			Index:    idx,
			Title:    q.Title(),
			Prompt:   strings.TrimSpace(q.StringProp("prompt")),
			Answer:   ans,
			Required: q.BoolProp("required"),
		})
	}

	markdown := domain.FormatBatchAnswerMarkdown(batchTitle, batchID, items)

	deliver := boolArg(args, "deliver", true)
	delivered := false
	deliveredAt := ""
	turnID := ""
	later := ""
	var meta map[string]any
	var warnings []string

	if deliver && paneID != "" && d.mux != nil {
		asked := domain.Record{Kind: "question", Props: map[string]any{"title": updatedQs[0].Title(), "paneId": paneID, "taskId": taskID}}
		sending, err := d.answerQuestion(ctx, asked, PaneText{
			Text: markdown, Title: "Questionnaire Answered: " + batchTitle,
			TaskID: taskID, LaneID: laneID, BatchID: batchID, Feed: true,
		})
		switch {
		case err != nil:
			warnings = append(warnings, fmt.Sprintf("failed to deliver batch answers to pane %s: %v", paneID, err))
		case !sending.Sent:
			later = " · " + sending.Note()
			meta = noPane(sending)
			warnings = append(warnings, sending.Note())
		default:
			delivered = true
			paneID = sending.gotBy()
			pInfo, _ := d.mux.Get(paneID)
			deliveredAt = time.Now().UTC().Format(time.RFC3339)
			for _, qid := range answeredIDs {
				_, _ = d.store.Patch(ctx, domain.Ref{Kind: "question", ID: qid}, map[string]any{
					"deliveredAt": deliveredAt,
				})
			}
			turnProps := map[string]any{
				"title":       fmt.Sprintf("Questionnaire Answered: %s", batchTitle),
				"role":        "user",
				"status":      "working",
				"prompt":      markdown,
				"unread":      false,
				"harness":     cmp.Or(pInfo.Harness, d.store.DefaultHarness(ctx)),
				"paneId":      paneID,
				"batchId":     batchID,
				"deliveredAt": deliveredAt,
			}
			if taskID != "" {
				turnProps["taskId"] = taskID
			}
			if laneID != "" {
				turnProps["laneId"] = laneID
			}
			if tr, terr := d.store.Create(ctx, "turn", "", turnProps); terr == nil {
				turnID = tr.ID
				var turnParents []domain.Ref
				if taskID != "" {
					tRef := domain.Ref{Kind: "task", ID: taskID}
					_, _ = d.store.Relate(ctx, tr.Ref(), "about", tRef, nil)
					turnParents = append(turnParents, tRef)
				}
				if laneID != "" {
					lRef := domain.Ref{Kind: "lane", ID: laneID}
					_, _ = d.store.Relate(ctx, tr.Ref(), "about", lRef, nil)
					turnParents = append(turnParents, lRef)
				}
				turnParents = append(turnParents, domain.Ref{Kind: "pane", ID: paneID})
				d.applyInheritedProjects(ctx, tr, nil, turnParents...)
			}
		}
	}

	bundle := domain.QuestionBatchBundle{
		BatchID:     batchID,
		Title:       batchTitle,
		TaskID:      taskID,
		PaneID:      paneID,
		LaneID:      laneID,
		Count:       len(updatedQs),
		Answered:    len(items),
		SubmittedAt: submittedAt,
		DeliveredAt: deliveredAt,
		Delivered:   delivered,
		TurnID:      turnID,
		Markdown:    markdown,
		Answers:     items,
	}

	msg := fmt.Sprintf("Submitted batch %q (%d/%d answered)", batchTitle, len(items), len(updatedQs))
	if delivered {
		msg += fmt.Sprintf(" · delivered to %s", paneID)
	}
	msg += later
	return Result{
		ActionID: actionID,
		Message:  msg,
		Data:     bundle,
		Warnings: warnings,
		Meta:     meta,
	}, nil
}

// askMarks gives the kind and direction to save a question with. One mark is enough to say
// that the owner asked it.
func askMarks(args map[string]any) (kind, direction string) {
	asked := domain.Record{Kind: "question", Props: map[string]any{
		"questionKind": strArg(args, "questionKind"), "direction": strArg(args, "direction"),
	}}
	if domain.AskKind(asked) == domain.AskQuestion {
		return "my_question", "from_user"
	}
	return "for_me", "from_agent"
}

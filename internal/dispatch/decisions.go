package dispatch

import (
	"context"
	"encoding/json"
	"maps"
	"strings"

	"bright/internal/domain"
)

// dispatchDecisionAction runs the actions of the noun decision. Asking, answering and
// dismissing are the ones of question: an agent may use either name.
func (d *Dispatcher) dispatchDecisionAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	var res Result
	var err error
	switch actionID {
	case "decision.ask":
		asked := maps.Clone(args)
		asked["questionKind"], asked["direction"] = "for_me", "from_agent"
		res, err = d.dispatchBuiltin(ctx, "question.ask", asked)
	case "decision.answer", "decision.dismiss":
		res, err = d.dispatchBuiltin(ctx, strings.Replace(actionID, "decision", "question", 1), args)
	case "decision.reopen":
		var rec domain.Record
		rec, err = d.patchWithRules(ctx, domain.Ref{Kind: "decision", ID: strArg(args, "id")}, map[string]any{"status": "open"})
		res = Result{Message: "Opened " + rec.ID + " again", Done: rec}
	default:
		return Result{}, false, nil
	}
	res.ActionID = actionID
	return res, true, err
}

// askMarks gives the kind and direction to save a question with. One mark is enough to say
// that the owner asked it. Without any, an agent asks, unless the answer comes with it.
func askMarks(args map[string]any) (kind, direction string) {
	marks := map[string]any{"questionKind": strArg(args, "questionKind"), "direction": strArg(args, "direction")}
	owners := domain.AskKind(domain.Record{Kind: "question", Props: marks}) == domain.AskQuestion
	if marks["questionKind"] == "" && marks["direction"] == "" {
		owners = strArg(args, "answer") != "" && len(domain.Strings(args["choices"])) == 0
	}
	if owners {
		return "my_question", "from_user"
	}
	return "for_me", "from_agent"
}

func several(args map[string]any) bool { return boolArg(args, domain.SeveralProp, false) }

// askedTogether is the list of questions, which the command line gives as JSON text.
func askedTogether(args map[string]any) []any {
	list, _ := args["questions"].([]any)
	if text, ok := args["questions"].(string); ok {
		_ = json.Unmarshal([]byte(text), &list)
	}
	return list
}

// choicesOf reads the options. The command line gives "A,B" as a list with one item.
func choicesOf(args map[string]any) any {
	list := domain.Strings(args["choices"])
	if len(list) == 1 {
		list = domain.Strings(list[0])
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

// waitsForIt notes the run and the thing in a queue that wait for a decision.
func waitsForIt(props, args map[string]any) {
	for _, name := range []string{"runId", "queueEntryId"} {
		if id := strArg(args, name); id != "" {
			props[name] = id
		}
	}
}

func laneOf(args map[string]any) string { return strArg(args, "laneId") }

// readAnswer reads an answer: text, picked options, notes, or a mix. The first result is the
// answer as text, empty when there is none.
func readAnswer(args map[string]any) (string, map[string]any) {
	text, notes := strings.TrimSpace(strArg(args, "answer")), strings.TrimSpace(strArg(args, "notes"))
	picked := domain.Strings(args[domain.PickedProp])
	if text == "" {
		text = strings.Join(picked, ", ")
	}
	if text == "" {
		text, notes = notes, "" // only notes: they are the answer
	}
	// A second answer replaces the whole first one, so nil takes old picks and notes away.
	patch := map[string]any{"answer": text, "status": "answered", domain.PickedProp: nil, "notes": nil}
	if len(picked) > 0 {
		patch[domain.PickedProp] = picked
	}
	if notes != "" {
		patch["notes"] = notes
	}
	return text, patch
}

// withExtras adds the picked options and notes that a batch has for one decision.
func withExtras(answers any, id string, patch map[string]any) map[string]any {
	list, _ := answers.([]any)
	for _, item := range list {
		if m, ok := item.(map[string]any); ok && strArg(m, "id") == id {
			_, more := readAnswer(m)
			patch["notes"], patch[domain.PickedProp] = more["notes"], more[domain.PickedProp]
		}
	}
	return patch
}

// replyText is what the waiting agent reads: the answer, and the owner's notes below it.
func replyText(q domain.Record) string {
	answer, notes := strings.TrimSpace(q.StringProp("answer")), strings.TrimSpace(q.StringProp("notes"))
	if notes == "" {
		return answer
	}
	return answer + "\nNotes: " + notes
}

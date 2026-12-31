package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue"
)

// repairNames are the properties that say what an entry of a queue repairs.
var repairNames = []string{"repairOf", "repairRoot", "repairAttempt", "repairAlertId"}

// What the owner can say to a repair that comes again and again. The agent that handed it in gets it.
const (
	repairGoesOn   = "Keep going: this repair goes out as well"
	repairRethinks = "Stop patching: find the cause first and tell me"
	repairReverts  = "Take the change back that began it"
)

// alertRepeatedRepair asks the owner about an entry that repairs the same release once more than
// the setting allows without a word. That is one question for each attempt, and nothing waits for the answer.
func (d *Dispatcher) alertRepeatedRepair(ctx context.Context, e domain.Record) (domain.Record, error) {
	attempt, from := e.IntProp("repairAttempt"), queue.RepairAlertThreshold(ctx, d.store)
	if e.StringProp("repairOf") == "" || from == 0 || attempt < from || e.StringProp("repairAlertId") != "" {
		return e, nil
	}
	asked := ""
	if last := e.StringProp("replacesId"); last != "" {
		if before, err := d.store.Get(ctx, domain.Ref{Kind: "queue_entry", ID: last}); err == nil &&
			before.StringProp("repairRoot") == e.StringProp("repairRoot") && before.IntProp("repairAttempt") == attempt {
			asked = before.StringProp("repairAlertId") // the same attempt, handed in again
		}
	}
	if asked == "" {
		chain, err := queue.RepairsBefore(ctx, d.store, e)
		if err != nil {
			return e, err
		}
		res, err := d.Execute(domain.WithOrigin(ctx, "Mabuchii"), "decision.ask", map[string]any{
			"title":   fmt.Sprintf("Repair attempt %d for %s: %s", attempt, e.StringProp("repairRoot"), e.Title()),
			"details": repairStory(e, chain),
			"choices": []any{repairGoesOn, repairRethinks, repairReverts}, "recommended": repairRethinks,
			"paneId": e.StringProp("paneId"), "taskId": e.StringProp("taskId"), "laneId": e.StringProp("laneId"), "queueEntryId": e.ID,
		})
		if err != nil {
			return e, err
		}
		rec, _ := res.Data.(domain.Record)
		if asked = rec.ID; asked == "" {
			return e, errors.New("the question was not saved")
		}
	}
	marked, err := d.store.Patch(ctx, e.Ref(), map[string]any{"repairAlertId": asked})
	if err != nil {
		return e, err
	}
	return marked, nil
}

// repairStory tells the chain of repairs from the first release to this entry.
func repairStory(e domain.Record, before []domain.Record) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s was repaired before, and it is not right yet. This is attempt %d. The release goes on meanwhile.\n\n## The chain\n\n- **%s**: where it began\n",
		e.StringProp("repairRoot"), e.IntProp("repairAttempt"), e.StringProp("repairRoot"))
	for _, r := range before {
		repairLine(&b, r, "went out in "+cmp.Or(r.StringProp("releaseTag"), "a release without a known tag"))
	}
	repairLine(&b, e, "handed in now")
	if text := strings.TrimSpace(e.StringProp("handoff")); text != "" {
		fmt.Fprintf(&b, "\n## What fails again, in the words of the handoff\n\n%s\n", text)
	}
	return b.String()
}

func repairLine(b *strings.Builder, r domain.Record, became string) {
	fmt.Fprintf(b, "- **Attempt %d**, repairs %s, %s: %s\n", r.IntProp("repairAttempt"), r.StringProp("repairOf"), became, r.Title())
	if text := domain.FirstLine(r.StringProp("text")); text != "" {
		fmt.Fprintf(b, "  %s\n", text)
	}
}

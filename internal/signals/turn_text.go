package signals

import (
	"context"
	"time"

	"bright/internal/domain"
	"bright/internal/transcript"
	"bright/internal/turntext"
)

// followFrom is how old a finished turn can be when Bright first says how whole its texts
// are. Older ones stay as they are; their text is read when they are shown.
const followFrom = 10 * time.Minute

// AwaitText adds to a patch how far the texts of a turn are, and reports whether it is time
// to look for the turns of this pane in what the tool saved.
func (e *Extractor) AwaitText(ctx context.Context, tr domain.Record, tool, status string, patch map[string]any) (look bool) {
	state := tr.StringProp(domain.TextStateProp)
	if state == "" && e.now().Sub(tr.CreatedAt) > followFrom && !domain.UnfinishedStatus(tr.StringProp("status")) {
		return false
	}
	look = status != "running" && transcript.Saves(tool) && !turntext.ScreenOnly(ctx, e.store)
	switch {
	case state == domain.TextWhole || domain.PromptFromAgent(tr): // a hook says it
	case status == "running", look && state == "":
		patch[domain.TextStateProp] = domain.TextOpen
	case !look:
		patch[domain.TextStateProp] = domain.TextScreen
	}
	return look
}

// markWhole says in the same write as the text that a turn is finished and complete.
func (e *Extractor) markWhole(patch map[string]any) {
	patch[domain.TextStateProp] = domain.TextWhole
	patch["wholeAt"] = e.now().UTC().Format(time.RFC3339Nano)
}

// Settle looks for the turns of a pane that no hook finished in what the tool saved. A turn
// keeps where its text is, not the text.
func (e *Extractor) Settle(ctx context.Context, paneID string) {
	defer e.hookPanes.lock(paneID)()
	pane, _ := e.paneRecord(ctx, paneID)
	over := pane.StringProp("runStatus") == "exited"
	finder := turntext.NewFinder(ctx, e.store, transcript.Tail)
	asked := map[string]string{} // the turn of each prompt, for those sent into its work
	for _, tr := range e.paneTurns(ctx, paneID) {
		asked[tr.StringProp("promptId")] = tr.ID
		if tr.StringProp(domain.TextStateProp) != domain.TextOpen {
			continue
		}
		patch := map[string]any{}
		found, err := finder.Find(tr)
		x := found.Exchange()
		switch {
		case err == nil && x.Done():
			patch = found.Pointer()
			asked[x.ID()] = tr.ID
			if with := x.With(); with != "" {
				patch["answeredWith"] = asked[with]
			}
			e.markWhole(patch)
			patch["hookOpen"] = false
		case over, err != nil && !tr.BoolProp("hookOpen") && !domain.UnfinishedStatus(tr.StringProp("status")):
			patch[domain.TextStateProp], patch["hookOpen"] = domain.TextScreen, false
		default:
			continue // it is still at work
		}
		_, _ = e.patchTurn(ctx, tr, patch)
	}
}

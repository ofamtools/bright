package dispatch

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// keepsTyping reports whether the program of a pane keeps what is typed while it works. That
// is a field of its harness.
func (d *Dispatcher) keepsTyping(ctx context.Context, pane mux.PaneInfo) bool {
	if pane.Harness == "" || pane.Shell == mux.ShellPrompt {
		return false
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: strings.ToLower(pane.Harness)})
	return err == nil && rec.BoolProp(domain.KeepsTyping)
}

// goesAtWork reports whether a message goes to an agent that works now. Only the waiting for the
// end of the work falls away. A question of the agent to the user holds it up as always.
func (c *Courier) goesAtWork(ctx context.Context, rec domain.Record, pane mux.PaneInfo) bool {
	return rec.BoolProp(domain.AlsoAtWork) && rec.BoolProp("submit") && pane.Status != "needs_input" &&
		!c.desk.Ready(pane.ID) && !c.desk.Asking(pane.ID) && c.d.keepsTyping(ctx, pane)
}

// blockedAtWork is blocked for a message that does not wait for the end of the work.
func (c *Courier) blockedAtWork(pane mux.PaneInfo) string {
	switch {
	case c.desk.BoxEmpty(pane.ID):
		return ""
	case pane.Box != mux.BoxUnsure:
		return "Unsent text is in that input box"
	}
	return "Mabuchii cannot tell if that input box is empty"
}

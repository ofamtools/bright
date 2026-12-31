package dispatch

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// draftAway is how long the user has to be out of the app before a draft of theirs is moved
// out of the way. An open app reports them for two minutes after the last key, so this is ten
// minutes after it.
const draftAway = 8 * time.Minute

// loadDrafts finds the drafts that an earlier courier took out.
func (c *Courier) loadDrafts(ctx context.Context) {
	if c.drafts != nil {
		return
	}
	panes, err := c.store.List(ctx, domain.Query{Kind: "pane"})
	if err != nil {
		return
	}
	c.drafts = map[string]string{}
	for _, pane := range panes {
		if text := pane.StringProp(domain.SavedDraft); text != "" {
			c.drafts[pane.ID] = text
		}
	}
}

// makeRoom moves the user's unsent text out of an input box, if they are away. The text is
// saved before a key is pressed, so it cannot get lost. A second draft would replace the
// first one, so it stays in the box.
func (c *Courier) makeRoom(ctx context.Context, paneID string) bool {
	if c.drafts == nil || c.drafts[paneID] != "" || c.desk.AwayFor() < draftAway ||
		!c.d.store.SettingBool(ctx, domain.SetDraftAsideSetting, true) {
		return false
	}
	draft, exact := c.desk.Draft(paneID)
	if !exact {
		return false
	}
	ref := domain.Ref{Kind: "pane", ID: paneID}
	if _, err := c.store.Patch(store.Automatic(ctx), ref, map[string]any{domain.SavedDraft: draft}); err != nil {
		return false
	}
	c.drafts[paneID] = draft
	if c.desk.ClearDraft(paneID, draft) {
		return true
	}
	if still, exact := c.desk.Draft(paneID); exact && still == draft {
		c.forgetDraft(ctx, paneID) // no key was pressed
	}
	return false
}

// putDraftsBack returns each draft once no message needs the box, or as soon as the user is
// back in that pane.
func (c *Courier) putDraftsBack(ctx context.Context, needed map[string]bool, now time.Time) {
	for paneID, draft := range c.drafts {
		if now.Before(c.next[paneID]) || !c.desk.Attended(paneID) && (needed[paneID] || !c.desk.Ready(paneID)) {
			continue
		}
		if c.desk.PutDraft(paneID, draft) {
			c.forgetDraft(ctx, paneID)
		}
	}
}

func (c *Courier) forgetDraft(ctx context.Context, paneID string) {
	if _, err := c.store.Patch(store.Automatic(ctx), domain.Ref{Kind: "pane", ID: paneID}, map[string]any{domain.SavedDraft: nil}); err == nil {
		delete(c.drafts, paneID)
	}
}

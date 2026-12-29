package app

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
)

// messageChecks is what the checker of messages between agents found, for the user.
type messageChecks struct {
	held, flagged map[string]string // the reason, by message
	sent          []domain.Record   // flagged, already sent and not dealt with, the oldest first
}

func (c messageChecks) heldFor() map[string]string    { return c.held }
func (c messageChecks) flaggedFor() map[string]string { return c.flagged }
func (c messageChecks) isHeld(id string) bool         { return c.held[id] != "" }
func (c messageChecks) count() int                    { return len(c.sent) }

// nextPane is the pane of the oldest flagged message, or empty.
func (c messageChecks) nextPane() string {
	if len(c.sent) == 0 {
		return ""
	}
	return c.sent[0].StringProp("paneId")
}

func (c messageChecks) sentTo(paneID string) []domain.Record {
	var out []domain.Record
	for _, rec := range c.sent {
		if rec.StringProp("paneId") == paneID {
			out = append(out, rec)
		}
	}
	return out
}

func newMessageChecks() messageChecks {
	return messageChecks{held: map[string]string{}, flagged: map[string]string{}}
}

func (c *messageChecks) hold(id, why string) { c.held[id] = why }
func (c *messageChecks) flag(rec domain.Record, why string) {
	c.flagged[rec.ID] = why
	if rec.StringProp("state") == domain.MessageSent {
		c.sent = append(c.sent, rec)
	}
}

func (l *library) loadMessageChecks(open []domain.Record) messageChecks {
	out := newMessageChecks()
	found, err := l.store.OpenChecks(context.Background())
	if err != nil {
		return out
	}
	isOpen := map[string]bool{}
	for _, rec := range open {
		isOpen[rec.ID] = true
	}
	for _, c := range found {
		if c.Held {
			if isOpen[c.MessageID] {
				out.hold(c.MessageID, c.Reason)
			}
			continue
		}
		if rec, err := l.store.Get(context.Background(), domain.Ref{Kind: "message", ID: c.MessageID}); err == nil {
			out.flag(rec, c.Reason)
		}
	}
	return out
}

// messagesToReview are the messages that wait for a pane, and then the flagged ones it got.
func (m *mail) messagesToReview(paneID string) []domain.Record {
	waiting := m.paneMessages(paneID)
	return append(waiting[:len(waiting):len(waiting)], m.queue.found().sentTo(paneID)...)
}

func (a *App) forgetFlag(id string) {
	if err := a.store.MarkCheckSeen(context.Background(), id); err != nil {
		a.ui.setStatus(err.Error(), true)
	}
	a.refreshCacheIfNeeded()
}

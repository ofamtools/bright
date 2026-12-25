package dispatch

import (
	"context"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

const (
	courierEvery = 250 * time.Millisecond
	// courierGap is the least time between two messages to one pane. It must be longer than a
	// tool needs to show that it began to work on the first one.
	courierGap = 2 * time.Second
)

// paneDesk is what the courier needs from the panes. Only the process that runs them knows it.
type paneDesk interface {
	deliverer
	Get(paneID string) (mux.PaneInfo, bool)
	Attended(paneID string) bool
	Ready(paneID string) bool
	BoxEmpty(paneID string) bool
}

// Courier sends the messages that may go, one at a time and in order.
type Courier struct {
	d     *Dispatcher
	store *store.Store
	desk  paneDesk
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once
	next  map[string]time.Time
}

// StartCourier runs next to the panes: in the daemon, or in an app that has its own panes.
func (d *Dispatcher) StartCourier(desk paneDesk) *Courier {
	c := d.newCourier(desk)
	go c.run()
	return c
}

func (d *Dispatcher) newCourier(desk paneDesk) *Courier {
	return &Courier{d: d, store: d.store, desk: desk, stop: make(chan struct{}), done: make(chan struct{}), next: map[string]time.Time{}}
}

// Stop returns after the message that is on its way.
func (c *Courier) Stop() {
	c.once.Do(func() { close(c.stop) })
	<-c.done
}

func (c *Courier) run() {
	defer close(c.done)
	tick := time.NewTicker(courierEvery)
	defer tick.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-tick.C:
			c.round(context.Background(), time.Now())
		}
	}
}

// round goes once over the open messages, the oldest first.
func (c *Courier) round(ctx context.Context, now time.Time) {
	open, err := c.store.OpenMessages(ctx)
	if err != nil || len(open) == 0 {
		return
	}
	held := map[string]bool{}
	for _, rec := range open {
		paneID := rec.StringProp("paneId")
		okay, has, err := c.store.MessageOkayFor(ctx, rec.ID)
		if err != nil {
			continue
		}
		if has && okay.Sent { // an undo, or a crash right after sending
			_, _ = c.store.Patch(ctx, rec.Ref(), map[string]any{"state": domain.MessageSent})
			continue
		}
		approved := rec.StringProp("state") == domain.MessageApproved
		info, here := c.desk.Get(paneID)
		if !here || !info.Alive {
			if approved && c.ended(ctx, paneID, here) {
				c.hold(ctx, rec, "The pane has ended")
			}
			continue
		}
		if approved && (!has || okay.Text != rec.StringProp("text")) {
			c.hold(ctx, rec, "Changed after the okay")
			continue
		}
		if now.Before(c.next[paneID]) {
			continue
		}
		if !approved {
			if held[paneID] || !c.mayGo(ctx, paneID) || !c.desk.Ready(paneID) || !c.desk.BoxEmpty(paneID) {
				continue
			}
			okay = store.MessageOkay{Text: rec.StringProp("text")}
			if c.store.OkayMessage(ctx, rec.ID, okay) != nil {
				continue
			}
			if !c.send(ctx, rec, okay) {
				_ = c.store.TakeBackOkay(ctx, rec.ID)
			}
			continue
		}
		// The user's own text does not wait behind an agent's text, only behind their own.
		lane := paneID
		if okay.Urgent {
			lane += " urgent"
		}
		if held[lane] {
			continue
		}
		if !okay.Force && !c.desk.BoxEmpty(paneID) || !okay.Urgent && !c.desk.Ready(paneID) || !c.send(ctx, rec, okay) {
			held[lane] = true
		}
	}
}

// ended is careful about a pane that is not here: another process can run it.
func (c *Courier) ended(ctx context.Context, paneID string, here bool) bool {
	return here || c.d.paneRecord(ctx, paneID).StringProp("runStatus") == "exited"
}

func (c *Courier) hold(ctx context.Context, rec domain.Record, why string) {
	if c.store.TakeBackOkay(ctx, rec.ID) == nil {
		_, _ = c.store.Patch(ctx, rec.Ref(), map[string]any{"state": domain.MessageWaiting, "approvedAt": "", "note": why})
	}
}

// mayGo reports whether the settings let a message go without an okay.
func (c *Courier) mayGo(ctx context.Context, paneID string) bool {
	switch c.d.queueMode(ctx, paneID) {
	case domain.QueueOff:
		return true
	case domain.QueueAway:
		if !c.desk.Attended(paneID) {
			return true
		}
	}
	return c.d.settingText(ctx, domain.LetMessagesSetting) == "true"
}

func (c *Courier) send(ctx context.Context, rec domain.Record, okay store.MessageOkay) bool {
	paneID := rec.StringProp("paneId")
	// The claim comes before the send: after a crash, a lost message beats a double one.
	if claimed, err := c.store.ClaimMessage(ctx, rec.ID, okay.Text); err != nil || !claimed {
		return false
	}
	sent, err := c.desk.Deliver(paneID, okay.Text, rec.BoolProp("submit"), okay.Force)
	if err != nil || !sent {
		_ = c.store.ReleaseMessage(ctx, rec.ID)
		return false
	}
	c.next[paneID] = time.Now().Add(courierGap)
	_ = c.d.messageSent(ctx, rec)
	return true
}

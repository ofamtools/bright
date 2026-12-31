package dispatch

import (
	"context"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

const (
	courierEvery = 250 * time.Millisecond
	// courierGap is the least time between two messages to one pane. It must be longer than a
	// tool needs to show that it began to work on the first one.
	courierGap = 2 * time.Second
	// leastSleep is less than any real sleep, and more than a correction of the clock.
	leastSleep = 10 * time.Second
)

// paneDesk is what the courier needs from the panes. Only the process that runs them knows it.
type paneDesk interface {
	deliverer
	Get(paneID string) (mux.PaneInfo, bool)
	Attended(paneID string) bool
	Ready(paneID string) bool
	BoxEmpty(paneID string) bool
	Asking(paneID string) bool
	AwayFor() time.Duration
	Draft(paneID string) (text string, exact bool)
	ClearDraft(paneID, want string) bool
	PutDraft(paneID, text string) bool
	DeliverAtWork(paneID, text string) (bool, error)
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
	// drafts are the unsent texts of the user that are out of their boxes now, by pane.
	drafts map[string]string
	check  *messageChecker
	topics *workers.TopicSorter
	sums   *workers.TurnSummarizer
	asks   *checkInKeeper
	mains  *mainFolderKeeper
	last   time.Time // the last tick
}

// StartCourier runs next to the panes: in the daemon, or in an app that has its own panes.
func (d *Dispatcher) StartCourier(desk paneDesk) *Courier {
	c := d.newCourier(desk)
	go c.run()
	return c
}

func (d *Dispatcher) newCourier(desk paneDesk) *Courier {
	return &Courier{d: d, store: d.store, desk: desk, stop: make(chan struct{}), done: make(chan struct{}), next: map[string]time.Time{}, check: newMessageChecker(d, d.store), topics: workers.NewTopicSorter(d.store), sums: workers.NewTurnSummarizer(d.store), asks: newCheckInKeeper(d, d.store, desk), mains: newMainFolderKeeper(d, d.store)}
}

// Stop returns after the message that is on its way.
func (c *Courier) Stop() {
	c.once.Do(func() { close(c.stop); c.check.stop() })
	<-c.done
	c.topics.Stop()
	c.sums.Stop()
	c.mains.stop()
}

func (c *Courier) run() {
	defer close(c.done)
	workers.StartHelpers(context.Background(), c.store, c.topics, c.sums)
	c.mains.start()
	tick := time.NewTicker(courierEvery)
	defer tick.Stop()
	tidy := time.NewTicker(workers.AITidyEach)
	defer tidy.Stop()
	_ = workers.TidyAICalls(context.Background(), c.store, time.Now())
	for {
		select {
		case <-c.stop:
			return
		case <-tidy.C:
			_ = workers.TidyAICalls(context.Background(), c.store, time.Now())
		case <-tick.C:
			now := time.Now()
			c.tick(context.Background(), now, now.Sub(c.last))
		}
	}
}

// tick is a round that first looks if the computer slept since the last one. awake is how long it ran
// since then: the clock in a time.Time that measures how long something takes stands still in a sleep,
// and the clock on the wall goes on. So a round that takes long, or a restart, is not a sleep.
func (c *Courier) tick(ctx context.Context, now time.Time, awake time.Duration) {
	if slept := now.Round(0).Sub(c.last.Round(0)) - awake; !c.last.IsZero() && slept >= leastSleep {
		c.asks.sleptUntil(now, slept)
	}
	c.last = now
	c.round(ctx, now)
}

// round goes once over the open messages, the oldest first.
func (c *Courier) round(ctx context.Context, now time.Time) {
	c.asks.round(ctx, now) // first, so that no question goes out for a step that has ended
	open, err := c.store.OpenMessages(ctx)
	if err != nil {
		return
	}
	c.loadDrafts(ctx)
	c.check.forget(open)
	limit := c.d.shellLimit(ctx)
	held, needed := map[string]bool{}, map[string]bool{}
	defer func() { c.putDraftsBack(ctx, needed, now) }()
	for _, listed := range open {
		// The work on earlier messages can take long, so the list can be old.
		rec, err := c.store.Get(ctx, listed.Ref())
		if state := rec.StringProp("state"); err != nil || state != domain.MessageWaiting && state != domain.MessageApproved {
			continue
		}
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
				c.hold(ctx, rec, domain.NotePaneEnded)
			}
			continue
		}
		if approved && (!has || !okayFits(okay, rec)) {
			if has {
				_ = c.store.TakeBackOkayFrom(ctx, rec.ID, okay.PaneID)
			}
			c.hold(ctx, rec, "Changed after the okay")
			continue
		}
		if rec = c.noteShell(ctx, rec, info); rec.StringProp("paneId") != paneID {
			continue // moved just now
		}
		if !okay.Force && domain.TooLateForShell(rec, limit, now) {
			if approved {
				c.hold(ctx, rec, domain.NoteTooLate)
			} else {
				c.explain(ctx, rec, domain.NoteTooLate)
			}
			continue
		}
		// What goes to an agent at work does not wait behind what waits for the end of the work.
		lane, atWork := paneID, c.goesAtWork(ctx, rec, info) && !okay.Force && !okay.Urgent
		if atWork {
			lane += " at work"
		}
		if !approved {
			may, why := c.mayGo(ctx, paneID)
			if !may && why == "" {
				continue // it waits for the user's okay
			}
			switch c.check.look(ctx, rec, now) {
			case holds: // only this one; what comes after it goes on
				continue
			case thinking:
				held[lane] = true
				continue
			}
			needed[paneID] = true
			if held[lane] { // the order stays
				c.explain(ctx, rec, "An earlier message goes first")
				continue
			}
			if now.Before(c.next[paneID]) {
				held[lane] = true
				continue
			}
			if may && atWork {
				why = c.blockedAtWork(info)
			} else if may {
				why = c.blocked(ctx, info, false)
			}
			if why != "" {
				held[lane] = true
				c.explain(ctx, rec, why)
				continue
			}
			if has && !okayFits(okay, rec) { // left over from before a change
				_ = c.store.TakeBackOkayFrom(ctx, rec.ID, okay.PaneID)
			}
			okay = store.MessageOkay{Text: rec.StringProp("text"), PaneID: paneID}
			if c.store.OkayIfNone(ctx, rec.ID, okay) != nil {
				continue
			}
			if !c.send(ctx, rec, okay, atWork) {
				held[lane] = true
				_ = c.store.TakeBackOkayFrom(ctx, rec.ID, paneID)
				if atWork {
					c.explain(ctx, rec, "Its input box is not there to type in")
				}
			}
			continue
		}
		needed[paneID] = true
		if now.Before(c.next[paneID]) {
			continue
		}
		// The user's own text does not wait behind an agent's text, only behind their own.
		if okay.Urgent {
			lane += " urgent"
		}
		why := ""
		switch {
		case okay.Force: // the user looked, so nothing holds it up
		case held[lane]:
			why = "An earlier message goes first"
		case atWork:
			why = c.blockedAtWork(info)
		default:
			why = c.blocked(ctx, info, okay.Urgent)
		}
		if why == "" && !c.send(ctx, rec, okay, atWork) {
			why = "Mabuchii could not type it in yet and tries again"
		}
		if why != "" {
			held[lane] = true
			c.explain(ctx, rec, why)
		}
	}
}

// blocked says why a pane cannot take a message now, or "" if it can. An urgent text waits only
// for an empty box.
func (c *Courier) blocked(ctx context.Context, pane mux.PaneInfo, urgent bool) string {
	ready := c.desk.Ready(pane.ID)
	switch {
	case !urgent && c.desk.Asking(pane.ID):
		return "That agent is asking the owner something"
	case !urgent && !ready:
		return domain.NoteAtWork
	case c.desk.BoxEmpty(pane.ID) || ready && c.makeRoom(ctx, pane.ID):
		return ""
	case pane.Box != mux.BoxUnsure:
		return "Unsent text is in that input box"
	case pane.Shell == mux.ShellPrompt:
		return "Mabuchii cannot tell if the line of that shell is empty"
	}
	return "Mabuchii cannot tell if that input box is empty"
}

// noteShell remembers that a message was for a plain shell, also after a program starts there.
func (c *Courier) noteShell(ctx context.Context, rec domain.Record, pane mux.PaneInfo) domain.Record {
	if pane.Shell != mux.ShellPrompt || rec.BoolProp("toShell") {
		return rec
	}
	if noted, err := c.store.Patch(ctx, rec.Ref(), map[string]any{"toShell": true}); err == nil {
		return noted
	}
	return rec
}

func (d *Dispatcher) shellLimit(ctx context.Context) time.Duration {
	return domain.ShellLimit(d.store.SettingString(ctx, domain.ShellLimitSetting, ""))
}

// explain tells the sender and the user what a message waits for.
func (c *Courier) explain(ctx context.Context, rec domain.Record, why string) {
	if rec.StringProp("note") != why {
		_, _ = c.store.Patch(ctx, rec.Ref(), map[string]any{"note": why})
	}
}

// ended is careful about a pane that is not here: another process can run it.
func (c *Courier) ended(ctx context.Context, paneID string, here bool) bool {
	return here || c.d.paneClosed(ctx, paneID)
}

func (c *Courier) hold(ctx context.Context, rec domain.Record, why string) {
	paneID := rec.StringProp("paneId")
	if now, err := c.store.Get(ctx, rec.Ref()); err != nil || now.StringProp("paneId") != paneID {
		return // the reason was about the old pane
	}
	if c.store.TakeBackOkayFrom(ctx, rec.ID, paneID) == nil {
		_, _ = c.store.Patch(ctx, rec.Ref(), map[string]any{"state": domain.MessageWaiting, "approvedAt": "", "note": why})
	}
}

// okayFits is false if the text or the pane changed after the okay.
func okayFits(okay store.MessageOkay, rec domain.Record) bool {
	return okay.Text == rec.StringProp("text") && (okay.PaneID == "" || okay.PaneID == rec.StringProp("paneId"))
}

// mayGo reports whether a message goes without an okay. If it does, but not now, why says so.
func (c *Courier) mayGo(ctx context.Context, paneID string) (may bool, why string) {
	switch {
	case c.d.asksOwner(ctx, paneID):
		return false, ""
	case c.d.queueMode(ctx, paneID) == domain.QueueAway && c.desk.Attended(paneID) && !c.d.store.SettingBool(ctx, domain.LetMessagesSetting, false):
		return false, "The owner is typing in that pane"
	}
	return true, ""
}

func (c *Courier) send(ctx context.Context, rec domain.Record, okay store.MessageOkay, atWork bool) bool {
	paneID := rec.StringProp("paneId")
	// The claim comes before the send: after a crash, a lost message beats a double one.
	if claimed, err := c.store.ClaimMessage(ctx, rec.ID, okay.Text, paneID); err != nil || !claimed {
		return false
	}
	var sent bool
	var err error
	if atWork {
		sent, err = c.desk.DeliverAtWork(paneID, okay.Text)
	} else {
		sent, err = c.desk.Deliver(paneID, okay.Text, rec.BoolProp("submit"), okay.Force)
	}
	if err != nil || !sent {
		_ = c.store.ReleaseMessage(ctx, rec.ID)
		return false
	}
	c.next[paneID] = time.Now().Add(courierGap)
	if atWork {
		_, _ = c.store.Patch(ctx, rec.Ref(), map[string]any{domain.SentAtWork: true})
	}
	_ = c.d.messageSent(ctx, rec)
	return true
}

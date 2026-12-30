package tasks

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	activeViewIndex       = 1 // Active in workViews
	defaultActiveDoneMins = 30
	settingActiveStrict   = "ui.tasks_active_in_progress_only"
	settingActiveDoneMins = "ui.tasks_active_done_minutes"
	statusInProgress      = "in_progress"
)

// activeView decides which tasks the Active view shows: tasks in progress, tasks finished a
// short while ago, and the task that has the focus.
type activeView struct {
	heldID  string               // the focused task, shown whatever its status
	created map[string]bool      // tasks created while in Active view, kept visible across Enter/navigation
	asOf    time.Time            // when the page last read the clock
	seen    map[string]time.Time // done tasks: when the focus last left them
	wake    time.Time            // when the next done task leaves
}

// activeStrict is false when the owner chose the old rule: every task that is not done.
func activeStrict(s page.Snapshot) bool { return s.Flag(settingActiveStrict, true) }

// activeDoneWindow is how long a done task stays in Active. Zero means it leaves at once.
func activeDoneWindow(s page.Snapshot) time.Duration {
	mins := defaultActiveDoneMins
	if raw := settingText(s, settingActiveDoneMins); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			mins = max(0, n)
		}
	}
	return time.Duration(mins) * time.Minute
}

// taskCompletedAt is when a task was finished, if its record says so.
func taskCompletedAt(t domain.Record) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, t.StringProp("completedAt"))
	return at, err == nil
}

// picker answers, for one frame, whether Active shows a task. Time is the last time the
// page looked (see look), so rows leave only when the page settles, never under a key.
func (v *activeView) picker(s page.Snapshot) func(domain.Record) bool {
	if !activeStrict(s) {
		return func(t domain.Record) bool { return !isTaskTerminal(t, s) }
	}
	window := activeDoneWindow(s)
	asOf := v.asOf
	if asOf.IsZero() {
		asOf = s.Now()
	}
	return func(t domain.Record) bool {
		if t.ID == v.heldID && t.ID != "" {
			return true
		}
		terminal := isTaskTerminal(t, s)
		if v.created[t.ID] && !terminal {
			return true
		}
		if terminal {
			until, ok := v.leavesAt(t, window)
			return ok && asOf.Before(until)
		}
		return t.StringProp("status") == statusInProgress
	}
}

// leavesAt is when a done task leaves Active: window after the later of when it was finished
// and when the focus last left it. A done task with neither time never counts as recent.
func (v *activeView) leavesAt(t domain.Record, window time.Duration) (time.Time, bool) {
	from, ok := taskCompletedAt(t)
	if seen, has := v.seen[t.ID]; has && seen.After(from) {
		from, ok = seen, true
	}
	return from.Add(window), ok
}

// look notes the time and the task under the cursor. Focus keeps a task that Active already
// shows, and any task while Active is the view on screen (watching). When the focus leaves a
// done task, its time in Active starts again.
func (v *activeView) look(focus domain.Record, watching bool, tasks []domain.Record, s page.Snapshot) {
	if !activeStrict(s) {
		*v = activeView{}
		return
	}
	if v.heldID != "" && v.heldID != focus.ID {
		for _, t := range tasks {
			if t.ID == v.heldID && isTaskTerminal(t, s) {
				if v.seen == nil {
					v.seen = map[string]time.Time{}
				}
				v.seen[t.ID] = s.Now()
			}
		}
		v.heldID = ""
	}
	if !watching {
		v.created = nil
	} else if len(v.created) > 0 {
		present := make(map[string]bool, len(tasks))
		for _, t := range tasks {
			if !isTaskTerminal(t, s) {
				present[t.ID] = true
			}
		}
		for id := range v.created {
			if !present[id] {
				delete(v.created, id)
			}
		}
	}
	v.age(tasks, s)
	if focus.ID != "" && (watching || v.picker(s)(focus)) {
		v.heldID = focus.ID
	}
}

// age moves the clock without touching the focus: done tasks whose time is up leave, and
// wake becomes the time the next one will.
func (v *activeView) age(tasks []domain.Record, s page.Snapshot) {
	if !activeStrict(s) {
		*v = activeView{}
		return
	}
	now, window := s.Now(), activeDoneWindow(s)
	v.asOf, v.wake = now, time.Time{}
	recent := map[string]bool{}
	for _, t := range tasks {
		if !isTaskTerminal(t, s) {
			continue
		}
		until, ok := v.leavesAt(t, window)
		if !ok || !now.Before(until) {
			continue
		}
		recent[t.ID] = true
		if v.wake.IsZero() || until.Before(v.wake) {
			v.wake = until
		}
	}
	for id := range v.seen {
		if !recent[id] {
			delete(v.seen, id)
		}
	}
}

// hold keeps a task in Active from now until the focus leaves it (and keeps newly created
// tasks visible across Enter/commit_and_new while staying on Active).
func (v *activeView) hold(id string) {
	v.heldID = id
	if id != "" {
		if v.created == nil {
			v.created = map[string]bool{}
		}
		v.created[id] = true
	}
}

// wakeAt is when Active next changes by time alone, or zero when it will not.
func (v *activeView) wakeAt() time.Time { return v.wake }

// followActive tells the Active view the time and what has the focus, and keeps the cursor
// on that task when other rows leave the view. Under the Tasks modal only the clock moves.
func (p *Page) followActive(covered bool, s page.Snapshot) {
	watching := p.view == activeViewIndex
	var focus domain.Record
	if !covered {
		if vis := p.visible(s); len(vis) > 0 {
			focus = vis[p.at(len(vis))]
		}
	}
	key := activeStamp{data: p.index.stamp(s), focus: focus.ID, covered: covered, watching: watching, strict: activeStrict(s), window: activeDoneWindow(s), scope: s.Flag("ui.scope_enabled", true)}
	// Between wakeups the same focus, scope and data yield the same membership.
	if wake := p.active.wakeAt(); p.activeRevision != 0 && p.activeKey == key && (wake.IsZero() || s.Now().Before(wake)) {
		return
	}
	p.activeRevision++
	p.activeKey = key
	scoped := filterTasksByScope(allTasks(s), s, "", nil)
	if covered {
		p.active.age(scoped, s)
		return
	}
	p.active.look(focus, watching, scoped, s)
	if watching && focus.ID != "" {
		p.b.selectByID(p.visible(s), focus.ID)
	}
}

// holdCreated keeps a task made in the Active view on screen while it is being written.
func (p *Page) holdCreated(rec domain.Record) {
	if !p.modal && p.view == activeViewIndex {
		p.active.hold(rec.ID)
		p.activeRevision++
		p.activeKey = activeStamp{}
	}
}

// WakeAt is when the page changes with no key pressed: the shell redraws it then.
func (p *Page) WakeAt() time.Time {
	a, g := p.active.wakeAt(), p.gradient.wakeAt()
	switch {
	case a.IsZero():
		return g
	case g.IsZero():
		return a
	case g.Before(a):
		return g
	default:
		return a
	}
}

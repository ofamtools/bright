package app

import (
	"context"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// runTime is how long the colour runs after an agent asked: along the border of its pane,
	// and over the row of Decisions. Both go by the time of the decision, so they move together.
	runTime = 5 * time.Second
	// runTurns is how often it goes around. A whole number: it ends where it stands still.
	runTurns = 3
	// runGap between two frames of it makes at most 15 in a second.
	runGap = 66 * time.Millisecond
	// lookTime after a key or click, the owner looks at what is on the screen. What comes in
	// later, while nobody touches the window, stays new until the next one.
	lookTime = time.Second
)

// decisionNews is what the window knows of the decisions that the owner has not seen.
type decisionNews struct {
	loaded bool
	epoch  int64
	count  int
	first  domain.Record
	panes  map[string]time.Time // which panes asked, and when they did last
	last   time.Time            // when the newest open decision came, seen or not

	page  pageID
	came  time.Time // to that page
	row   bool      // the row of Decisions is in this frame
	until time.Time // something on the screen moves until then
	drawn time.Time
}

func (n *decisionNews) stale(epoch int64) bool { return !n.loaded || n.epoch != epoch }
func (n *decisionNews) invalidate()            { n.loaded = false }

func (n *decisionNews) load(epoch int64) {
	n.loaded, n.epoch, n.count, n.first, n.last = true, epoch, 0, domain.Record{}, time.Time{}
	n.panes = map[string]time.Time{}
}

func (n *decisionNews) add(rec domain.Record) {
	if rec.CreatedAt.After(n.last) {
		n.last = rec.CreatedAt
	}
	if !domain.IsNewDecision(rec) {
		return
	}
	n.count++
	if n.first.ID == "" || rec.CreatedAt.Before(n.first.CreatedAt) {
		n.first = rec
	}
	if pane := rec.StringProp("paneId"); pane != "" && rec.CreatedAt.After(n.panes[pane]) {
		n.panes[pane] = rec.CreatedAt
	}
}

func (n *decisionNews) many() int                     { return n.count }
func (n *decisionNews) oldest() (domain.Record, bool) { return n.first, n.count > 0 }
func (n *decisionNews) askedAt(pane string) (time.Time, bool) {
	at, ok := n.panes[pane]
	return at, ok
}
func (n *decisionNews) lastAt() time.Time { return n.last }
func (n *decisionNews) showRow()          { n.row = true }
func (n *decisionNews) rowShown() bool    { return n.row }

// visit begins a frame, and notes which page the owner is on. A preview is no visit.
func (n *decisionNews) visit(id pageID, preview bool, now time.Time) {
	n.row = false
	if !preview && n.page != id {
		n.page, n.came = id, now
	}
}

func (n *decisionNews) cameAt() time.Time { return n.came }

// frame notes that a frame was drawn, and until when something in it moves.
func (n *decisionNews) frame(until, now time.Time) { n.until, n.drawn = until, now }

// due reports whether what moves needs another frame. The last one is the still picture.
func (n *decisionNews) due(now time.Time) bool {
	return !n.until.IsZero() && now.Sub(n.drawn) >= runGap
}

func (a *App) newDecisions() *decisionNews {
	if epoch := a.ui.cacheEpoch() + int64(a.async.FailedSeen()); a.decisions.stale(epoch) {
		a.decisions.load(epoch)
		for _, kind := range []string{"decision", "question"} {
			for rec := range a.lib.cachedRecords(kind) {
				rec = a.async.Overlay(rec)
				if domain.NeedsAnswer(rec) {
					a.decisions.add(rec)
				}
			}
		}
	}
	return a.decisions
}

// newDecisionColor is the colour of the signs, and the end of the gradients.
func newDecisionColor(pal render.Palette) vt.Color { return pal.SemanticColor("magenta") }

func (u *uiState) decisionBorder() string {
	return u.settingValue(domain.DecisionBorderSetting, domain.BorderGradient)
}

// decisionEdge is the border of a pane while its agent has a decision that is new.
func (a *App) decisionEdge(paneID string, now time.Time) render.Edge {
	at, asked := a.newDecisions().askedAt(paneID)
	if !asked || a.ui.decisionBorder() == domain.BorderOff {
		return render.Edge{}
	}
	pal := a.ui.currentPalette()
	to, turn := newDecisionColor(pal), 0.0
	from := to
	if start, ok := domain.GradientStart(a.ui.decisionBorder()); ok {
		from, turn = pal.SemanticColor(start), a.ui.runAt(at, now)
	}
	return render.NewEdge(from, to, a.mail.queueBg(paneID, pal), turn)
}

// runDecisionRow lets the colour run over the row or tab of Decisions after one came in. While
// the keys are in the list, the row under them keeps its background and only the text changes.
func (a *App) runDecisionRow(r render.Rect, keys bool, pal render.Palette) {
	a.decisions.showRow()
	turn := a.ui.runAt(a.newDecisions().lastAt(), time.Now())
	if turn == 0 {
		return
	}
	start, ok := domain.GradientStart(a.ui.decisionBorder())
	if !ok {
		start, _ = domain.GradientStart(domain.BorderGradient)
	}
	from, to := pal.SemanticColor(start), newDecisionColor(pal)
	if keys {
		a.screen.FillEdge(render.Rect{X: r.X + 1, Y: r.Y, W: r.W - 1, H: 1}, render.NewEdge(from, to, pal.FocusBg, turn))
		return
	}
	a.screen.FillEdge(r, render.NewEdge(from, to, pal.Surface, turn), pal.Bg, pal.Text)
}

// runAt is zero when nothing moves for what was asked at that time.
func (u *uiState) runAt(asked, now time.Time) float64 {
	if !u.settingBool(domain.DecisionMovementSetting, true) {
		return 0
	}
	return runAt(now.Sub(asked))
}

// runAt is how far the colour has gone, fast at first and then slower until it stands.
func runAt(age time.Duration) float64 {
	if age < 0 || age >= runTime {
		return 0
	}
	left := 1 - float64(age)/float64(runTime)
	return runTurns * (1 - left*left)
}

// borderRuns is until when the border of a pane moves, or zero when it stands still.
func (a *App) borderRuns(paneID string, now time.Time) time.Time {
	at, asked := a.newDecisions().askedAt(paneID)
	_, gradient := domain.GradientStart(a.ui.decisionBorder())
	if !asked || !gradient || a.ui.runAt(at, now) == 0 {
		return time.Time{}
	}
	return at.Add(runTime)
}

// settleDecisionNews runs after each frame, with what was on the screen in it: new decisions
// that the owner looked at are not new any more, and what moves gets its next frame.
func (a *App) settleDecisionNews(now time.Time) {
	var until time.Time
	if last := a.newDecisions().lastAt(); a.decisions.rowShown() && a.ui.runAt(last, now) != 0 {
		until = last.Add(runTime)
	}
	if a.newDecisions().many() > 0 {
		for _, rec := range a.recordsInSight() {
			if end := a.borderRuns(rec.ID, now); end.After(until) {
				until = end
			}
			if domain.IsNewDecision(rec) && !a.ui.hasOverlay() && !a.navPreviewing() && a.queue.keyedWithin(now, lookTime) {
				a.sawDecision(rec)
			}
		}
	}
	a.decisions.frame(until, now)
}

func (a *App) recordsInSight() []domain.Record {
	p, ok := a.hosted.page(a.ui.currentPage())
	if !ok {
		return nil
	}
	if in, ok := p.(page.InSight); ok {
		return in.InSight(newPageSnapshot(a))
	}
	return nil
}

// sawDecision records seenAt optimistically and writes to SQLite off the UI thread.
func (a *App) sawDecision(rec domain.Record) {
	if !a.queue.byUser() || !domain.IsNewDecision(rec) || a.store == nil {
		return
	}
	seenAt := time.Now()
	if came := a.decisions.cameAt(); !came.IsZero() && !seenAt.After(came) {
		seenAt = came.Add(time.Nanosecond)
	}
	st := a.store
	if a.async.MarkSeen(rec.Ref(), seenAt, func(ref domain.Ref, at time.Time) error {
		return st.NoteOn(context.Background(), ref, domain.DecisionSeen(at))
	}, a.markDirty) {
		a.decisions.invalidate()
		a.markDirty()
	}
}

// decisionBadge is the sign in the top row: loud while a decision is new, and quiet after that.
func (a *App) decisionBadge(pal render.Palette) (topBadge, bool) {
	open := a.lib.openAgentQuestionCount()
	b := topBadge{label: fmt.Sprintf("? %dQ", open), id: "questions", fg: pal.Bg, bg: pal.Amber}
	if n := a.newDecisions().many(); n > 0 {
		b.bg = newDecisionColor(pal)
		b.label, b.short = fmt.Sprintf("◆ %d new decisions", n), fmt.Sprintf("◆ %d", n)
		if n == 1 {
			b.label = "◆ 1 new decision"
		}
		if a.ui.settingValue(domain.DecisionTopRowSetting, domain.TopRowWords) == domain.TopRowBadge {
			b.label = b.short
		}
	}
	return b, open > 0
}

// openNewDecisions opens Decisions, on the first new one if there is any.
func (a *App) openNewDecisions() {
	if rec, ok := a.newDecisions().oldest(); ok {
		a.openHostedPage(pageQuestions, page.Reveal{Record: rec})
		return
	}
	a.switchPage(pageQuestions)
}

// CameAt is when the owner came to the page that is shown.
func (d pageSnapshot) CameAt() time.Time { return d.app.cameToPage() }

func (a *App) cameToPage() time.Time { return a.decisions.cameAt() }

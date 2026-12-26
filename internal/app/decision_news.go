package app

import (
	"context"
	"fmt"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	// runTime is how long the colour runs along the border of a pane after its agent asked.
	runTime = 3 * time.Second
	// runTurns is how often it goes around. A whole number: it ends where it stands still.
	runTurns = 2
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

	page  pageID
	came  time.Time // to that page
	until time.Time // a border on the screen moves until then
	drawn time.Time
}

func (n *decisionNews) stale(epoch int64) bool { return !n.loaded || n.epoch != epoch }

func (n *decisionNews) load(epoch int64) {
	n.loaded, n.epoch, n.count, n.first, n.panes = true, epoch, 0, domain.Record{}, map[string]time.Time{}
}

func (n *decisionNews) add(rec domain.Record) {
	n.count++
	if n.first.ID == "" || rec.CreatedAt.Before(n.first.CreatedAt) {
		n.first = rec
	}
	if pane := rec.StringProp("paneId"); pane != "" && rec.CreatedAt.After(n.panes[pane]) {
		n.panes[pane] = rec.CreatedAt
	}
}

func (n *decisionNews) many() int { return n.count }

// oldest is the one to look at first.
func (n *decisionNews) oldest() (domain.Record, bool) { return n.first, n.count > 0 }

func (n *decisionNews) askedAt(pane string) (time.Time, bool) {
	at, ok := n.panes[pane]
	return at, ok
}

// visit notes which page the owner is on.
func (n *decisionNews) visit(id pageID, now time.Time) {
	if n.page != id {
		n.page, n.came = id, now
	}
}

func (n *decisionNews) cameAt() time.Time { return n.came }

// frame notes that a frame was drawn, and until when a border in it moves.
func (n *decisionNews) frame(until, now time.Time) { n.until, n.drawn = until, now }

// due reports whether a moving border needs another frame. The last one is the still picture.
func (n *decisionNews) due(now time.Time) bool {
	return !n.until.IsZero() && now.Sub(n.drawn) >= runGap
}

func (a *App) newDecisions() *decisionNews {
	if epoch := a.ui.cacheEpoch(); a.decisions.stale(epoch) {
		a.decisions.load(epoch)
		for _, kind := range []string{"decision", "question"} {
			for rec := range a.cachedRecords(kind) {
				if domain.IsNewDecision(rec) {
					a.decisions.add(rec)
				}
			}
		}
	}
	return a.decisions
}

// newDecisionColor is the colour of the signs, and the end of the gradients.
func newDecisionColor(pal render.Palette) vt.Color { return pal.SemanticColor("magenta") }

func (a *App) decisionBorder() string {
	return a.ui.settingValue(domain.DecisionBorderSetting, domain.BorderGradient)
}

// decisionEdge is the border of a pane while its agent has a decision that is new.
func (a *App) decisionEdge(paneID string, now time.Time) render.Edge {
	at, asked := a.newDecisions().askedAt(paneID)
	if !asked || a.decisionBorder() == domain.BorderOff {
		return render.Edge{}
	}
	pal := a.ui.currentPalette()
	to, turn := newDecisionColor(pal), 0.0
	from := to
	if start, ok := domain.GradientStart(a.decisionBorder()); ok {
		from = pal.SemanticColor(start)
		if a.settingBool(domain.DecisionMovementSetting, true) {
			turn = runAt(now.Sub(at))
		}
	}
	return render.NewEdge(from, to, a.queueBg(paneID, pal), turn)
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
	_, gradient := domain.GradientStart(a.decisionBorder())
	if !asked || !gradient || runAt(now.Sub(at)) == 0 || !a.settingBool(domain.DecisionMovementSetting, true) {
		return time.Time{}
	}
	return at.Add(runTime)
}

// settleDecisionNews runs after each frame, with what was on the screen in it: new decisions
// that the owner looked at are not new any more, and a border that moves gets its next frame.
func (a *App) settleDecisionNews(now time.Time) {
	var until time.Time
	if a.newDecisions().many() > 0 {
		for _, rec := range a.recordsInSight() {
			if end := a.borderRuns(rec.ID, now); end.After(until) {
				until = end
			}
			if domain.IsNewDecision(rec) && !a.ui.hasOverlay() && a.queue.keyedWithin(now, lookTime) {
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

// sawDecision keeps, for all windows, that the owner had a decision on the screen.
func (a *App) sawDecision(rec domain.Record) {
	if !a.queue.byUser() || !domain.IsNewDecision(rec) {
		return
	}
	if err := a.store.NoteOn(context.Background(), rec.Ref(), domain.DecisionSeen(time.Now())); err != nil {
		a.setStatus(err.Error(), true)
		return
	}
	a.markDirty()
}

// decisionBadge is the sign in the top row: loud while a decision is new, and quiet after that.
func (a *App) decisionBadge(pal render.Palette) (topBadge, bool) {
	open := a.openAgentQuestionCount()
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

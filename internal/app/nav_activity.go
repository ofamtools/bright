package app

import (
	"cmp"
	"io"
	"math"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// navAnimLoop is the full cycle duration for the traveling shimmer across active nav links.
	navAnimLoop = 2200 * time.Millisecond
	// navAnimGap is the cadence between in-place nav animation repaints (10 Hz, matching brandGap).
	navAnimGap = 100 * time.Millisecond

	// Status gutter glyphs — deliberately distinct from focus (▌), star (★), and unread dot (●).
	navGutterWaitingGlyph = "◐"
	navGutterDoneGlyph    = "✓"
)

type navAnimSlot struct {
	rect     render.Rect
	cells    []vt.Cell
	bg       vt.Color
	baseFG   vt.Color
	baseAttr vt.Attr
	open     bool
	phaseOff float64
}

func (s *navAnimSlot) init(scr *render.Screen, r render.Rect, bg, baseFG vt.Color, baseAttr vt.Attr, open bool, phaseOff float64) {
	s.rect = r
	s.bg = bg
	s.baseFG = baseFG
	s.baseAttr = baseAttr
	s.open = open
	s.phaseOff = phaseOff
	s.capture(scr)
}

func (s *navAnimSlot) capture(scr *render.Screen) {
	s.cells = s.cells[:0]
	for i := range s.rect.W {
		s.cells = append(s.cells, scr.CellAt(s.rect.X+i, s.rect.Y))
	}
}

func (s *navAnimSlot) bare(scr *render.Screen) bool {
	if len(s.cells) != s.rect.W {
		return false
	}
	for i, c := range s.cells {
		if scr.CellAt(s.rect.X+i, s.rect.Y) != c {
			return false
		}
	}
	return true
}

func (s *navAnimSlot) repaint(scr *render.Screen, pal render.Palette, now time.Time) bool {
	if !s.bare(scr) {
		return false
	}
	paintNavShimmer(scr, s.rect, s.bg, s.baseFG, s.baseAttr, s.open, s.phaseOff, pal, now)
	s.capture(scr)
	return true
}

// navActivity tracks active nav link rects painted in the current frame so the
// event loop can animate them in-place at 10 Hz without full-frame redraws, and
// stays completely idle when no nav items are active.
type navActivity struct {
	slots []navAnimSlot
	at    time.Time
}

func (n *navActivity) begin() {
	n.slots = n.slots[:0]
}

func (n *navActivity) record(scr *render.Screen, r render.Rect, bg, baseFG vt.Color, baseAttr vt.Attr, open bool, phaseOff float64, now time.Time) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	var slot navAnimSlot
	slot.init(scr, r, bg, baseFG, baseAttr, open, phaseOff)
	n.slots = append(n.slots, slot)
	n.at = now
}

func (n *navActivity) active() bool { return len(n.slots) > 0 }

func (n *navActivity) due(now time.Time) bool {
	return len(n.slots) > 0 && now.Sub(n.at) >= navAnimGap
}

func (n *navActivity) paint(scr *render.Screen, pal render.Palette, now time.Time) bool {
	if len(n.slots) == 0 {
		return false
	}
	painted := false
	for i := range n.slots {
		if n.slots[i].repaint(scr, pal, now) {
			painted = true
		}
	}
	if painted {
		n.at = now
	}
	return painted
}

// navShimmerPhase returns a value in [0, 1) advancing smoothly with now.
func navShimmerPhase(now time.Time, phaseOff float64) float64 {
	period := float64(navAnimLoop.Milliseconds())
	ms := float64(now.UnixMilli() % navAnimLoop.Milliseconds())
	if ms < 0 {
		ms += period
	}
	p := ms/period + phaseOff
	p -= math.Floor(p)
	return p
}

// paintNavShimmer applies a smooth cyan/sky/bright traveling shimmer wave across
// non-space glyphs inside r without modifying cell backgrounds or using pal.Focus.
func paintNavShimmer(scr *render.Screen, r render.Rect, bg, baseFG vt.Color, baseAttr vt.Attr, open bool, phaseOff float64, pal render.Palette, now time.Time) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	phase := navShimmerPhase(now, phaseOff)
	span := float64(max(r.W, 1))
	for i := range r.W {
		c := scr.CellAt(r.X+i, r.Y)
		if c.Rune == 0 || c.Rune == ' ' {
			continue
		}
		pos := float64(i) / span
		d := math.Abs(pos - phase)
		if d > 0.5 {
			d = 1 - d
		}
		wave := 0.0
		if d < 0.38 {
			wave = 0.5 * (1 + math.Cos(math.Pi*(d/0.38)))
		}
		if open {
			// On an open (Accent-background) row, keep BG intact and pulse FG/bold legibly.
			pct := int(math.Round(wave * 42))
			c.FG = render.BlendColor(pal.Bg, pal.Sky, pct, pal.Bg)
			if wave >= 0.45 {
				c.Attrs = baseAttr | vt.AttrBold
			} else {
				c.Attrs = baseAttr &^ vt.AttrBold
			}
		} else {
			// Semantic cyan -> sky -> bright highlight shimmer (never pal.Focus).
			var fg vt.Color
			if wave < 0.5 {
				pct := int(math.Round(wave * 200))
				fg = render.BlendColor(pal.Cyan, pal.Sky, pct, pal.Cyan)
			} else {
				pct := int(math.Round((wave - 0.5) * 2 * 70))
				fg = render.BlendColor(pal.Sky, pal.Text, pct, pal.Sky)
			}
			c.FG = fg
			if wave >= 0.5 {
				c.Attrs = baseAttr | vt.AttrBold
			} else {
				c.Attrs = baseAttr
			}
		}
		scr.SetCell(r.X+i, r.Y, c)
	}
}

// dressNavActivity paints the active shimmer on r and registers it for 10 Hz in-place ticking.
func (a *App) dressNavActivity(r render.Rect, bg, baseFG vt.Color, baseAttr vt.Attr, open bool, phaseOff float64, pal render.Palette, now time.Time) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	paintNavShimmer(a.screen, r, bg, baseFG, baseAttr, open, phaseOff, pal, now)
	a.navAnim.record(a.screen, r, bg, baseFG, baseAttr, open, phaseOff, now)
}

// tickNavActivity advances active nav link animations in-place without drawing a full frame.
// Returns immediately with zero work when no nav items are active.
func (a *App) tickNavActivity(w io.Writer, now time.Time) {
	if !a.navAnim.due(now) {
		return
	}
	if !a.navAnim.paint(a.screen, a.ui.currentPalette(), now) {
		return
	}
	_, _, _ = a.screen.Flush(w)
}

// navStatusGutter chooses the status gutter glyph and semantic color (never pal.Focus):
//   - waiting > 0             -> amber waiting indicator (shown even while active animates)
//   - done > 0 && active == 0 -> emerald done indicator
//   - otherwise               -> empty (preserves blank aligned gutter space)
func navStatusGutter(active, waiting, done int, open bool, pal render.Palette) (string, vt.Color) {
	switch {
	case waiting > 0:
		fg := pal.Amber
		if open {
			fg = render.Readable(pal.Amber, pal.Accent)
		}
		return navGutterWaitingGlyph, fg
	case done > 0 && active == 0:
		fg := pal.Emerald
		if open {
			fg = render.Readable(pal.Emerald, pal.Accent)
		}
		return navGutterDoneGlyph, fg
	default:
		return "", pal.Muted
	}
}

// livePaneStatusCounts summarizes live mux pane statuses in memory for sideStamp invalidation.
func (a *App) livePaneStatusCounts() (active, waiting, done int) {
	if a.mux == nil {
		return 0, 0, 0
	}
	for _, p := range a.mux.List() {
		if p.Status == "exited" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(p.Status)) {
		case "running", "working":
			active++
		case "needs_input", "blocked", "waiting":
			waiting++
		case "idle", "done", "completed":
			done++
		}
	}
	return active, waiting, done
}

// computeNavStatuses derives per-page (Active, Waiting, Done) counts purely from
// cached in-memory records and mux state (zero SQLite queries, zero daemon RPCs).
func (a *App) computeNavStatuses(in domain.PageListInput) map[string]domain.NavStatus {
	statuses := make(map[string]domain.NavStatus, 12)

	// 1. Panes / Agents: active running panes, waiting needs_input/blocked/unread panes, done idle panes.
	unreadPanes := map[string]bool{}
	for _, tr := range a.ui.listOf(turnsKey) {
		if panenav.IsFinishedUnreadTurn(tr) {
			if pid := tr.StringProp("paneId"); pid != "" {
				unreadPanes[pid] = true
			}
		}
	}
	var paneSt domain.NavStatus
	if a.mux != nil {
		for _, p := range a.mux.List() {
			if p.Status == "exited" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(p.Status)) {
			case "running", "working":
				paneSt.Active++
			case "needs_input", "blocked", "waiting":
				paneSt.Waiting++
			case "idle", "done", "completed":
				if unreadPanes[p.ID] {
					paneSt.Waiting++
				} else {
					paneSt.Done++
				}
			}
		}
	} else {
		for _, rec := range a.ui.listOf("pane") {
			if rec.BoolProp("archived") {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(cmp.Or(rec.StringProp("runStatus"), rec.StringProp("status"))))
			switch st {
			case "running", "working":
				paneSt.Active++
			case "needs_input", "blocked", "waiting":
				paneSt.Waiting++
			case "idle", "done", "completed":
				if unreadPanes[rec.ID] || rec.BoolProp("unread") {
					paneSt.Waiting++
				} else {
					paneSt.Done++
				}
			}
		}
	}
	statuses["agents"] = paneSt
	statuses["by_pane"] = paneSt

	// 2. Pipelines / Runs.
	var runSt domain.NavStatus
	for _, rec := range a.ui.listOf("run") {
		if rec.BoolProp("archived") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("status"))) {
		case "running", "working", "queued", "active":
			runSt.Active++
		case "paused", "waiting", "needs_input", "failed", "blocked":
			runSt.Waiting++
		case "passed", "done", "completed":
			runSt.Done++
		}
	}
	runSt.Waiting = max(runSt.Waiting, in.Runs)
	statuses["pipelines"] = runSt

	// 3. Decisions / Questions.
	var askSt domain.NavStatus
	for _, kind := range []string{"decision", "question"} {
		for rec := range a.lib.cachedRecords(kind) {
			if rec.BoolProp("archived") {
				continue
			}
			if domain.NeedsAnswer(rec) {
				askSt.Waiting++
			} else if domain.AskKind(rec) == domain.AskDecision && strings.EqualFold(rec.StringProp("status"), "answered") {
				askSt.Done++
			}
		}
	}
	askSt.Waiting = max(askSt.Waiting, in.Asks)
	statuses["questions"] = askSt

	// 4. Queues & Work (coordination).
	var queueSt domain.NavStatus
	for rec := range a.lib.cachedRecords("queue_entry") {
		if rec.BoolProp("archived") {
			continue
		}
		switch rec.StringProp("state") {
		case domain.EntryTaken, domain.EntryGettingReady:
			queueSt.Active++
		case domain.EntryWaitsForYou, domain.EntryGivenBack, domain.EntryReady:
			queueSt.Waiting++
		case domain.EntryDone:
			queueSt.Done++
		}
	}
	statuses["queues"] = queueSt
	workSt := queueSt
	workSt.Waiting += in.Dirty
	statuses["coordination"] = workSt

	// 5. Releases.
	var relSt domain.NavStatus
	for rec := range a.lib.cachedRecords("release") {
		if rec.BoolProp("archived") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("state"))) {
		case domain.ReleaseAtWork, "running", "building":
			relSt.Active++
		case domain.ReleaseWaits, "failed", "needs_repair":
			relSt.Waiting++
		case domain.ReleaseOut:
			relSt.Done++
		}
	}
	statuses["releases"] = relSt

	// 6. Lanes.
	var laneSt domain.NavStatus
	for _, rec := range a.ui.cachedLanes() {
		if rec.BoolProp("archived") {
			continue
		}
		ls := domain.LaneStateOf(rec)
		switch {
		case ls.Running():
			laneSt.Active++
		case ls.Attention():
			laneSt.Waiting++
		case ls.WorkDone():
			laneSt.Done++
		}
	}
	statuses["lanes"] = laneSt

	// 7. Tasks.
	var taskSt domain.NavStatus
	for _, rec := range a.ui.listOf("task") {
		if rec.BoolProp("archived") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(rec.StringProp("status"))) {
		case "in_progress", "running", "working":
			taskSt.Active++
		case "blocked", "waiting", "needs_input":
			taskSt.Waiting++
		case "done", "completed":
			taskSt.Done++
		}
	}
	statuses["tasks"] = taskSt

	// 8. Checklists.
	var chkSt domain.NavStatus
	for _, rec := range a.ui.listOf("checklist_item") {
		if rec.BoolProp("archived") {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
		switch {
		case st == "in_progress" || st == "running" || st == "working":
			chkSt.Active++
		case st == "blocked" || st == "waiting":
			chkSt.Waiting++
		case st == "done" || st == "completed" || rec.BoolProp("checked"):
			chkSt.Done++
		}
	}
	statuses["checklists"] = chkSt

	// 9. PRs / Pull requests & Noise.
	var prSt domain.NavStatus
	for _, rec := range a.ui.cachedPulls() {
		if rec.BoolProp("archived") {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(rec.StringProp("status")))
		switch st {
		case "merged":
			prSt.Done++
		case "closed":
		default:
			if rec.BoolProp("mine") && rec.IntProp("checksPending") > 0 {
				prSt.Active++
			}
			if rec.StringProp("reviewDecision") == "approved" {
				prSt.Done++
			}
		}
	}
	prSt.Waiting = max(prSt.Waiting, in.Pulls)
	statuses["prs"] = prSt
	statuses[domain.NoisePage] = domain.NavStatus{Waiting: in.Wants}

	return statuses
}

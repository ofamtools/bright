package app

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/o-term/vt"
)

func (a *App) feedFacts() page.Facts {
	f, _ := a.factsOf(pageFeed)
	return f
}

func (a *App) modalFacts(kind overlayKind) (page.Facts, bool) {
	p, ok := a.hosted.modal(kind)
	if !ok {
		return page.Facts{}, false
	}
	return a.lib.storedFacts(p.Facts(newPageSnapshot(a))), true
}

func (a *App) tellModal(kind overlayKind, in page.Intent) bool {
	p, ok := a.hosted.modal(kind)
	if ok {
		a.do(p, in)
	}
	return ok
}

func (a *App) cardModalFacts() (page.Facts, bool) {
	if !a.ui.showsOverlay(overlayCard) {
		return page.Facts{}, false
	}
	return a.modalFacts(overlayCard)
}

func (a *App) cardModalZoomed() bool {
	f, ok := a.cardModalFacts()
	return ok && f.Extra["zoomed"] == "true"
}

func (a *App) cardModalLeader() bool {
	f, ok := a.cardModalFacts()
	return ok && f.Extra["leader"] == "true"
}

func (a *App) cardModalLeaderKey(kind overlayKind, name, mode string, guards map[string]string, p page.Page) bool {
	if kind != overlayCard || mode != "normal" {
		return false
	}
	leader := a.ui.muxLeader()
	if name == leader {
		a.tellOpenModal(page.Command{Name: "leader"})
		return true
	}
	if name == domain.DefaultMuxLeader && leader != domain.DefaultMuxLeader {
		if guards["leader"] == "true" {
			a.do(p, page.Command{Name: "clear_leader"})
		}
		return true
	}
	return false
}

func (a *App) cardModalRef() domain.Ref {
	f, ok := a.cardModalFacts()
	if !ok || !f.HasFocused {
		return domain.Ref{}
	}
	return f.Focused.Ref()
}

func (a *App) cardModalTargetPane() string {
	f, ok := a.cardModalFacts()
	if !ok {
		return ""
	}
	return f.Extra["pane"]
}

func (a *App) openCardModal(rec domain.Record) {
	a.openModal(overlayCard, page.Show{Record: rec})
}

func (a *App) closeCardModal() {
	a.tellModal(overlayCard, feed.CloseModal())
}

// zoomedCardBox is the frame of a zoomed card: all of r but the list of pages.
func (a *App) zoomedCardBox(r render.Rect) render.Rect {
	if !a.ui.zoomCoversTabs() {
		side := a.sideTabsWidth(r.W)
		r.X, r.W = r.X+side, r.W-side
	}
	return render.Rect{X: r.X + 1, Y: r.Y, W: max(24, r.W-2), H: max(12, r.H)}
}

// cardModalBox computes the 70%x70% (or zoomed) modal frame.
func (a *App) cardModalBox(r render.Rect) render.Rect {
	if a.cardModalZoomed() {
		return a.zoomedCardBox(r)
	}
	wPct := max(40, min(95, a.ui.settingInt("ui.expand_modal_width_pct", 70)))
	hPct := max(40, min(95, a.ui.settingInt("ui.expand_modal_height_pct", 70)))
	maxW := max(r.W-4, 24)
	maxH := max(r.H-2, 12)
	w := min(maxW, max(r.W*wPct/100, min(68, maxW)))
	h := min(maxH, max(r.H*hPct/100, min(20, maxH)))
	return render.Rect{
		X: r.X + (r.W-w)/2,
		Y: r.Y + (r.H-h)/2,
		W: w,
		H: h,
	}
}

// attachLivePane sends the keys to a running pane, once its terminal is on the screen.
func (a *App) attachLivePane(paneID string) {
	if a.mux == nil || paneID == "" {
		a.ui.setStatus("No live pane to attach", true)
		return
	}
	if _, ok := a.mux.Get(paneID); !ok {
		a.ui.setStatus("Pane "+paneID+" is not running", true)
		return
	}
	if !a.revealTerminal(paneID) {
		a.ui.setStatus(errTerminalHidden.Error(), true)
		return
	}
	a.ui.attachTerminal(paneID)
	a.markLivePaneRead(paneID)
	a.ui.setStatus("Attached live PTY "+a.paneTitleByID(paneID)+" ("+a.ui.muxLeader()+" d to detach)", false)
}

func (a *App) scrollCardPane(paneID string, delta int, full bool) {
	if paneID == "" || delta == 0 {
		return
	}
	_, sh := a.screen.Size()
	pageH := max(6, sh*6/10)
	lines := max(1, pageH/2)
	if full {
		lines = max(1, pageH-1)
	}
	a.scrollPaneBy(paneID, delta*lines)
}

// drawModalTerminal registers a modal's live terminal viewport with its 1-row header strip.
func (a *App) drawModalTerminal(t page.Terminal, pal render.Palette) {
	inner := t.Area
	if inner.W < 4 || inner.H < 1 {
		return
	}
	if t.Pane == "" || a.mux == nil {
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, "No live PTY attached to this card", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	if _, ok := a.livePane(t.Pane); !ok {
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, "PTY pane "+t.Pane+" is not running", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	effFocused := t.Focused && a.ui.showsOverlay(overlayCard)
	live := effFocused && a.ui.inTerminal() && a.ui.attachedPane() == t.Pane
	headerRect := render.Rect{X: inner.X, Y: inner.Y, W: inner.W, H: 1}
	vtRect := render.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W, H: inner.H - 1}
	if vtRect.H < 1 {
		hint := page.JoinHints("NON-LIVE", page.Hint("attach", "enter", "i", "a"))
		if live {
			hint = page.JoinHints("LIVE PTY", page.Hint("detach", a.ui.muxLeader()+" d"))
		}
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, hint, pal.Amber, pal.Bg, vt.AttrBold)
		return
	}
	a.registerTermViewport(termViewport{
		paneID:     t.Pane,
		rect:       vtRect,
		headerRect: headerRect,
		bg:         a.mail.queueBg(t.Pane, pal),
		headerBG:   a.mail.queueBg(t.Pane, pal),
		inOverlay:  true,
		focused:    effFocused,
		live:       live,
		label:      "modal",
	})
}

// toolBarLines is how many lines at the bottom of a screen the input box and the bars of an
// agent tool can take.
const toolBarLines = 12

// TailEpoch changes on pane output, independently of store publications.
func (d pageSnapshot) TailEpoch(id string) uint64 {
	info, _ := d.app.livePane(id)
	return info.Epoch
}

func (a *App) recentLines(paneID string, n int) []string {
	if paneID == "" || a.mux == nil || n <= 0 {
		return nil
	}
	pane, known := a.shownRecord(domain.Ref{Kind: "pane", ID: paneID})
	clean := known && !domain.IsShellHarness(pane.StringProp("harness")) && a.ui.settingBool(domain.CleanPaneTailSetting, true)
	// A detached projection has no event loop to consume a later cache
	// refresh. Read the requested tail on its worker, including cleanup.
	if a.projectionSize != nil {
		ask := n
		if clean {
			ask += toolBarLines
		}
		lines, err := a.mux.RecentLines(paneID, ask)
		if err != nil {
			return nil
		}
		if clean {
			return cleanRecentLines(lines, n)
		}
		return lines
	}
	return a.async.RecentLines(a.mux, paneID, n, clean, toolBarLines, cleanRecentLines, a.markDirty)
}

func cleanRecentLines(lines []string, n int) []string {
	lines = strings.Split(signals.WithoutChrome(strings.Join(lines, "\n")), "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	return lines[max(0, len(lines)-n):]
}

// childPanesByParent indexes non-archived child panes by parentId once per version of the panes
// so callers never scan all panes and relations per pane on every frame.
func (l *library) childPanesByParent(parentPaneID string) []domain.Record {
	if parentPaneID == "" {
		return nil
	}
	return l.reads.childPanesBy(parentPaneID, l.ui.nounVersion("pane"), func() map[string][]domain.Record {
		byParent, seen := map[string][]domain.Record{}, map[[2]string]bool{}
		add := func(parentID string, rec domain.Record) {
			if key := [2]string{parentID, rec.ID}; parentID != "" && rec.ID != "" && !rec.BoolProp("archived") && !seen[key] {
				seen[key], byParent[parentID] = true, append(byParent[parentID], rec)
			}
		}
		for _, p := range l.ui.listOf("pane") {
			add(p.StringProp("parentId"), p)
		}
		for _, rel := range l.ui.relations("") {
			if rel.Edge == "parentId" && rel.To.Kind == "pane" && rel.From.Kind == "pane" && !seen[[2]string{rel.To.ID, rel.From.ID}] {
				if rec, ok := l.ui.loaded(rel.From); ok {
					add(rel.To.ID, rec)
				}
			}
		}
		return byParent
	})
}

// childPanesFor returns all non-archived panes whose parentId points to parentPaneID,
// ordered with live shells first, then shells, then live panes, then newest.
func (a *App) childPanesFor(parentPaneID string) []domain.Record {
	raw := a.lib.childPanesByParent(parentPaneID)
	if len(raw) == 0 {
		return nil
	}
	kids, liveIDs, penalty := make([]domain.Record, len(raw)), map[string]bool{}, map[bool]int{true: 0, false: 1}
	for i, rec := range raw {
		if info, ok := a.livePane(rec.ID); ok {
			liveIDs[rec.ID], rec = true, a.mail.livePaneRecord(info)
			rec.Props["parentId"] = parentPaneID
		}
		kids[i] = rec
	}
	rank := func(r domain.Record) int {
		return 2*penalty[strings.EqualFold(r.StringProp("harness"), "shell")] + penalty[liveIDs[r.ID]]
	}
	stableSort := a.ui.settingBool(panenav.StableSortSetting, true)
	sortAt := func(r domain.Record) int64 {
		if stableSort {
			if ts := a.lib.paneLatestTurn(r.ID); !ts.IsZero() {
				return ts.UnixNano()
			}
			if !r.CreatedAt.IsZero() {
				return r.CreatedAt.UnixNano()
			}
		}
		return r.UpdatedAt.UnixNano()
	}
	slices.SortStableFunc(kids, func(x, y domain.Record) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), cmp.Compare(sortAt(y), sortAt(x)), cmp.Compare(x.ID, y.ID))
	})
	return kids
}

func (l *library) paneLatestTurn(paneID string) time.Time {
	if paneID == "" {
		return time.Time{}
	}
	version := l.ui.nounVersion("turn")
	if ts, ok := l.reads.paneLatestTurn(paneID, version); ok {
		return ts
	}
	showArchived := l.ui.settingBool("ui.show_archived", false)
	latestPrompt := make(map[string]time.Time)
	latestAny := make(map[string]time.Time)
	recordTurn := func(tr domain.Record) {
		pid := tr.StringProp("paneId")
		if pid == "" {
			return
		}
		if tr.CreatedAt.After(latestAny[pid]) {
			latestAny[pid] = tr.CreatedAt
		}
		if strings.TrimSpace(tr.StringProp("prompt")) != "" && tr.CreatedAt.After(latestPrompt[pid]) {
			latestPrompt[pid] = tr.CreatedAt
		}
	}
	for _, rec := range l.ui.cachedRecords("turn", func(rec domain.Record) bool { return showArchived || !rec.BoolProp("archived") }) {
		recordTurn(rec)
	}
	for _, tr := range l.ui.listOf("turn") {
		recordTurn(tr)
	}
	for pid, ts := range latestAny {
		if latestPrompt[pid].IsZero() {
			latestPrompt[pid] = ts
		}
	}
	l.reads.setPaneLatest(latestPrompt, version)
	return latestPrompt[paneID]
}

func (l *library) paneUnreadTurns(paneID string, ver int64, turns iter.Seq[domain.Record]) int {
	if paneID == "" {
		return 0
	}
	return l.reads.paneUnreadBy(paneID, ver, func() map[string]int {
		counts := map[string]int{}
		for tr := range turns {
			if !panenav.IsFinishedUnreadTurn(tr) {
				continue
			}
			if pid := strings.TrimSpace(tr.StringProp("paneId")); pid != "" {
				counts[pid]++
			}
		}
		return counts
	})
}

func (a *App) paneUnreadTurns(paneID string) int {
	if paneID == "" {
		return 0
	}
	return a.lib.paneUnreadTurns(paneID, a.recordsVersion("turn"), a.withRevealed("turn", a.lib.cachedRecords("turn")))
}

func (a *App) replyingThread() (domain.Ref, bool) {
	t, open := a.reply.Target()
	if !open {
		return domain.Ref{}, false
	}
	if !a.reply.Editing() && a.ui.settingBool(domain.ReplyAdvancesToLatestTurnSetting, true) {
		return domain.Ref{}, false
	}
	return t.Thread, true
}

func (l *library) feedSignalFallback() []domain.Record {
	var out []domain.Record
	showCodeFiles := l.ui.settingBool(domain.CodeFileInArtifactsSetting, false)
	kinds := []string{"decision", "question", "pr", "document", "snippet", "link", "service"}
	if showCodeFiles {
		kinds = append(kinds, domain.CodeFileKind)
	}
	for _, kind := range kinds {
		for rec := range l.cachedRecords(kind) {
			if rec.Kind == "document" && !showCodeFiles && domain.ShouldFileAsCodeFile(rec) {
				continue
			}
			out = append(out, rec)
		}
	}
	sortPinnedStarredFirst(out)
	return out
}

func splitNonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, "\n")
	var out []string
	for _, line := range raw {
		if strings.TrimSpace(line) != "" {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}

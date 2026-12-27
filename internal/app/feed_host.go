package app

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/page/feed"
	"bright/internal/render"
	"bright/internal/signals"
	"bright/internal/vt"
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
	return a.storedFacts(p.Facts(newPageSnapshot(a))), true
}

func (a *App) tellModal(kind overlayKind, in page.Intent) bool {
	p, ok := a.hosted.modal(kind)
	if ok {
		a.do(p, in)
	}
	return ok
}

func (a *App) cardModalFacts() (page.Facts, bool) {
	if a.ui.overlay != overlayCard {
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
	leader := a.muxLeader()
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
	if !a.zoomCoversTabs() {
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
	wPct := max(40, min(95, a.settingInt("ui.expand_modal_width_pct", 70)))
	hPct := max(40, min(95, a.settingInt("ui.expand_modal_height_pct", 70)))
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

func (a *App) attachLivePane(paneID string) {
	if a.mux == nil || paneID == "" {
		a.setStatus("No live pane to attach", true)
		return
	}
	if _, ok := a.mux.Get(paneID); !ok {
		a.setStatus("Pane "+paneID+" is not running", true)
		return
	}
	a.ui.activeTermPaneID = paneID
	a.ui.majorMode = "terminal"
	a.setStatus("Attached live PTY "+a.paneTitleByID(paneID)+" ("+a.muxLeader()+" d to detach)", false)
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
	if _, ok := a.mux.Get(t.Pane); !ok {
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, "PTY pane "+t.Pane+" is not running", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	effFocused := t.Focused && a.ui.overlay == overlayCard
	live := effFocused && a.ui.majorMode == "terminal" && a.ui.activeTermPaneID == t.Pane
	headerRect := render.Rect{X: inner.X, Y: inner.Y, W: inner.W, H: 1}
	vtRect := render.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W, H: inner.H - 1}
	if vtRect.H < 1 {
		hint := "NON-LIVE · enter/i/a attach"
		if live {
			hint = "LIVE PTY · " + a.muxLeader() + " d detach"
		}
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, hint, pal.Amber, pal.Bg, vt.AttrBold)
		return
	}
	a.registerTermViewport(termViewport{
		paneID:     t.Pane,
		rect:       vtRect,
		headerRect: headerRect,
		bg:         a.queueBg(t.Pane, pal),
		headerBG:   a.queueBg(t.Pane, pal),
		inOverlay:  true,
		focused:    effFocused,
		live:       live,
		label:      "modal",
	})
}

// toolBarLines is how many lines at the bottom of a screen the input box and the bars of an
// agent tool can take.
const toolBarLines = 12

// recentLines is the last n lines on the screen of a pane, for a place that has no text from
// the agent itself. The agent tool's own lines are left out; a shell has none.
func (a *App) recentLines(paneID string, n int) []string {
	if paneID == "" || a.mux == nil || n <= 0 {
		return nil
	}
	pane, known := a.shownRecord(domain.Ref{Kind: "pane", ID: paneID})
	clean := known && !domain.IsShellHarness(pane.StringProp("harness")) && a.settingBool(domain.CleanPaneTailSetting, true)
	ask := n
	if clean {
		ask += toolBarLines
	}
	lines, err := a.mux.RecentLines(paneID, ask)
	if err != nil || !clean {
		return lines
	}
	lines = strings.Split(signals.WithoutChrome(strings.Join(lines, "\n")), "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	return lines[max(0, len(lines)-n):]
}

// childPanesFor returns all non-archived panes whose parentId points to parentPaneID,
// ordered with live shells first, then shells, then live panes, then newest.
func (a *App) childPanesFor(parentPaneID string) []domain.Record {
	if parentPaneID == "" {
		return nil
	}
	liveByID := map[string]mux.PaneInfo{}
	if a.mux != nil {
		for _, p := range a.mux.List() {
			liveByID[p.ID] = p
		}
	}
	seen := map[string]bool{}
	var kids []domain.Record
	for _, p := range a.ui.listOf("pane") {
		if p.StringProp("parentId") != parentPaneID || p.BoolProp("archived") {
			continue
		}
		rec := p
		if live, ok := liveByID[p.ID]; ok {
			rec = a.livePaneRecord(live)
			rec.Props["parentId"] = parentPaneID
		}
		seen[rec.ID] = true
		kids = append(kids, rec)
	}
	for _, rel := range a.ui.relations("") {
		if rel.Edge != "parentId" || rel.To.Kind != "pane" || rel.To.ID != parentPaneID || rel.From.Kind != "pane" {
			continue
		}
		if seen[rel.From.ID] {
			continue
		}
		if rec, ok := a.ui.loaded(rel.From); ok && !rec.BoolProp("archived") {
			seen[rec.ID] = true
			kids = append(kids, rec)
		}
	}
	if len(kids) == 0 {
		return nil
	}
	slices.SortStableFunc(kids, func(x, y domain.Record) int {
		rank := func(r domain.Record) int {
			isShell := strings.EqualFold(r.StringProp("harness"), "shell")
			_, isLive := liveByID[r.ID]
			switch {
			case isShell && isLive:
				return 0
			case isShell:
				return 1
			case isLive:
				return 2
			default:
				return 3
			}
		}
		return cmp.Or(
			cmp.Compare(rank(x), rank(y)),
			cmp.Compare(y.UpdatedAt.UnixNano(), x.UpdatedAt.UnixNano()),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return kids
}

func (a *App) paneLatestTurn(paneID string) time.Time {
	if paneID == "" {
		return time.Time{}
	}
	if ts, ok := a.reads.paneLatestTurn(paneID); ok {
		return ts
	}
	showArchived := a.settingBool("ui.show_archived", false)
	latest := make(map[string]time.Time)
	recordTurn := func(tr domain.Record) {
		pid := tr.StringProp("paneId")
		if pid == "" {
			return
		}
		if tr.CreatedAt.After(latest[pid]) {
			latest[pid] = tr.CreatedAt
		}
	}
	for _, rec := range a.ui.cachedRecords("turn", func(rec domain.Record) bool { return showArchived || !rec.BoolProp("archived") }) {
		recordTurn(rec)
	}
	for _, tr := range a.ui.listOf("turn") {
		recordTurn(tr)
	}
	a.reads.setPaneLatest(latest)
	return latest[paneID]
}

func (a *App) replyingThread() (domain.Ref, bool) {
	t, open := a.reply.Target()
	if !open {
		return domain.Ref{}, false
	}
	return t.Thread, true
}

func (a *App) feedSignalFallback() []domain.Record {
	var out []domain.Record
	showCodeFiles := a.settingBool(domain.CodeFileInArtifactsSetting, false)
	kinds := []string{"decision", "question", "pr", "document", "snippet", "link", "service"}
	if showCodeFiles {
		kinds = append(kinds, domain.CodeFileKind)
	}
	for _, kind := range kinds {
		for rec := range a.cachedRecords(kind) {
			if rec.Kind == "document" && !showCodeFiles && domain.ShouldFileAsCodeFile(rec) {
				continue
			}
			out = append(out, rec)
		}
	}
	sortPinnedStarredFirst(out)
	return out
}

func wrapComposerText(text string, cursor, width int) ([]string, int, int) {
	return render.WrapInput(text, cursor, width)
}

func wrapText(s string, width int) []string {
	if width < 8 || len(s) <= width {
		return []string{s}
	}
	var out []string
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) <= width {
			cur += " " + w
		} else {
			out = append(out, cur)
			cur = w
		}
	}
	out = append(out, cur)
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

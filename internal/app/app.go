package app

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/proto"
	"bright/internal/proto/gallery"
	"bright/internal/render"
	"bright/internal/scheduler"
	"bright/internal/signals"
	"bright/internal/store"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

// App is the strictly encapsulated interactive TUI runtime.
// It runs zero blocking I/O on the UI loop, coalesces streaming PTY updates at 60Hz,
// and flushes minimal Mode-2026 cell diffs in a single write syscall per frame.
type App struct {
	store      *store.Store
	catalog    *catalog.Catalog
	keymap     *keymap.Resolver
	mux        mux.Backend
	pipeline   pipeline.Runner
	scheduler  *scheduler.Engine
	signals    *signals.Extractor
	dispatcher *dispatch.Dispatcher
	screen     *render.Screen
	ui         *uiState
	prototypes *prototypesPage
	summarizer *summaryDebouncer
	demo       bool

	dirtyCh chan struct{}
	quit    atomic.Bool
}

// Options configures a new App instance.
type Options struct {
	Store      *store.Store
	Catalog    *catalog.Catalog
	Mux        mux.Backend
	Pipeline   pipeline.Runner
	Scheduler  *scheduler.Engine
	Dispatcher *dispatch.Dispatcher
	Prototypes func() []proto.Set // nil shows gallery.All
	Demo       bool
}

// New creates a strictly encapsulated TUI App wired to the unified Store, Catalog,
// Multiplexer, Pipeline Engine, Scheduler, Signal Extractor, and Dispatcher.
func New(opts Options) *App {
	if lm, ok := opts.Mux.(*mux.Multiplexer); ok && lm == nil {
		opts.Mux = nil
	}
	if pe, ok := opts.Pipeline.(*pipeline.Engine); ok && pe == nil {
		opts.Pipeline = nil
	}
	if opts.Prototypes == nil {
		opts.Prototypes = gallery.All
	}
	a := &App{
		store:      opts.Store,
		catalog:    opts.Catalog,
		keymap:     keymap.NewResolver(opts.Catalog, nil),
		mux:        opts.Mux,
		pipeline:   opts.Pipeline,
		scheduler:  opts.Scheduler,
		signals:    signals.NewExtractor(opts.Store),
		dispatcher: opts.Dispatcher,
		screen:     render.NewScreen(140, 42),
		ui:         newUIState(),
		prototypes: newPrototypesPage(opts.Prototypes()),
		demo:       opts.Demo,
		dirtyCh:    make(chan struct{}, 1),
	}
	a.summarizer = newSummaryDebouncer(a.writeAutoTurnSummary)
	a.dispatcher.SetUIHandler(a.handleUIAction)
	if a.mux != nil {
		a.mux.SetDirtyCallback(func(paneID string) {
			if paneID == "__store__" {
				a.store.BumpEpoch()
			}
			a.markDirty()
		})
		if !a.mux.IsRemote() {
			a.mux.SetStateChangeCallback(a.onPaneStateChange)
		}
	}
	if a.scheduler != nil {
		a.scheduler.SetTickCallback(func() {
			a.markDirty()
		})
	}
	a.store.Subscribe(func(_ domain.Event) {
		a.markDirty()
	})
	a.loadComposerDraft()
	return a
}

// onPaneStateChange runs off the UI thread whenever a live PTY changes state or emits
// new output: persists pane.runStatus, updates active Feed turn status + clean summary,
// and scans output for PRs, links, documents, code snippets, and agent questions.
func (a *App) onPaneStateChange(info mux.PaneInfo, plainText string) {
	ctx := context.Background()
	props := map[string]any{
		"harness":   info.Harness,
		"model":     info.Model,
		"runStatus": info.Status,
		"command":   info.Command,
		"cwd":       info.Cwd,
	}
	existing, gerr := a.store.Get(ctx, domain.Ref{Kind: "pane", ID: info.ID})
	if gerr != nil {
		props["title"] = info.Title
		props["taskId"] = info.TaskID
	} else {
		if strings.TrimSpace(existing.StringProp("title")) == "" && info.Title != "" {
			props["title"] = info.Title
		}
		if _, hasTask := existing.Props["taskId"]; !hasTask && info.TaskID != "" {
			props["taskId"] = info.TaskID
		}
	}
	_, _ = a.store.Upsert(ctx, "pane", info.ID, props)

	turns, err := a.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": info.ID}})
	if err == nil && len(turns) > 0 {
		tr := turns[0]
		for _, cand := range turns[1:] {
			if cand.CreatedAt.After(tr.CreatedAt) || (cand.CreatedAt.Equal(tr.CreatedAt) && cand.ID > tr.ID) {
				tr = cand
			}
		}
		newStatus := tr.StringProp("status")
		switch info.Status {
		case "running":
			newStatus = "working"
		case "needs_input":
			newStatus = "needs_input"
		case "idle":
			if newStatus == "working" || newStatus == "queued" {
				newStatus = "answered"
			}
		case "exited":
			// Never downgrade an already-answered/done turn to failed when the user closes
			// or stops an interactive pane (SIGTERM/SIGHUP produce non-zero exit codes).
			if newStatus == "answered" || newStatus == "done" {
				// Preserve completed status.
			} else if info.ExitCode == 0 || info.ExitCode == -1 || info.ExitCode == 129 || info.ExitCode == 130 || info.ExitCode == 143 {
				newStatus = "done"
			} else {
				newStatus = "failed"
			}
		}
		tail := cleanTailLines(plainText, 12)
		patch := map[string]any{"status": newStatus}
		if tail != "" {
			patch["response"] = tail
		}
		_, _ = a.store.Patch(ctx, tr.Ref(), patch)
		if a.summarizer != nil {
			hasSummary := strings.TrimSpace(tr.StringProp("summary")) != ""
			a.summarizer.observe(info.ID, info.Status, tr.ID, hasSummary, a.summaryDebounceDuration())
		}
	}

	if a.signals != nil && plainText != "" {
		a.signals.Scan(ctx, info.ID, info.TaskID, plainText)
	}
	a.markDirty()
}

func cleanTailLines(plain string, maxLines int) string {
	lines := splitNonEmpty(plain)
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

// Run starts the raw terminal event loop until the user quits (ctrl+q) or SIGINT/SIGTERM.
func (a *App) Run(ctx context.Context) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("bright TUI requires an interactive terminal (use `bright help` for CLI/MCP)")
	}
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("enter raw mode: %w", err)
	}
	defer func() {
		a.saveComposerDraft()
		_, _ = os.Stdout.WriteString("\x1b[?2004l\x1b[?25h\x1b[?1049l\x1b[0m")
		_ = term.Restore(fd, oldState)
		if a.summarizer != nil {
			a.summarizer.stop()
		}
		if a.scheduler != nil {
			a.scheduler.Stop()
		}
		if a.mux != nil {
			if a.mux.IsRemote() {
				_ = a.mux.Detach()
			} else {
				a.mux.StopAll()
			}
		}
	}()

	if a.scheduler != nil {
		a.scheduler.Start()
	}
	a.ensureVersionProbeStarted()

	// Enter alternate screen buffer, enable bracketed paste so pasted newlines never
	// accidentally submit prompts, and hide cursor cleanly.
	_, _ = os.Stdout.WriteString("\x1b[?1049h\x1b[?2004h\x1b[?25l\x1b[2J")
	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		a.screen.Resize(w, h)
	}

	if a.demo {
		a.spawnDemoPanes()
	}

	// Non-blocking input reader goroutine.
	keyCh := make(chan []keymap.Key, 64)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				keys := keymap.DecodeKeys(buf[:n])
				if len(keys) > 0 {
					keyCh <- keys
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// Resize + termination signals.
	winchCh := make(chan os.Signal, 4)
	signal.Notify(winchCh, syscall.SIGWINCH)
	defer signal.Stop(winchCh)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	// 60Hz frame-pacing ticker so high-throughput PTY streams never cause lag or tearing.
	frameTick := time.NewTicker(16 * time.Millisecond)
	defer frameTick.Stop()

	needsRender := true
	a.renderAndFlush(os.Stdout)
	needsRender = false

	for !a.quit.Load() {
		select {
		case <-ctx.Done():
			return nil
		case <-sigCh:
			return nil
		case <-winchCh:
			if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
				a.screen.Resize(w, h)
				a.renderAndFlush(os.Stdout)
				needsRender = false
			}
		case keys := <-keyCh:
			for _, k := range keys {
				a.handleKey(k)
				if a.quit.Load() {
					if exePath, ok := a.ReloadExecPath(); ok {
						return &ErrReloadExec{ExePath: exePath}
					}
					return nil
				}
			}
			// Immediate sub-millisecond render on every keypress for zero input lag!
			a.renderAndFlush(os.Stdout)
			needsRender = false
		case <-a.dirtyCh:
			needsRender = true
		case <-frameTick.C:
			if a.tickPrototypes(time.Now()) || needsRender {
				a.renderAndFlush(os.Stdout)
				needsRender = false
			}
		}
	}
	if exePath, ok := a.ReloadExecPath(); ok {
		return &ErrReloadExec{ExePath: exePath}
	}
	return nil
}

// RenderFrame renders the current UI state into the Screen buffer (exposed for headless tests/benchmarks).
func (a *App) RenderFrame(w io.Writer) (int, int, error) {
	a.renderAndFlush(w)
	sw, sh := a.screen.Size()
	return sw, sh, nil
}

// SetSize resizes the virtual screen (used by headless snapshot/perf tests).
func (a *App) SetSize(w, h int) {
	a.screen.Resize(w, h)
}

// HandleKeyForTest injects a key event into the app (used by headless tests).
func (a *App) HandleKeyForTest(k keymap.Key) {
	a.handleKey(k)
}

func (a *App) markDirty() {
	select {
	case a.dirtyCh <- struct{}{}:
	default:
	}
}

func (a *App) spawnDemoPanes() {
	if a.mux == nil || len(a.mux.List()) > 0 {
		return
	}
	// Launch a live workspace shell in --demo mode; spawn real claude/codex/antigravity/omp
	// panes on demand from [2] Feed composer, [3] Agents (n), or [4] Tasks (\ a).
	_, _ = a.mux.Spawn(mux.SpawnOptions{
		ID:      "pane-shell",
		Title:   "zsh · workspace",
		Harness: "shell",
		Model:   "local",
		TaskID:  "task-01",
		Command: `printf '\033[1;38;2;167;139;250m● bright workspace shell\033[0m — press \033[1mn\033[0m to spawn claude, codex, antigravity, or omp\r\n'; exec zsh -i`,
	})
}

func (a *App) renderAndFlush(w io.Writer) {
	start := time.Now()
	a.refreshCacheIfNeeded()
	a.syncFocusedDots()

	sw, sh := a.screen.Size()
	pal := a.ui.cache.palette
	a.screen.BeginFrame(pal.Bg)
	a.ui.termViewports = a.ui.termViewports[:0]
	a.ui.overlayRect = render.Rect{}

	facts := a.currentFacts()

	// 1. Top Navigation Bar (row 0)
	a.drawTopBar(sw, pal, facts)

	// 2. Main content geometry (rows 1 .. sh-2)
	bodyY := 1
	bodyH := sh - 2
	if bodyH < 4 {
		bodyH = 4
	}
	leftX := 0
	availW := sw

	inspW := 0
	if a.ui.inspectorOpen && availW >= 86 && !a.prototypeFullStage() {
		inspW = 36
		availW -= inspW
	}

	mainRect := render.Rect{X: leftX, Y: bodyY, W: availW, H: bodyH}
	switch a.ui.page {
	case pageFocus:
		a.drawFocusPage(mainRect, pal)
	case pageFeed:
		a.drawFeedPage(mainRect, pal)
	case pageAgents:
		a.drawAgentsPage(mainRect, pal)
	case pageTasks:
		a.drawTasksPage(mainRect, pal)
	case pagePipelines:
		a.drawPipelinesPage(mainRect, pal)
	case pageData:
		a.drawDataPage(mainRect, pal)
	case pageConfig:
		a.drawConfigPage(mainRect, pal)
	case pageQuestions:
		a.drawQuestionsPage(mainRect, pal)
	case pageToday:
		a.drawTodayPage(mainRect, pal)
	case pageSchedules:
		a.drawSchedulesPage(mainRect, pal)
	case pagePrototypes:
		a.drawPrototypesPage(mainRect, pal)
	case pageShow:
		a.drawShowPage(mainRect, pal)
	case pageCustom:
		a.drawCustomPage(mainRect, pal)
	case pageDiff:
		a.drawDiffPage(mainRect, pal)
	}

	if inspW > 0 {
		a.drawInspector(render.Rect{X: leftX + availW, Y: bodyY, W: inspW, H: bodyH}, pal, facts)
	}

	// 3. Universal Reusable Overlay (Palette / Actions / Help / Input)
	if a.ui.overlay != overlayNone {
		a.drawOverlay(render.Rect{X: 0, Y: bodyY, W: sw, H: bodyH}, pal, facts)
	}

	// 3b. Resolve single terminal size owner per paneID, blit clipped VT frames,
	// and draw visible-only locked overlays over secondary viewports.
	a.renderTermViewports(pal)

	// 4. Bottom Contextual Key-Hint & Status Bar (row sh-1)
	a.drawBottomBar(sw, sh-1, pal, facts)

	_, _, _ = a.screen.Flush(w)
	a.ui.lastFrameUs = time.Since(start).Microseconds()
	a.ui.frameCount++
}

func (a *App) drawTopBar(sw int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: 0, W: sw, H: 1}, ' ', pal.Text, pal.Surface, 0)
	x := 1
	x = a.screen.DrawBadge(x, 0, sw, "bright", pal.Bg, pal.Accent, true) + 1

	for _, p := range pageOrder {
		label := a.topTabLabel(p.num, p.label, p.id == a.ui.page, sw)
		if p.id == a.ui.page {
			x = a.screen.DrawBadge(x, 0, sw-28, label, pal.Bg, pal.Accent, true) + 1
		} else {
			x = a.screen.DrawText(x, 0, sw-28-x, label+" ", pal.Muted, pal.Surface, 0) + 1
		}
	}
	if a.ui.page == pageToday {
		x = a.screen.DrawBadge(x, 0, sw-28, "☀ Today", pal.Bg, pal.Amber, true) + 1
	} else if a.ui.page == pageSchedules {
		x = a.screen.DrawBadge(x, 0, sw-28, "⏱ Schedules", pal.Bg, pal.Cyan, true) + 1
	} else if a.ui.page == pageDiff {
		st := a.diffState()
		x = a.screen.DrawBadge(x, 0, sw-28, fmt.Sprintf("↺ DIFF #%d", st.changeSet.Seq), pal.Bg, pal.Amber, true) + 1
	}
	if a.ui.page == pageShow && a.ui.showRef.ID != "" {
		sIcon, sCol, _ := a.nounStyle(a.ui.showRef.Kind, pal)
		sTitle := a.ui.cache.showGraph.Root.Title()
		if sTitle == "" {
			sTitle = a.ui.showRef.ID
		}
		if len(sTitle) > 22 {
			sTitle = sTitle[:21] + "…"
		}
		x = a.screen.DrawBadge(x, 0, sw-28, sIcon+" "+sTitle, pal.Bg, sCol, true) + 1
	}

	// Right-aligned live status (laid out right-to-left so fluctuating ms width on the
	// leftmost side of the right cluster never shifts the stationary mode/status badges).
	modeLabel := strings.ToUpper(a.ui.majorMode)
	modeBG := pal.SurfaceHi
	modeFG := pal.Cyan
	if a.ui.majorMode == "insert" {
		modeBG = pal.Emerald
		modeFG = pal.Bg
	} else if a.ui.majorMode == "terminal" {
		modeLabel = "LIVE PTY (ctrl+a d)"
		modeBG = pal.Amber
		modeFG = pal.Bg
	} else if facts.MajorMode == "live" {
		modeLabel = "LIVE (ctrl+g)"
		modeBG = pal.Focus
		modeFG = pal.Bg
	}
	rx := sw - 1
	modeW := runewidth.StringWidth(modeLabel) + 2
	rx -= modeW
	if rx > x {
		a.screen.DrawBadge(rx, 0, rx+modeW, modeLabel, modeFG, modeBG, true)
	}
	if pomo, ok := a.activePomodoro(); ok {
		pst := pomo.StringProp("state")
		if pst == "focus" || pst == "break" || pst == "paused" {
			rem := pomo.IntProp("remainingSec")
			pLabel := fmt.Sprintf("◉ %s %02d:%02d", strings.ToUpper(pst), rem/60, rem%60)
			pBG := pal.Emerald
			if pst == "break" {
				pBG = pal.Amber
			} else if pst == "paused" {
				pBG = pal.Muted
			}
			pw := runewidth.StringWidth(pLabel) + 2
			rx -= pw + 1
			if rx > x {
				a.screen.DrawBadge(rx, 0, rx+pw, pLabel, pal.Bg, pBG, true)
			}
		}
	}
	if openQ := a.openAgentQuestionCount(); openQ > 0 {
		qLabel := fmt.Sprintf("? %dQ", openQ)
		qw := runewidth.StringWidth(qLabel) + 2
		rx -= qw + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+qw, qLabel, pal.Bg, pal.Amber, true)
		}
	}
	if a.ui.activeProjectFilter != "" {
		pLabel := "@ " + a.ui.activeProjectFilter
		pCol := pal.Cyan
		if proj, ok := a.projectByID(a.ui.activeProjectFilter); ok {
			icon, col, _ := a.projectVisual(proj, pal)
			pLabel = icon + " " + truncateTitle(proj.Title(), 18)
			pCol = col
		}
		pw := runewidth.StringWidth(pLabel) + 2
		rx -= pw + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+pw, pLabel, pal.Bg, pCol, true)
		}
	}
	if a.ui.activeTagFilter != "" {
		tLabel := "#" + a.ui.activeTagFilter
		tCol, _ := a.tagColor(a.ui.activeTagFilter, pal)
		tw := runewidth.StringWidth(tLabel) + 2
		rx -= tw + 1
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+tw, tLabel, pal.Bg, tCol, true)
		}
	}
	if len(facts.MinorModes) > 0 {
		minorTxt := "λ " + strings.Join(facts.MinorModes, ",")
		mw := runewidth.StringWidth(minorTxt)
		rx -= mw + 1
		if rx > x {
			a.screen.DrawText(rx, 0, mw, minorTxt, pal.Emerald, pal.Surface, 0)
		}
	}
	frameTxt := fmt.Sprintf("%.1fms", float64(a.ui.lastFrameUs)/1000.0)
	fw := runewidth.StringWidth(frameTxt)
	rx -= fw + 2
	if rx > x {
		a.screen.DrawText(rx, 0, fw, frameTxt, pal.Muted, pal.Surface, 0)
	}
}

func (a *App) drawBottomBar(sw, y int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: sw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	x := 1

	if a.ui.searchEditing {
		x = a.screen.DrawText(x, y, sw-2, "/ "+a.activeSearchBuf().String()+"  (enter apply · esc clear · Readline)", pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.SetCursor(3+min(a.activeSearchBuf().Cursor(), sw-6), y, true)
		return
	}
	if a.ui.vimCount > 0 {
		x = a.screen.DrawBadge(x, y, sw, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 2
	}
	if pending := a.keymap.Pending(); pending != "" {
		x = a.screen.DrawBadge(x, y, sw, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.leaderPending {
		x = a.screen.DrawBadge(x, y, sw, "LEADER ctrl+a … (d detach · z zoom · [ copy | any outside key)", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.dots.HasFocus() {
		x = a.screen.DrawTruncated(x, y, sw-x, a.ui.dots.Summary(), pal.Bg, pal.Focus, vt.AttrBold) + 2
	}
	if a.ui.statusMsg != "" && x < sw-2 {
		fg := pal.Emerald
		if a.ui.statusIsErr {
			fg = pal.Rose
		}
		x = a.screen.DrawTruncated(x, y, sw/2, a.ui.statusMsg+"  │  ", fg, pal.Surface, vt.AttrBold)
	}

	bindings := a.keymap.ActiveBindings(facts)
	for _, b := range bindings {
		if x >= sw-4 {
			break
		}
		keyFG := pal.Accent
		if strings.HasPrefix(b.Mode, "minor.") {
			keyFG = pal.Amber
		}
		x = a.screen.DrawText(x, y, sw-x, b.Key, keyFG, pal.Surface, vt.AttrBold)
		x = a.screen.DrawText(x, y, sw-x, " "+b.Label+"  ", pal.Muted, pal.Surface, 0)
	}
}

func (a *App) handleKey(k keymap.Key) {
	a.refreshCacheIfNeeded()
	a.syncFocusedDots()

	// 1. Live PTY passthrough mode (with universal ctrl+a leader mirroring outside keys!)
	if a.ui.majorMode == "terminal" {
		a.handleTerminalKey(k)
		return
	}

	// Track bracketed paste boundaries so pasted newlines never accidentally submit!
	if k.Name == "paste_start" {
		a.ui.pasting = true
		return
	}
	if k.Name == "paste_end" {
		a.ui.pasting = false
		if a.ui.page == pageFeed && a.ui.majorMode == "insert" {
			a.saveComposerDraft()
		}
		return
	}

	if a.prototypeLive() {
		a.handlePrototypeKey(k)
		return
	}

	switch a.ui.overlay {
	case overlayCopyMode:
		a.handleCopyModeKey(k)
		return
	case overlayCard:
		a.handleCardModalKey(k)
		return
	case overlaySummary:
		a.handleSummaryModalKey(k)
		return
	case overlayToday:
		a.handleTodayModalKey(k)
		return
	case overlayAbout:
		a.handleAboutModalKey(k)
		return
	}

	mode := a.inputMode()
	if mode != "normal" {
		if k.Name == "esc" {
			cancel := mode == "picker" && (a.ui.vimCount > 0 || a.keymap.Pending() != "")
			a.resetPrefixes()
			if cancel {
				return
			}
		} else if a.resolveKey(k) {
			return
		}
		if mode == "insert" && k.Rune != 0 {
			if buf := a.inputBuffer(); buf != nil {
				// Only pass literal text. A disabled binding must stay disabled.
				buf.HandleReadline(keymap.Key{Rune: k.Rune})
				a.afterInput(buf)
			}
			return
		}
	}
	// 2. Overlay input mode
	if a.ui.overlay != overlayNone {
		a.handleOverlayKey(k)
		return
	}

	// 3. Inline search filter mode (full GNU Readline editing)
	if a.ui.searchEditing {
		sbuf := a.activeSearchBuf()
		switch k.Name {
		case "esc":
			a.ui.searchEditing = false
			sbuf.Clear()
		case "enter":
			if a.ui.pasting {
				sbuf.InsertText(" ")
			} else {
				a.ui.searchEditing = false
			}
		}
		return
	}

	if a.ui.composingTask != "" {
		a.hubInput(k)
		return
	}
	// 4. Inline Outliner Task Editing ([4] Tasks) — full GNU Readline!
	if a.ui.taskEditing && a.ui.majorMode == "insert" {
		a.handleTaskEditKey(k)
		return
	}

	// 4b. Inline Question Answer Editing on [8] Questions — full GNU Readline + Tab next Q!
	if a.ui.page == pageQuestions && a.ui.qEditing && a.ui.majorMode == "insert" {
		a.handleQuestionEditKey(k)
		return
	}

	// 5. Feed Prompt Composer Vim INSERT mode (full GNU Readline editing + history + draft autosave)
	if a.ui.majorMode == "insert" && a.ui.page == pageFeed {
		switch k.Name {
		case "esc":
			a.ui.majorMode = "normal"
			a.ui.composerBuf.ClampNormal()
			a.saveComposerDraft()
		case "alt+enter", "shift+enter", "ctrl+j":
			a.ui.composerBuf.InsertText("\n")
			a.saveComposerDraft()
		case "enter":
			if a.ui.pasting {
				a.ui.composerBuf.InsertText("\n")
				return
			}
			a.submitFeedPrompt()
			a.ui.majorMode = "normal"
		case "ctrl+s":
			a.submitFeedPrompt()
			a.ui.majorMode = "normal"
		}
		return
	}
	// 6. Normal mode Vim motions + data-driven keymap resolver
	a.handleNormalKey(k)
}

func (a *App) handleTerminalKey(k keymap.Key) {
	var pane mux.PaneInfo
	found := false
	if a.ui.activeTermPaneID != "" && a.mux != nil {
		if p, ok := a.mux.Get(a.ui.activeTermPaneID); ok {
			pane = a.enrichPaneInfo(p)
			found = true
		}
	}
	if !found && a.mux != nil {
		panes := a.visibleWorkspacePanes()
		if len(panes) == 0 {
			panes = a.mux.List()
		}
		if len(panes) > 0 {
			pane = a.enrichPaneInfo(panes[clampIdx(a.ui.agentIdx, len(panes))])
			found = true
		}
	}
	if !found {
		a.ui.activeTermPaneID = ""
		a.ui.majorMode = "normal"
		a.ui.leaderPending = false
		return
	}

	if a.ui.leaderPending {
		a.ui.leaderPending = false
		switch k.Name {
		case "d", "esc":
			a.ui.majorMode = "normal"
			a.ui.activeTermPaneID = ""
			a.resetPrefixes()
			a.setStatus("Detached from "+pane.Title, false)
			return
		case "z":
			// Live pane zoom/unzoom toggle (`ctrl+a z`) stays attached in live terminal mode!
			if a.ui.overlay == overlayCard {
				a.ui.cardModalZoom = !a.ui.cardModalZoom
				a.setStatus(fmt.Sprintf("Live modal zoom=%v (ctrl+a z toggle · ctrl+a d detach)", a.ui.cardModalZoom), false)
			} else {
				a.ui.agentZoom = !a.ui.agentZoom
				a.setStatus(fmt.Sprintf("Live pane zoom=%v (ctrl+a z toggle · ctrl+a d detach)", a.ui.agentZoom), false)
			}
			return
		case "[":
			// Enter tmux/Vim terminal copy mode from live PTY (returns to live PTY on exit).
			a.openCopyMode(pane.ID, true, a.ui.overlay == overlayCard)
			return
		case "ctrl+a":
			_ = a.mux.Write(pane.ID, []byte{0x01})
			return
		default:
			// Universal leader fallthrough: evaluate key as if in outside normal mode!
			a.ui.majorMode = "normal"
			a.ui.activeTermPaneID = ""
			a.handleNormalKey(k)
			if a.ui.page == pageAgents && a.ui.overlay == overlayNone {
				// Stay detached if user switched page/opened overlay; otherwise stay normal or let them reattach.
			}
			return
		}
	}

	if k.Name == "ctrl+a" {
		a.ui.leaderPending = true
		return
	}
	if len(k.Raw) > 0 {
		_ = a.mux.Write(pane.ID, k.Raw)
	}
	a.trackLiveTerminalTurnInput(pane, k)
}

// trackLiveTerminalTurnInput mirrors submitted prompts/commands typed directly
// inside a live PTY into Feed turn records so Feed stays live even when the user
// interacts directly with the terminal instead of the Feed composer.
func (a *App) trackLiveTerminalTurnInput(pane mux.PaneInfo, k keymap.Key) {
	if a.store == nil || pane.ID == "" {
		return
	}
	if a.ui.termInputBuf == nil {
		a.ui.termInputBuf = map[string][]rune{}
	}
	buf := a.ui.termInputBuf[pane.ID]
	switch k.Name {
	case "enter":
		submitted := strings.TrimSpace(string(buf))
		delete(a.ui.termInputBuf, pane.ID)
		if len([]rune(submitted)) < 2 {
			return
		}
		props := map[string]any{
			"title":   truncateTitle(submitted, 64),
			"prompt":  submitted,
			"status":  "working",
			"harness": cmp.Or(pane.Harness, "shell"),
			"paneId":  pane.ID,
			"unread":  true,
		}
		if pane.TaskID != "" {
			props["taskId"] = pane.TaskID
		}
		if tr, err := a.store.Create(context.Background(), "turn", "", props); err == nil {
			if a.ui.feedPaneTurnIdx == nil {
				a.ui.feedPaneTurnIdx = map[string]int{}
			}
			a.ui.feedPaneTurnIdx[pane.ID] = 0
			if a.ui.overlay == overlayCard && a.ui.cardModalRef.Kind == "turn" {
				a.ui.cardModalRef = tr.Ref()
			}
		}
		return
	case "backspace":
		if len(buf) > 0 {
			a.ui.termInputBuf[pane.ID] = buf[:len(buf)-1]
		}
		return
	case "ctrl+u", "ctrl+c", "esc":
		delete(a.ui.termInputBuf, pane.ID)
		return
	case "ctrl+w":
		for len(buf) > 0 && (buf[len(buf)-1] == ' ' || buf[len(buf)-1] == '\t') {
			buf = buf[:len(buf)-1]
		}
		for len(buf) > 0 && buf[len(buf)-1] != ' ' && buf[len(buf)-1] != '\t' {
			buf = buf[:len(buf)-1]
		}
		a.ui.termInputBuf[pane.ID] = buf
		return
	}
	if k.Rune != 0 && !strings.HasPrefix(k.Name, "ctrl+") && !strings.HasPrefix(k.Name, "alt+") {
		a.ui.termInputBuf[pane.ID] = append(buf, k.Rune)
		return
	}
	if len(k.Raw) > 0 && k.Raw[0] >= 0x20 && !strings.ContainsRune(string(k.Raw), '\x1b') {
		for _, r := range string(k.Raw) {
			if r >= 0x20 && r != 0x7f {
				buf = append(buf, r)
			}
		}
		a.ui.termInputBuf[pane.ID] = buf
	}
}

func (a *App) handleNormalKey(k keymap.Key) {
	if a.ui.page == pageDiff {
		if a.handleDiffPageKey(k) {
			return
		}
	}
	// Esc clears any in-progress count, window prefix, or chord prefix first;
	// if none were pending, it clears an active page-local `/` search filter.
	if k.Name == "esc" {
		hadPrefix := a.ui.vimCount > 0 || a.ui.winPrefixPending || a.keymap.Pending() != ""
		a.resetPrefixes()
		if !hadPrefix && a.ui.dots.HasFocus() {
			a.ui.dots.ClearFocus()
			a.setStatus("Cleared dot focus", false)
			return
		}
		if !hadPrefix && a.activeSearchBuf().Len() > 0 {
			a.activeSearchBuf().Clear()
			a.setStatus("Cleared filter", false)
		} else if !hadPrefix && a.hubFocused() {
			a.ui.taskHubFocus = false
		}
		return
	}

	// Vim window switching: ctrl+w w / ctrl+w h / ctrl+w l cycles Main <-> Split / Sidebars.
	if a.ui.winPrefixPending {
		a.ui.winPrefixPending = false
		if a.ui.page == pageTasks {
			switch k.Name {
			case "h", "left":
				if a.ui.taskHubFocus {
					a.moveColumn(-1)
					return
				}
			case "l", "right":
				a.moveColumn(1)
				return
			case "ctrl+w", "w":
				if !a.ui.taskHubFocus && a.hubSplit() {
					a.moveColumn(1)
					return
				}
				a.ui.taskHubFocus = false
			}
		}
		switch k.Name {
		case "w", "ctrl+w":
			if a.ui.page == pageAgents && !a.ui.agentContextFocus {
				a.ui.agentContextFocus = true
			} else {
				a.ui.agentContextFocus = false
			}
			a.setStatus(a.focusPaneLabel(), false)
			return
		case "h", "left":
			if a.ui.page == pageAgents && a.ui.agentContextFocus {
				a.ui.agentContextFocus = false
				a.setStatus("Focus -> Agents Terminals", false)
			} else if a.ui.page == pageQuestions && !a.ui.qSidebarFocus {
				a.ui.qSidebarFocus = true
				a.setStatus("Focus -> Question Groups", false)
			}
			return
		case "l", "right":
			if a.ui.page == pageQuestions && a.ui.qSidebarFocus {
				a.ui.qSidebarFocus = false
				a.setStatus("Focus -> Question Group Sheet", false)
			} else if a.ui.page == pageAgents {
				a.ui.agentContextFocus = true
				a.setStatus("Focus -> Pane Context & Artifacts", false)
			}
			return
		}
		return
	}
	if k.Name == "ctrl+w" {
		a.ui.vimCount = 0
		a.ui.winPrefixPending = true
		return
	}
	if a.hubFocused() && a.keymap.Pending() == "" {
		switch k.Name {
		case "tab", "backtab":
			delta := 1
			if k.Name == "backtab" {
				delta = -1
			}
			a.ui.taskHubTab = cycle(a.ui.taskHubTab, delta, len(taskTabs))
			a.ui.taskHubIdx = 0
			a.resetPrefixes()
			return
		case "enter", "space":
			a.activateHubRow()
			return
		}
	}
	if k.Name == "backtab" {
		if a.taskFocusActive() {
			a.ui.vimCount = 0
			a.indentTaskInPlace(true)
			return
		}
	}

	if a.keymap.Pending() == "" {
		if k.Name == "enter" && a.ui.dots.HasFocus() {
			a.resolveKey(k)
			return
		}
		// Effortless Outliner Task Editing in [4] Tasks
		// Keep `a` free so `minor.task`'s `task.dispatch_agent` works consistently as shown in Inspector!
		if a.taskFocusActive() {
			switch k.Name {
			case "i", "A", "enter":
				a.ui.vimCount = 0
				a.startTaskEdit(k.Name)
				return
			case "o":
				a.ui.vimCount = 0
				a.insertTaskRelative(false)
				return
			case "O":
				a.ui.vimCount = 0
				a.insertTaskRelative(true)
				return
			}
		}

		if a.ui.page == pagePipelines && a.ui.pipeFocusSteps {
			var selPipeID string
			if len(a.ui.cache.pipelines) > 0 {
				selPipeID = a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))].ID
			}
			switch k.Name {
			case "o":
				a.ui.vimCount = 0
				a.openAddStepDialog()
				return
			case "J":
				a.ui.vimCount = 0
				if rec, ok := a.focusedRecord(); ok && rec.Kind == "step" {
					a.runAction("step.move", map[string]any{"id": rec.ID, "direction": "down", "pipelineId": selPipeID})
					a.moveCursor(1)
				}
				return
			case "K":
				a.ui.vimCount = 0
				if rec, ok := a.focusedRecord(); ok && rec.Kind == "step" {
					a.runAction("step.move", map[string]any{"id": rec.ID, "direction": "up", "pipelineId": selPipeID})
					a.moveCursor(-1)
				}
				return
			}
		}

		if a.ui.page == pageQuestions {
			if a.handleQuestionsNormalKey(k) {
				return
			}
		}

		if a.ui.page == pageToday {
			if a.handleTodayPageKey(k) {
				return
			}
		}

		if a.ui.page == pageFocus {
			switch k.Name {
			case "f":
				next := a.cycleFocusFilter()
				a.setStatus("Focus filter -> "+next, false)
				return
			case "R":
				a.runAction("summary.refresh", nil)
				return
			case "space":
				if rec, ok := a.focusedRecord(); ok {
					a.openSummaryModal(rec)
					return
				}
			}
		}

		if a.ui.page == pageTasks {
			switch k.Name {
			case "Y":
				a.ui.taskTodayOnly = !a.ui.taskTodayOnly
				a.ui.taskIdx = 0
				if a.ui.taskTodayOnly {
					a.setStatus("Tasks filtered to Today ("+cmp.Or(a.ui.taskTodayDate, todayISO())+")", false)
				} else {
					a.setStatus("Tasks Today filter cleared", false)
				}
				return
			case "E":
				if tk, ok := a.hubTask(); ok {
					a.toggleHubSectionExpand(tk)
					return
				}
			case "space":
				if a.hubFocused() && a.ui.taskHubTab == 0 {
					if rec, ok := a.focusedRecord(); ok && rec.Kind != "turn" {
						if tk, hasTk := a.hubTask(); hasTk {
							a.toggleHubSectionExpand(tk)
							return
						}
					}
				}
			}
		}

		// Horizontal & word Vim motions on Feed composer buffer when in NORMAL mode.
		// Keep `e` free so `record.set` works consistently on EVERY page!
		// Collapsed Feed cards never show PTY previews; expand (`space`) to attach live PTY.
		if a.ui.page == pageFeed {
			switch k.Name {
			case "i", "a", "A", "C", "D", "x", "u", "w", "b":
				cnt := a.takeVimCount(1)
				if consumed, enterIns := a.ui.composerBuf.HandleVimMotion(k.Name, cnt); consumed {
					if enterIns {
						a.ui.majorMode = "insert"
					}
					a.saveComposerDraft()
					return
				}
			}
		}

		switch k.Name {
		case "w":
			a.moveCursor(a.takeVimCount(1) * 3)
			return
		case "b":
			a.moveCursor(-a.takeVimCount(1) * 3)
			return
		case "tab":
			a.ui.vimCount = 0
			if a.taskFocusActive() {
				a.indentTaskInPlace(false)
			} else if a.ui.page == pageFeed {
				a.openTaskPickerForFeed()
			} else if a.ui.page == pagePipelines {
				a.ui.pipeFocusSteps = !a.ui.pipeFocusSteps
				a.setStatus(fmt.Sprintf("Pipelines focus -> steps=%v", a.ui.pipeFocusSteps), false)
			} else if a.ui.page == pageData {
				a.ui.dataSidebar = !a.ui.dataSidebar
			} else if a.ui.page == pageConfig {
				a.ui.cfgTabIdx = (a.ui.cfgTabIdx + 1) % 7
				a.ui.cfgRowIdx = 0
			} else if a.ui.page == pageAgents {
				a.moveCursor(1)
			}
			return
		case "backspace", "ctrl+o", "alt+o", "ctrl+shift+o":
			a.ui.vimCount = 0
			if a.ui.page == pageShow {
				a.popRecordShow()
				return
			}
			if k.Name != "backspace" {
				a.navBack()
				return
			}
		case "alt+i", "ctrl+shift+i":
			a.ui.vimCount = 0
			a.navForward()
			return
		case "enter":
			a.ui.vimCount = 0
			if a.ui.page == pageShow {
				a.activateShowRow()
				return
			}
			if a.ui.page == pageFocus {
				if rec, ok := a.focusedRecord(); ok {
					a.deepLinkRecord(rec)
				}
				return
			}
			if a.ui.page == pageSchedules {
				if rec, ok := a.focusedRecord(); ok {
					a.openRecordForm(rec)
				}
				return
			}
			if a.ui.page == pageFeed {
				a.toggleFeedExpand()
				return
			}
			if a.ui.page == pageConfig {
				a.activateConfigRow()
				return
			}
			if a.ui.page == pageData {
				if a.ui.dataSidebar {
					a.ui.dataSidebar = false
				} else if rec, ok := a.focusedRecord(); ok {
					if rec.Kind == "page" {
						a.openCustomPage(rec.ID)
					} else {
						a.openRecordShow(rec.Ref())
					}
				}
				return
			}
		}
	}

	a.resolveKey(k)
}

func (a *App) executeBoundAction(actionID string, staticArgs map[string]any) {
	if a.hubAction(actionID, staticArgs) {
		return
	}
	rec, ok := a.focusedRecord()
	a.executeActionForTarget(actionID, staticArgs, rec, ok)
}

func (a *App) executeActionForTarget(actionID string, staticArgs map[string]any, rec domain.Record, ok bool) {
	args := map[string]any{}
	for k, v := range staticArgs {
		args[k] = v
	}
	if ok {
		spec, hasSpec := a.catalog.Get(actionID)
		nounMatches := !hasSpec || spec.Noun == "" || spec.Noun == "record" || spec.Noun == "relation" || spec.Noun == rec.Kind ||
			(spec.Noun == "slack" && rec.Kind == "slack_message")
		if nounMatches {
			if _, has := args["id"]; !has {
				args["id"] = rec.ID
			}
			if _, has := args["kind"]; !has {
				args["kind"] = rec.Kind
			}
		}
	}

	// Interactive prompt forms for actions that benefit from quick text entry
	switch actionID {
	case "record.show":
		if k, id := domain.FormatValue(args["kind"]), domain.FormatValue(args["id"]); k != "" && id != "" {
			a.openRecordShow(domain.Ref{Kind: k, ID: id})
			return
		}
		if !ok {
			a.setStatus("No focused record to show", true)
			return
		}
		a.openRecordShow(rec.Ref())
		return

	case "relation.add":
		if !ok {
			a.setStatus("No focused record to relate", true)
			return
		}
		a.openRelatePicker(rec)
		return

	case "record.restore":
		if rec, ok := a.focusedRecord(); ok && rec.BoolProp("archived") {
			a.runAction("record.restore", map[string]any{"kind": rec.Kind, "id": rec.ID})
			return
		}
		a.openRestorePicker()
		return

	case "record.set":
		if !ok {
			a.pickRecord()
			return
		}
		a.openRecordForm(rec)
		return

	case "tag.set":
		if !ok {
			a.setStatus("No focused record to tag", true)
			return
		}
		a.openTagMultiPicker(rec)
		return

	case "project.assign":
		if !ok {
			a.setStatus("No focused record to assign to projects", true)
			return
		}
		a.openProjectAssignPicker(rec)
		return

	case "project.items":
		if !ok || rec.Kind != "project" {
			a.openProjectFilterPicker()
			return
		}
		a.ui.activeProjectFilter = rec.ID
		a.ui.cache.epoch = -1
		a.refreshCacheIfNeeded()
		a.ui.page = pageTasks
		icon, _, _ := a.projectVisual(rec, a.ui.cache.palette)
		a.setStatus("Scoped to "+icon+" "+rec.Title()+" (g @ to clear)", false)
		return

	case "context.attach":
		a.openContextAttachPicker(rec, ok)
		return

	case "tag.records":
		if !ok || rec.Kind != "tag" {
			a.openTagFilterPicker()
			return
		}
		name := rec.StringProp("name")
		if name == "" {
			name = rec.Title()
		}
		a.ui.activeTagFilter = name
		a.ui.cache.epoch = -1
		a.refreshCacheIfNeeded()
		a.ui.page = pageTasks
		a.setStatus("Filtered by #"+name+" (g # to clear)", false)
		return

	case "tag.run_action":
		if !ok || rec.Kind != "tag" {
			a.setStatus("Focus a tag record to run tag actions", true)
			return
		}
		a.openTagRunActionPicker(rec)
		return

	case "record.create":
		kind := "task"
		if a.ui.page == pageData {
			kind = a.selectedDataKind()
		} else if a.ui.page == pageAgents {
			a.openSpawnDialog()
			return
		} else if a.ui.page == pagePipelines {
			if a.ui.pipeFocusSteps {
				a.openAddStepDialog()
				return
			}
			kind = "pipeline"
		}
		a.createForm(kind)
		return
	case "pane.pick_layout":
		if l := domain.FormatValue(args["layout"]); l != "" {
			a.ui.muxLayout = l
			a.ui.agentZoom = false
			a.runAction("record.set", map[string]any{"kind": "setting", "id": "mux.layout", "key": "value", "value": l})
			a.setStatus("Mux layout -> "+l, false)
			return
		}
		a.openLayoutPicker()
		return
	case "pane.pick":
		if id := domain.FormatValue(args["id"]); id != "" {
			a.jumpToPane(id)
			return
		}
		a.openLivePanePicker()
		return
	case "command.pick":
		a.openStarredCommandsPicker()
		return
	case "record.copy":
		if !ok {
			a.setStatus("Nothing focused to copy", false)
			return
		}
		cloned := rec.Clone()
		a.ui.yankRec = &cloned
		a.ui.yankText = dispatch.RecordCopyText(rec)
		a.runAction("record.copy", map[string]any{"kind": rec.Kind, "id": rec.ID})
		return
	case "record.paste":
		// On Feed, `p` pastes yanked or clipboard text directly into the composer buffer.
		if a.ui.page == pageFeed {
			txt := a.ui.yankText
			if txt == "" {
				txt = dispatch.ReadClipboard()
			}
			if strings.TrimSpace(txt) == "" {
				a.setStatus("Nothing copied (use yy to copy first)", false)
				return
			}
			a.ui.composerBuf.InsertText(txt)
			a.saveComposerDraft()
			a.setStatus("Pasted into Feed composer", false)
			return
		}
		// Paste yanked record (cloning below the focused task when pasting a task).
		if a.ui.yankRec != nil && a.ui.yankRec.Kind != "pane" && a.ui.yankRec.Kind != "turn" {
			callArgs := map[string]any{
				"kind": a.ui.yankRec.Kind,
				"id":   a.ui.yankRec.ID,
			}
			if a.ui.yankRec.Kind == "task" && ok && rec.Kind == "task" {
				callArgs["afterId"] = rec.ID
			}
			res, err := a.dispatcher.Execute(context.Background(), "record.paste", callArgs)
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.ui.cache.epoch = -1
			a.refreshCacheIfNeeded()
			if pasted, okP := res.Data.(domain.Record); okP && pasted.Kind == "task" {
				if td := a.activeTodayFilterDate(); td != "" {
					_, _ = a.store.Patch(context.Background(), pasted.Ref(), map[string]any{
						"todayDate":    td,
						"todayHistory": []string{td},
					})
					a.ui.cache.epoch = -1
					a.refreshCacheIfNeeded()
				}
				for i, tk := range a.visibleTasks() {
					if tk.ID == pasted.ID {
						a.ui.taskIdx = i
						break
					}
				}
			}
			a.setStatus(res.Message, false)
			return
		}
		// Fallback: paste yanked text or OS clipboard text as a new task when on Tasks.
		txt := strings.TrimSpace(a.ui.yankText)
		if txt == "" {
			txt = strings.TrimSpace(dispatch.ReadClipboard())
		}
		if txt != "" && (a.ui.page == pageTasks || a.tasksModalOpen()) {
			callArgs := map[string]any{"kind": "task", "text": txt}
			if ok && rec.Kind == "task" {
				callArgs["afterId"] = rec.ID
			}
			res, err := a.dispatcher.Execute(context.Background(), "record.paste", callArgs)
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.ui.cache.epoch = -1
			a.refreshCacheIfNeeded()
			if pasted, okP := res.Data.(domain.Record); okP {
				if td := a.activeTodayFilterDate(); td != "" {
					_, _ = a.store.Patch(context.Background(), pasted.Ref(), map[string]any{
						"todayDate":    td,
						"todayHistory": []string{td},
					})
					a.ui.cache.epoch = -1
					a.refreshCacheIfNeeded()
				}
				for i, tk := range a.visibleTasks() {
					if tk.ID == pasted.ID {
						a.ui.taskIdx = i
						break
					}
				}
			}
			a.setStatus(res.Message, false)
			return
		}
		a.setStatus("Nothing copied (use yy to copy first)", false)
		return
	case "command.run":
		id := strings.TrimSpace(domain.FormatValue(args["id"]))
		if id == "" && ok && rec.Kind == "command" {
			id = rec.ID
		}
		if id != "" {
			callArgs := map[string]any{"id": id}
			if cwd := strings.TrimSpace(domain.FormatValue(args["cwd"])); cwd != "" {
				callArgs["cwd"] = cwd
			}
			if tid := strings.TrimSpace(domain.FormatValue(args["taskId"])); tid != "" {
				callArgs["taskId"] = tid
			}
			if pid := strings.TrimSpace(domain.FormatValue(args["parentId"])); pid != "" {
				callArgs["parentId"] = pid
			}
			label := id
			if ok && rec.Kind == "command" && rec.ID == id {
				label = rec.Title()
			}
			a.launchAndFocusShellPane("command.run", callArgs, label)
			return
		}
	case "ui.theme.pick":
		if th := domain.FormatValue(args["theme"]); th != "" {
			a.runAction("ui.theme.pick", map[string]any{"theme": th})
			return
		}
		a.openThemePicker()
		return
	case "ui.page.pick":
		if pg := domain.FormatValue(args["page"]); pg != "" {
			a.runAction("ui.page.goto", map[string]any{"page": pg})
			return
		}
		a.openPageJumpPicker()
		return
	case "task.pick_status":
		if !ok || rec.Kind != "task" {
			a.setStatus("Focus a task to pick its status", true)
			return
		}
		if st := domain.FormatValue(args["status"]); st != "" {
			a.runAction("task.pick_status", map[string]any{"id": rec.ID, "status": st})
			return
		}
		a.openTaskStatusPicker(rec)
		return
	case "task.pick_priority":
		if !ok || rec.Kind != "task" {
			a.setStatus("Focus a task to pick its priority", true)
			return
		}
		if pr := domain.FormatValue(args["priority"]); pr != "" {
			a.runAction("task.pick_priority", map[string]any{"id": rec.ID, "priority": pr})
			return
		}
		a.openTaskPriorityPicker(rec)
		return
	case "pomodoro.pick":
		if st := domain.FormatValue(args["state"]); st != "" {
			a.runAction("pomodoro.pick", args)
			return
		}
		a.openPomodoroPicker()
		return
	case "task.indent", "task.outdent":
		if a.ui.dots.HasFocus() && rec.Ref() != a.ui.dots.Owner() {
			a.runAction(actionID, args)
			return
		}
		a.indentTaskInPlace(actionID == "task.outdent")
		return

	case "pipeline.attach_step":
		if len(a.ui.cache.pipelines) == 0 {
			a.setStatus("No pipelines available", true)
			return
		}
		selPipe := a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))]
		a.openAttachStepPicker(selPipe)
		return
	case "pipeline.detach_step":
		if len(a.ui.cache.pipelines) == 0 {
			return
		}
		selPipe := a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))]
		if ok && rec.Kind == "step" {
			a.runAction("pipeline.detach_step", map[string]any{"pipelineId": selPipe.ID, "stepId": rec.ID})
		}
		return
	case "pipeline.pick":
		if id := domain.FormatValue(args["id"]); id != "" {
			for i, pl := range a.ui.cache.pipelines {
				if pl.ID == id {
					a.ui.page = pagePipelines
					a.ui.pipeIdx = i
					a.setStatus("Pipeline -> "+pl.Title(), false)
					return
				}
			}
		}
		a.openPipelineJumpPicker()
		return
	case "noun.define":
		a.actionForm(actionID, nil)
		return
	case "link.attach_task":
		if ok && rec.Kind == "link" {
			a.openPicker("Attach to task", "Choose task (or type new task title to create & assign)", a.taskPickerItems(false), func(it pickerItem) { a.runAction(actionID, map[string]any{"id": rec.ID, "taskId": it.id}) })
			a.enablePickerCreate("task")
			return
		}
	case "pane.spawn":
		a.openSpawnDialog()
		return

	case "pane.run_shell":
		if strings.TrimSpace(domain.FormatValue(args["command"])) == "" {
			a.openRunShellDialog()
			return
		}

	case "pane.copy_mode":
		pid := strings.TrimSpace(domain.FormatValue(args["id"]))
		a.openCopyMode(pid, a.ui.majorMode == "terminal", a.ui.overlay == overlayCard)
		return

	case "page.open":
		pid := strings.TrimSpace(domain.FormatValue(args["id"]))
		if pid == "" && ok && rec.Kind == "page" {
			pid = rec.ID
		}
		if pid != "" {
			a.openCustomPage(pid)
			return
		}
		a.openCustomPagesPicker()
		return

	case "pane.send":
		if !ok {
			return
		}
		a.openInputDialog("Prompt Pane "+rec.Title(), "Enter prompt to send to live PTY", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("pane.send", map[string]any{"id": rec.ID, "text": val})
		})
		return

	case "pane.assign_task":
		if !ok || rec.Kind != "pane" {
			return
		}
		a.openPicker("Assign Task to "+rec.Title(), "Fuzzy search tasks (or type new task title to create & assign)", a.taskPickerItems(false), func(it pickerItem) {
			a.runAction("pane.assign_task", map[string]any{"id": rec.ID, "taskId": it.id})
		})
		a.enablePickerCreate("task")
		return

	case "turn.reply":
		if domain.FormatValue(args["text"]) == "" && ok && rec.Kind == "turn" {
			a.startFeedReply(rec)
			return
		}

	case "question.answer":
		if !ok || rec.Kind != "question" {
			return
		}
		a.answerQuestion(rec)
		return
	case "task.add_subtask":
		if !ok || rec.Kind != "task" {
			return
		}
		a.openInputDialog("Add Subtask under "+rec.Title(), "Enter subtask title", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			callArgs := map[string]any{"id": rec.ID, "title": val}
			if td := a.activeTodayFilterDate(); td != "" {
				callArgs["todayDate"] = td
			}
			a.runAction("task.add_subtask", callArgs)
		})
		return

	case "task.run_pipeline":
		if !ok || rec.Kind != "task" {
			return
		}
		pipes := a.ui.cache.pipelines
		items := make([]pickerItem, 0, len(pipes))
		for _, p := range pipes {
			steps := pipeline.LoadSteps(context.Background(), a.store, p)
			items = append(items, pickerItem{
				id:     p.ID,
				label:  p.Title(),
				badge:  fmt.Sprintf("%d steps", len(steps)),
				detail: truncateTitle(p.StringProp("description"), 56),
				color:  "cyan",
			})
		}
		taskID := rec.ID
		taskTitle := rec.Title()
		a.openPicker("Run Pipeline on "+truncateTitle(taskTitle, 32), "Fuzzy search reusable pipelines (or type new name to create & run)", items, func(chosen pickerItem) {
			a.pipeline.RunAsyncForTask(chosen.id, taskID)
			a.ui.page = pagePipelines
			a.setStatus("Started "+chosen.label+" on "+truncateTitle(taskTitle, 28), false)
		})
		a.enablePickerCreate("pipeline")
		return

	case "pipeline.run":
		if id, ok := args["id"].(string); ok && id != "" {
			taskID, _ := args["taskId"].(string)
			a.pipeline.RunAsyncForTask(id, taskID)
			a.setStatus("Started pipeline "+id+" asynchronously", false)
			return
		}

	case "pipeline.advance", "pipeline.cancel", "pipeline.open_pane":
		if _, hasRun := args["runId"]; !hasRun {
			runs := a.runsForSelectedPipeline()
			if len(runs) > 0 {
				sel := runs[clampIdx(a.ui.pipeRunIdx, len(runs))]
				if args == nil {
					args = map[string]any{}
				}
				args["runId"] = sel.ID
			}
		}
		if actionID == "pipeline.open_pane" {
			res, err := a.dispatcher.Execute(context.Background(), actionID, args)
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			if data, ok := res.Data.(map[string]any); ok {
				if pid, ok := data["paneId"].(string); ok && pid != "" {
					for i, p := range a.mux.List() {
						if p.ID == pid {
							a.ui.agentIdx = i
							break
						}
					}
				}
			}
			a.ui.page = pageAgents
			a.setStatus(res.Message, false)
			return
		}
	}

	if sp, ok := a.catalog.Get(actionID); ok && needsInput(sp, args) {
		a.actionForm(actionID, args)
		return
	}
	a.confirmOrRunAction(actionID, args)
}

func (a *App) openSpawnDialog() {
	var preset map[string]any
	if rec, ok := a.focusedRecord(); ok {
		parentPaneID := ""
		switch rec.Kind {
		case "pane":
			parentPaneID = rec.ID
		case "turn":
			parentPaneID = rec.StringProp("paneId")
		}
		if parentPaneID != "" {
			preset = map[string]any{"parentId": parentPaneID}
			if tid := rec.StringProp("taskId"); tid != "" {
				preset["taskId"] = tid
			}
		}
	}
	a.actionForm("pane.spawn", preset)
}

func (a *App) shellContextDefaults() (taskID, parentID, cwd string) {
	if rec, ok := a.focusedRecord(); ok {
		switch rec.Kind {
		case "task":
			taskID = rec.ID
		case "pane":
			parentID = rec.ID
			taskID = rec.StringProp("taskId")
			cwd = rec.StringProp("cwd")
		case "turn":
			parentID = rec.StringProp("paneId")
			taskID = rec.StringProp("taskId")
		default:
			taskID = rec.StringProp("taskId")
		}
	}
	return taskID, parentID, cwd
}

func (a *App) launchAndFocusShellPane(actionID string, callArgs map[string]any, statusLabel string) {
	res, err := a.dispatcher.Execute(context.Background(), actionID, callArgs)
	if err != nil {
		a.setStatus("Shell command failed: "+err.Error(), true)
		return
	}
	a.ui.cache.epoch = -1
	a.refreshCacheIfNeeded()
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		panes := a.visibleWorkspacePanes()
		if len(panes) == 0 && a.mux != nil {
			panes = a.mux.List()
		}
		for i, p := range panes {
			if p.ID == rec.ID {
				a.ui.agentIdx = i
				break
			}
		}
	}
	if a.ui.page != pageAgents {
		a.pushNavHistory()
		a.ui.page = pageAgents
	}
	a.ui.agentContextFocus = false
	a.setStatus("Running in new zsh: "+truncateTitle(statusLabel, 48), false)
}

func (a *App) openRunShellDialog() {
	taskID, parentID, cwd := a.shellContextDefaults()
	a.openInputDialog("Run Shell Command", "Type a CLI command · Enter opens a new zsh shell & runs it · Esc cancel", "", func(val string) {
		cmdText := strings.TrimSpace(val)
		if cmdText == "" {
			a.setStatus("No command entered", false)
			return
		}
		callArgs := map[string]any{"command": cmdText}
		if taskID != "" {
			callArgs["taskId"] = taskID
		}
		if parentID != "" {
			callArgs["parentId"] = parentID
		}
		if cwd != "" {
			callArgs["cwd"] = cwd
		}
		a.launchAndFocusShellPane("pane.run_shell", callArgs, cmdText)
	})
}

func (a *App) openStarredCommandsPicker() {
	taskID, parentID, cwd := a.shellContextDefaults()
	var items []pickerItem
	if a.store != nil {
		if recs, err := a.store.List(context.Background(), domain.Query{Kind: "command", Limit: 500}); err == nil {
			for _, rec := range recs {
				if rec.BoolProp("archived") || !rec.BoolProp("starred") {
					continue
				}
				detail := strings.TrimSpace(rec.StringProp("command"))
				if rcwd := strings.TrimSpace(rec.StringProp("cwd")); rcwd != "" {
					detail += " · " + rcwd
				}
				items = append(items, pickerItem{
					id:     rec.ID,
					label:  "★ " + rec.Title(),
					badge:  "zsh",
					detail: detail,
					color:  "emerald",
				})
			}
		}
	}
	items = append(items, pickerItem{
		id:     "__new__",
		label:  "+ Save new CLI command…",
		badge:  "new",
		detail: "Create a saved CLI command (star with * to show here)",
		color:  "cyan",
	})
	hint := "Choose a starred command · Enter opens a new zsh shell & runs it"
	if len(items) == 1 {
		hint = "No starred CLI commands yet · Enter to save one (or star any command with *)"
	}
	a.openPicker("Starred CLI Commands", hint, items, func(chosen pickerItem) {
		if chosen.id == "__new__" {
			preset := map[string]any{"starred": true}
			if taskID != "" {
				preset["taskId"] = taskID
			}
			if cwd != "" {
				preset["cwd"] = cwd
			}
			a.actionForm("command.create", preset)
			return
		}
		callArgs := map[string]any{"id": chosen.id}
		if taskID != "" {
			callArgs["taskId"] = taskID
		}
		if parentID != "" {
			callArgs["parentId"] = parentID
		}
		if cwd != "" {
			callArgs["cwd"] = cwd
		}
		a.launchAndFocusShellPane("command.run", callArgs, strings.TrimPrefix(chosen.label, "★ "))
	})
}
func (a *App) runAction(actionID string, args map[string]any) {
	res, err := a.dispatcher.Execute(context.Background(), actionID, args)
	if err != nil {
		a.setStatus(err.Error(), true)
		return
	}
	if actionID == "record.delete" || actionID == "pane.stop" {
		if id, ok := args["id"].(string); ok && id == a.ui.composerTgt {
			a.ui.composerTgt = ""
		}
		a.ui.agentIdx = clampIdx(a.ui.agentIdx, len(a.mux.List()))
	}
	if res.Message != "" {
		a.setStatus(res.Message, false)
	}
	if res.UIEffect == "focus_agents" {
		a.ui.page = pageAgents
	} else if res.UIEffect == "page.open" {
		if rec, ok := res.Data.(domain.Record); ok && rec.Kind == "page" && rec.ID != "" {
			a.openCustomPage(rec.ID)
		} else {
			a.openCustomPagesPicker()
		}
	}
}

func (a *App) handleUIAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
	case "dot.next", "dot.prev":
		if a.dotStyle() == domain.DotStyleOff {
			return dispatch.Result{Message: "Dots hidden · g D to change style"}, true, nil
		}
		if err := a.ui.dots.Error(); err != "" {
			return dispatch.Result{}, true, fmt.Errorf("dots unavailable: %s", err)
		}
		if a.ui.dots.IsLoading() {
			return dispatch.Result{Message: "Loading linked dots…"}, true, nil
		}
		delta := 1
		if actionID == "dot.prev" {
			delta = -1
		}
		if !a.ui.dots.Step(delta) {
			rec, _ := a.focusedRecord()
			return dispatch.Result{Message: "No linked dots on " + rec.Title()}, true, nil
		}
		a.setStatus("", false)
		return dispatch.Result{}, true, nil
	case "dot.clear":
		a.ui.dots.ClearFocus()
		return dispatch.Result{Message: "Cleared dot focus"}, true, nil
	case "dot.open":
		ref := domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])}
		if ref == (domain.Ref{}) {
			dot, ok := a.ui.dots.Focused()
			if !ok {
				return dispatch.Result{Message: "No focused dot"}, true, nil
			}
			ref = dot.Ref
		}
		return dispatch.Result{}, true, a.openDotTarget(ref)
	case "ui.prototype.show", "ui.prototype.live", "ui.prototype.reset", "ui.prototype.full":
		return a.handlePrototypeAction(actionID, args)
	case "ui.motion", "ui.readline":
		if err := a.dispatcher.ValidateUIInput(actionID, args); err != nil {
			return dispatch.Result{}, true, err
		}
		if actionID == "ui.motion" {
			a.applyMotion(domain.Record{Props: args})
		} else {
			a.applyReadline(domain.FormatValue(args["operation"]))
		}
		return dispatch.Result{}, true, nil
	case "ui.page.prev":
		a.stepPage(-1)
		return dispatch.Result{Message: "Page -> " + string(a.ui.page)}, true, nil
	case "ui.page.next":
		a.stepPage(1)
		return dispatch.Result{Message: "Page -> " + string(a.ui.page)}, true, nil
	case "ui.page.goto":
		target := strings.ToLower(domain.FormatValue(args["page"]))
		for _, p := range pageOrder {
			if string(p.id) == target || p.num == target {
				if a.ui.page != p.id {
					a.pushNavHistory()
				}
				a.ui.page = p.id
				return dispatch.Result{Message: "Page -> " + p.label}, true, nil
			}
		}
		return dispatch.Result{}, true, fmt.Errorf("unknown page %q", target)
	case "today.open_page":
		if a.ui.page != pageToday {
			a.pushNavHistory()
		}
		a.ui.page = pageToday
		return dispatch.Result{Message: "Page -> Today (" + a.activeTodayDate() + ")"}, true, nil
	case "today.open_modal":
		a.openTodayModal()
		return dispatch.Result{Message: "Opened Today modal"}, true, nil
	case "ui.page.schedules":
		if a.ui.page != pageSchedules {
			a.pushNavHistory()
		}
		a.ui.page = pageSchedules
		return dispatch.Result{Message: "Page -> Schedules & Background Monitor"}, true, nil
	case "ui.nav.back":
		a.navBack()
		return dispatch.Result{Message: "History back"}, true, nil
	case "ui.nav.forward":
		a.navForward()
		return dispatch.Result{Message: "History forward"}, true, nil
	case "ui.palette.open":
		a.ui.overlay = overlayPalette
		a.ui.overlayBuf.Clear()
		a.ui.overlayIdx = 0
		a.ui.overlayInsert = true
		return dispatch.Result{Message: "Opened command palette"}, true, nil
	case "ui.actions.open":
		a.ui.overlay = overlayActions
		a.ui.overlayBuf.Clear()
		a.ui.overlayIdx = 0
		a.ui.overlayInsert = true
		return dispatch.Result{Message: "Opened contextual actions"}, true, nil
	case "ui.help.open":
		a.ui.overlay = overlayHelp
		a.ui.overlayInsert = false
		a.ui.overlayIdx = 0
		return dispatch.Result{Message: "Opened contextual help"}, true, nil
	case "ui.inspector.toggle":
		a.ui.inspectorOpen = !a.ui.inspectorOpen
		return dispatch.Result{Message: fmt.Sprintf("Inspector=%v", a.ui.inspectorOpen)}, true, nil
	case "ui.inspector.pin":
		if unpin, _ := args["unpin"].(bool); unpin {
			a.ui.inspectorPinned = false
			a.ui.inspectorPinRef = domain.Ref{}
			return dispatch.Result{Message: "Inspector unpinned (following focus)"}, true, nil
		}
		if k, id := strings.TrimSpace(domain.FormatValue(args["kind"])), strings.TrimSpace(domain.FormatValue(args["id"])); k != "" && id != "" {
			a.ui.inspectorOpen = true
			a.ui.inspectorPinned = true
			a.ui.inspectorPinRef = domain.Ref{Kind: k, ID: id}
			return dispatch.Result{Message: fmt.Sprintf("Inspector pinned to %s:%s (g i unpin)", k, id)}, true, nil
		}
		if a.ui.inspectorPinned {
			a.ui.inspectorPinned = false
			a.ui.inspectorPinRef = domain.Ref{}
			return dispatch.Result{Message: "Inspector unpinned (following focus)"}, true, nil
		}
		rec, ok := a.focusedRecord()
		if !ok {
			return dispatch.Result{Message: "Nothing focused to pin in Inspector"}, true, nil
		}
		a.ui.inspectorOpen = true
		a.ui.inspectorPinned = true
		a.ui.inspectorPinRef = rec.Ref()
		return dispatch.Result{Message: "Inspector pinned to " + truncateTitle(rec.Title(), 36) + " (g i unpin)"}, true, nil
	case "ui.tasks_drawer.toggle":
		if a.tasksModalOpen() {
			a.closeTasksModal()
			return dispatch.Result{Message: "Tasks modal closed"}, true, nil
		}
		a.openTasksModal()
		return dispatch.Result{Message: "Tasks modal focused (o/O/enter edit · esc/T close)"}, true, nil
	case "ui.search.open":
		a.ui.searchEditing = true
		return dispatch.Result{Message: "Filter mode"}, true, nil
	case "ui.filter_tag":
		if tagArg, ok := args["tag"].(string); ok && strings.TrimSpace(tagArg) != "" {
			a.ui.activeTagFilter = domain.NormalizeTagName(tagArg)
			a.ui.cache.epoch = -1
			a.refreshCacheIfNeeded()
			return dispatch.Result{Message: "Filtered by #" + a.ui.activeTagFilter}, true, nil
		}
		a.openTagFilterPicker()
		return dispatch.Result{Message: "Tag filter picker"}, true, nil
	case "ui.filter_project":
		if projArg, ok := args["project"].(string); ok && strings.TrimSpace(projArg) != "" {
			a.ui.activeProjectFilter = strings.TrimSpace(projArg)
			a.ui.cache.epoch = -1
			a.refreshCacheIfNeeded()
			if proj, found := a.projectByID(a.ui.activeProjectFilter); found {
				icon, _, _ := a.projectVisual(proj, a.ui.cache.palette)
				return dispatch.Result{Message: "Scoped to " + icon + " " + proj.Title()}, true, nil
			}
			return dispatch.Result{Message: "Scoped to project " + a.ui.activeProjectFilter}, true, nil
		}
		a.openProjectFilterPicker()
		return dispatch.Result{Message: "Project filter picker"}, true, nil
	case "ui.filter_mode.cycle":
		if explicit := strings.TrimSpace(domain.FormatValue(args["mode"])); explicit != "" {
			next := a.setModalFilterMode(parseFilterMode(explicit))
			return dispatch.Result{Message: "Filter mode -> " + filterModeLabel(next)}, true, nil
		}
		if !a.isFilterableModalOpen() {
			return dispatch.Result{}, true, nil
		}
		next := a.cycleModalFilterMode()
		return dispatch.Result{Message: "Filter mode -> " + filterModeLabel(next)}, true, nil
	case "ui.quit":
		a.quit.Store(true)
		return dispatch.Result{Message: "Quitting bright"}, true, nil
	case "app.about":
		a.openAboutModal()
		return dispatch.Result{Message: "Opened About modal"}, true, nil
	case "app.upgrade":
		msg, err := a.triggerLocalUpgrade()
		return dispatch.Result{Message: msg}, true, err
	case "pane.attach":
		panes := a.visibleWorkspacePanes()
		if len(panes) == 0 && a.mux != nil {
			panes = a.mux.List()
		}
		if len(panes) == 0 {
			return dispatch.Result{}, true, fmt.Errorf("no live panes to attach (press n to spawn)")
		}
		target := panes[clampIdx(a.ui.agentIdx, len(panes))]
		if id := domain.FormatValue(args["id"]); id != "" {
			if p, ok := a.mux.Get(id); ok {
				target = p
			}
		}
		if a.ui.overlay != overlayCard && a.ui.page != pageFeed {
			a.ui.page = pageAgents
		}
		delete(a.ui.paneScrolls, target.ID)
		a.ui.activeTermPaneID = target.ID
		a.ui.majorMode = "terminal"
		return dispatch.Result{Message: "Attached live PTY " + target.Title + " (ctrl+a d to detach)"}, true, nil
	case "pane.detach":
		a.ui.majorMode = "normal"
		a.ui.activeTermPaneID = ""
		a.ui.leaderPending = false
		return dispatch.Result{Message: "Detached from live PTY"}, true, nil
	case "pane.cycle_view":
		if a.ui.overlay == overlayCard {
			next := a.cycleCardModalView()
			return dispatch.Result{Message: "Expanded pane view -> " + cardViewLabel(next)}, true, nil
		}
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "pane" {
			return dispatch.Result{}, true, fmt.Errorf("no focused pane")
		}
		next := a.cycleCardView(rec)
		return dispatch.Result{Message: "Pane view -> " + cardCollapsedViewLabel(next)}, true, nil
	case "pane.zoom":
		if a.ui.overlay == overlayCard {
			a.ui.cardModalZoom = !a.ui.cardModalZoom
			return dispatch.Result{Message: fmt.Sprintf("Expanded card zoom=%v", a.ui.cardModalZoom)}, true, nil
		}
		a.ui.agentZoom = !a.ui.agentZoom
		return dispatch.Result{Message: fmt.Sprintf("Pane zoom=%v", a.ui.agentZoom)}, true, nil
	case "pane.switch_workspace":
		a.openWorkspacePicker()
		return dispatch.Result{Message: "Workspace picker"}, true, nil
	case "pane.cycle_layout":
		layouts := []string{"grid", "columns", "stack", "focus"}
		next := layouts[0]
		for i, l := range layouts {
			if l == a.ui.muxLayout {
				next = layouts[(i+1)%len(layouts)]
				break
			}
		}
		a.ui.muxLayout = next
		return dispatch.Result{Message: "Mux layout -> " + next}, true, nil
	case "turn.cycle_view":
		if a.ui.overlay == overlayCard {
			next := a.cycleCardModalView()
			return dispatch.Result{Message: "Expanded card view -> " + cardViewLabel(next)}, true, nil
		}
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "turn" {
			return dispatch.Result{}, true, fmt.Errorf("no focused turn")
		}
		next := a.cycleCardView(rec)
		return dispatch.Result{Message: "Card view -> " + cardCollapsedViewLabel(next)}, true, nil
	case "turn.toggle_expand", "pane.toggle_expand":
		a.toggleFeedExpand()
		return dispatch.Result{Message: "Toggled expanded card modal"}, true, nil
	case "artifacts.browse":
		a.openArtifactsPickerForFocused()
		return dispatch.Result{Message: "Opened artifacts picker"}, true, nil
	case "feed.pick_task":
		a.openTaskPickerForFeed()
		return dispatch.Result{Message: "Opened task picker"}, true, nil
	case "feed.pick_target":
		a.openTargetPickerForFeed()
		return dispatch.Result{Message: "Opened target pane picker"}, true, nil
	case "feed.pick_profile":
		a.openProfilePickerForFeed()
		return dispatch.Result{Message: "Opened model profile picker"}, true, nil
	case "feed.expand_all":
		a.toggleExpandAllFeed()
		return dispatch.Result{Message: "Toggled expand all Feed cards"}, true, nil
	case "feed.toggle_signals":
		a.ui.feedSignalsView = !a.ui.feedSignalsView
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Feed signals view=%v", a.ui.feedSignalsView)}, true, nil
	case "feed.filter_unread":
		a.ui.feedUnreadOnly = !a.ui.feedUnreadOnly
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Filter unread=%v", a.ui.feedUnreadOnly)}, true, nil
	case "feed.filter_starred":
		a.ui.feedStarredOnly = !a.ui.feedStarredOnly
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Filter starred=%v", a.ui.feedStarredOnly)}, true, nil
	case "feed.filter_active":
		a.ui.feedActiveOnly = !a.ui.feedActiveOnly
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Filter active=%v", a.ui.feedActiveOnly)}, true, nil
	case "feed.filter_live":
		a.ui.feedLiveOnly = !a.ui.feedLiveOnly
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Filter live panes only (hide exited)=%v", a.ui.feedLiveOnly)}, true, nil
	case "feed.filter_task":
		a.ui.feedTaskOnly = !a.ui.feedTaskOnly
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Filter this task=%v", a.ui.feedTaskOnly)}, true, nil
	case "feed.filter_reset":
		a.ui.feedUnreadOnly = false
		a.ui.feedStarredOnly = false
		a.ui.feedActiveOnly = false
		a.ui.feedLiveOnly = false
		a.ui.feedTaskOnly = false
		a.ui.feedSignalsView = false
		a.ui.feedIdx = 0
		return dispatch.Result{Message: "Cleared all Feed filters"}, true, nil
	case "turn.open_pane":
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "turn" {
			return dispatch.Result{}, true, fmt.Errorf("no focused turn")
		}
		pid := rec.StringProp("paneId")
		if pid == "" {
			return dispatch.Result{}, true, fmt.Errorf("turn %s has no linked live pane", rec.ID)
		}
		for i, p := range a.mux.List() {
			if p.ID == pid {
				a.ui.agentIdx = i
				a.ui.page = pageAgents
				return dispatch.Result{Message: "Opened live pane " + p.Title}, true, nil
			}
		}
		return dispatch.Result{}, true, fmt.Errorf("pane %s is no longer running", pid)
	}
	return dispatch.Result{}, false, nil
}

func (a *App) toggleFeedExpand() {
	rec, ok := a.focusedRecord()
	if !ok || (rec.Kind != "turn" && rec.Kind != "pane") {
		return
	}
	if a.ui.page == pageFeed || rec.Kind == "pane" {
		if a.ui.overlay == overlayCard && a.ui.cardModalRef == rec.Ref() {
			a.closeCardModal()
			a.setStatus("Collapsed "+rec.ID, false)
			return
		}
		a.openCardModal(rec)
		return
	}
	a.ui.feedExpanded[rec.ID] = !a.ui.feedExpanded[rec.ID]
	if a.ui.feedExpanded[rec.ID] {
		a.setStatus("Expanded "+rec.ID+" (space/enter collapse · v open live pane)", false)
	} else {
		a.setStatus("Collapsed "+rec.ID, false)
	}
}

func (a *App) toggleExpandAllFeed() {
	turns := a.filteredTurns()
	anyCollapsed := false
	for _, tr := range turns {
		if !a.ui.feedExpanded[tr.ID] {
			anyCollapsed = true
			break
		}
	}
	for _, tr := range turns {
		a.ui.feedExpanded[tr.ID] = anyCollapsed
	}
	if anyCollapsed {
		a.setStatus("Expanded all Feed cards", false)
	} else {
		a.setStatus("Collapsed all Feed cards", false)
	}
}

func (a *App) stepPage(delta int) {
	cur := 0
	for i, p := range pageOrder {
		if p.id == a.ui.page {
			cur = i
			break
		}
	}
	next := (cur + delta + len(pageOrder)) % len(pageOrder)
	a.ui.page = pageOrder[next].id
}

func (a *App) takeVimCount(def int) int {
	c := a.ui.vimCount
	a.ui.vimCount = 0
	if c <= 0 {
		return def
	}
	return c
}

func (a *App) focusPaneLabel() string {
	return "Focus -> Main (" + string(a.ui.page) + ")"
}

// --- Effortless Outliner Task Editing (Tasks Modal & [4] Tasks) ---

func (a *App) startTaskEdit(trigger string) {
	a.refreshCacheIfNeeded()
	visible := a.visibleTasks()
	if len(visible) == 0 {
		a.insertTaskRelative(false)
		return
	}
	idx := clampIdx(a.ui.taskIdx, len(visible))
	tk := visible[idx]
	a.ui.taskEditID = tk.ID
	a.ui.taskEditBuf.Set(tk.TaskBody())
	if trigger == "i" {
		// Position at start of line for `i`, end of line for `a`/`A`/`enter`.
		a.ui.taskEditBuf.ApplyReadline("start")
	}
	a.ui.taskEditing = true
	a.ui.majorMode = "insert"
	if a.tasksModalOpen() {
		a.ui.overlayInsert = true
	}
}

func (a *App) commitTaskEdit() {
	if !a.ui.taskEditing {
		return
	}
	id := a.ui.taskEditID
	text := a.ui.taskEditBuf.String()
	a.ui.taskEditing = false
	a.ui.taskEditID = ""
	a.ui.majorMode = "normal"
	if a.tasksModalOpen() {
		a.ui.overlayInsert = false
	}
	// Always save the task verbatim — NEVER delete a blank task on Escape!
	// Long text stores full text in `body` and an ellipsized single-line `title`.
	if id != "" {
		patch := map[string]any{"title": text, "body": ""}
		if domain.IsLongTaskTitle(text) {
			patch["title"] = domain.CompactTaskTitle(text)
			patch["body"] = text
		}
		_, _ = a.store.Patch(context.Background(), domain.Ref{Kind: "task", ID: id}, patch)
		a.refreshCacheIfNeeded()
	}
}

func (a *App) handleTaskEditKey(k keymap.Key) {
	switch k.Name {
	case "esc":
		// Escape leaves insert mode and NEVER deletes or clears the task, even if blank.
		a.commitTaskEdit()
		return

	case "enter":
		if a.ui.pasting {
			a.ui.taskEditBuf.InsertText(" ")
			return
		}
		// Enter saves the current task and creates a new blank task immediately below in INSERT mode.
		a.commitTaskEdit()
		a.insertTaskRelative(false)
		return

	case "tab":
		// Tab indents the task in place while staying in INSERT mode at the same text cursor!
		a.indentTaskInPlace(false)
		return

	case "backtab":
		// Shift+Tab dedents the task in place while staying in INSERT mode at the same text cursor!
		a.indentTaskInPlace(true)
		return
	}
}

func (a *App) indentTaskInPlace(outdent bool) {
	a.refreshCacheIfNeeded()
	targetID := ""
	if a.ui.taskEditing && a.ui.taskEditID != "" {
		targetID = a.ui.taskEditID
		// Persist any in-progress title edits without leaving INSERT mode!
		_, _ = a.store.SetProperty(context.Background(), domain.Ref{Kind: "task", ID: targetID}, "title", a.ui.taskEditBuf.String())
	} else if rec, ok := a.focusedRecord(); ok && rec.Kind == "task" {
		targetID = rec.ID
	}
	if targetID == "" {
		return
	}
	act := "task.indent"
	if outdent {
		act = "task.outdent"
	}
	a.runAction(act, map[string]any{"id": targetID})
	a.refreshCacheIfNeeded()
	for i, t := range a.visibleTasks() {
		if t.ID == targetID {
			a.ui.taskIdx = i
			break
		}
	}
}

func (a *App) mergeBlankTask() {
	// Backspace on a blank task deletes it and jumps to the end of the previous task in INSERT mode!
	if a.ui.taskEditBuf.Len() == 0 {
		a.refreshCacheIfNeeded()
		visible := a.visibleTasks()
		idx := clampIdx(a.ui.taskIdx, len(visible))
		if idx > 0 {
			delID := a.ui.taskEditID
			prevTask := visible[idx-1]
			if delID != "" {
				_ = a.store.Delete(context.Background(), domain.Ref{Kind: "task", ID: delID})
			}
			a.refreshCacheIfNeeded()
			// Find prevTask index after deletion and place cursor at end of its title.
			for i, t := range a.visibleTasks() {
				if t.ID == prevTask.ID {
					a.ui.taskIdx = i
					break
				}
			}
			a.ui.taskEditID = prevTask.ID
			a.ui.taskEditBuf.Set(prevTask.StringProp("title"))
			a.ui.taskEditing = true
			a.ui.majorMode = "insert"
			if a.tasksModalOpen() {
				a.ui.overlayInsert = true
			}
			return
		}
	}
}

// insertTaskRelative inserts a new blank task either at the current slot (above=true, `O`,
// pushing current task down) or immediately below (above=false, `o` / `enter`), reindexing
// sibling order values deterministically and entering INSERT mode on the new blank task.
func (a *App) insertTaskRelative(above bool) {
	ctx := context.Background()
	a.refreshCacheIfNeeded()
	visible := a.visibleTasks()

	parentID := ""
	level := 1
	targetIdx := 0
	if len(visible) > 0 {
		curIdx := clampIdx(a.ui.taskIdx, len(visible))
		cur := visible[curIdx]
		parentID = cur.StringProp("parentId")
		level = cur.IntProp("level")
		if level < 1 {
			level = 1
		}
		if above {
			targetIdx = curIdx
		} else {
			targetIdx = curIdx + 1
		}
	}

	// Create the new blank task in the store.
	// Leave harness unset so the task inherits setting:agent.default_harness dynamically.
	props := map[string]any{
		"title":    "",
		"status":   "todo",
		"priority": "p1",
		"level":    level,
		"parentId": parentID,
	}
	if td := a.activeTodayFilterDate(); td != "" {
		props["todayDate"] = td
		props["todayHistory"] = []string{td}
	}
	newRec, err := a.store.Create(ctx, "task", "", props)
	if err != nil {
		a.setStatus("Create task failed: "+err.Error(), true)
		return
	}
	if parentID != "" {
		_, _ = a.store.Relate(ctx, newRec.Ref(), "child_of", domain.Ref{Kind: "task", ID: parentID}, nil)
	}

	// Build desired sibling order with newRec inserted right before (O) or after (o/Enter) cur.
	var siblings []domain.Record
	curID := ""
	if len(visible) > 0 {
		curID = visible[clampIdx(a.ui.taskIdx, len(visible))].ID
	}
	inserted := false
	for _, t := range a.ui.cache.tasks {
		if t.StringProp("parentId") != parentID {
			continue
		}
		if t.ID == curID && above {
			siblings = append(siblings, newRec)
			inserted = true
		}
		siblings = append(siblings, t)
		if t.ID == curID && !above {
			siblings = append(siblings, newRec)
			inserted = true
		}
	}
	if !inserted {
		siblings = append(siblings, newRec)
	}
	for i, sib := range siblings {
		_, _ = a.store.SetProperty(ctx, sib.Ref(), "order", (i+1)*10)
	}

	a.refreshCacheIfNeeded()
	if !a.tasksModalOpen() && a.ui.taskView >= 2 {
		a.ui.taskView = 0
	}
	for i, t := range a.visibleTasks() {
		if t.ID == newRec.ID {
			targetIdx = i
			break
		}
	}
	a.ui.taskIdx = targetIdx
	a.ui.taskEditID = newRec.ID
	a.ui.taskEditBuf.Clear()
	a.ui.taskEditing = true
	a.ui.majorMode = "insert"
	if a.tasksModalOpen() {
		a.ui.overlayInsert = true
	}
}

func (a *App) taskPickerItems(includeAll bool) []pickerItem {
	var items []pickerItem
	if includeAll {
		items = append(items, pickerItem{
			id:     "",
			label:  "All Workspaces (every pane)",
			badge:  "ALL",
			detail: fmt.Sprintf("%d live", len(a.mux.List())),
			color:  "cyan",
		})
	}
	for _, t := range a.ui.cache.tasks {
		lvl := t.IntProp("level")
		if lvl < 1 {
			lvl = 1
		}
		indent := strings.Repeat("  ", lvl-1)
		title := t.StringProp("title")
		if title == "" {
			title = "(empty task)"
		}
		items = append(items, pickerItem{
			id:     t.ID,
			label:  indent + title,
			badge:  strings.ToUpper(t.StringProp("priority")),
			detail: t.StringProp("status"),
			color:  t.StringProp("status"),
		})
	}
	return items
}

func (a *App) openTaskPickerForFeed() {
	items := append([]pickerItem{{
		id:     "",
		label:  "None (no task)",
		badge:  "NONE",
		detail: "Send without linking a task (resets to none after submit)",
		color:  "muted",
	}}, a.taskPickerItems(false)...)
	a.openPicker("Pick Task for Prompt", "Choose None, pick a task, or type a new task title (resets after submit)", items, func(it pickerItem) {
		a.ui.composerTaskID = it.id
		if it.id == "" {
			a.setStatus("Feed task -> none", false)
		} else {
			a.setStatus("Feed task -> "+strings.TrimSpace(it.label), false)
		}
	})
	a.enablePickerCreate("task")
}

func (a *App) openTargetPickerForFeed() {
	items := []pickerItem{{
		id:     "",
		label:  "New pane (spawn fresh agent session)",
		badge:  "NEW",
		detail: a.activeProfile().Title(),
		color:  "emerald",
	}}
	for _, p := range a.mux.List() {
		items = append(items, pickerItem{
			id:     p.ID,
			label:  p.Title,
			badge:  p.Status,
			detail: a.taskTitleByID(p.TaskID),
			color:  p.Status,
		})
	}
	a.openPicker("Pick Target Pane (1 prompt)", "Fuzzy search live panes or type title to spawn & target (resets after send)", items, func(it pickerItem) {
		a.ui.composerTgt = it.id
		if it.id == "" {
			a.setStatus("Target -> New pane", false)
		} else {
			a.setStatus("Target -> "+it.label+" (1 prompt)", false)
		}
	})
	a.enablePickerCreate("pane")
}

func (a *App) startFeedReply(rec domain.Record) {
	paneID := rec.StringProp("paneId")
	if rec.Kind == "pane" {
		paneID = rec.ID
	}
	taskID := rec.StringProp("taskId")
	livePane := false
	if paneID != "" {
		if a.mux == nil {
			livePane = true
		} else if p, ok := a.mux.Get(paneID); ok && p.Alive {
			livePane = true
		}
	}
	if a.ui.overlay == overlayCard {
		a.closeCardModal()
	} else if a.tasksModalOpen() {
		a.closeTasksModal()
	}
	// On non-Feed pages (e.g. Tasks Hub thread/overview), stay on the current page
	// and open an inline reply prompt modal instead of jumping away to Feed.
	if a.ui.page != pageFeed {
		a.openInlineReplyDialog(rec, paneID, taskID, livePane)
		return
	}
	a.ui.composerTaskID = taskID
	if livePane {
		a.ui.composerTgt = paneID
		a.setStatus("Replying to "+a.paneTitleByID(paneID)+" (1 prompt — resets to New pane after send)", false)
	} else {
		a.ui.composerTgt = ""
		a.setStatus("Original pane exited — replying in New pane", false)
	}
	a.ui.majorMode = "insert"
}

func (a *App) openInlineReplyDialog(rec domain.Record, paneID, taskID string, livePane bool) {
	title := "Reply (New pane — original exited)"
	if livePane {
		title = "Reply to " + truncateTitle(cmp.Or(a.paneTitleByID(paneID), paneID), 36)
	}
	var ctxParts []string
	if p := strings.TrimSpace(rec.StringProp("prompt")); p != "" {
		first := strings.SplitN(p, "\n", 2)[0]
		ctxParts = append(ctxParts, "You: "+truncateTitle(first, 80))
	}
	if r := strings.TrimSpace(rec.StringProp("response")); r != "" {
		first := strings.SplitN(r, "\n", 2)[0]
		ctxParts = append(ctxParts, "Agent: "+truncateTitle(first, 80))
	}
	body := strings.Join(ctxParts, "\n")
	hint := "Enter send reply · alt+enter newline · Esc cancel"
	a.openInputDialogWithContext(title, body, hint, "", func(val string) {
		text := strings.TrimSpace(val)
		if text == "" {
			a.setStatus("Reply cancelled (empty text)", false)
			return
		}
		if rec.Kind == "turn" {
			a.runAction("turn.reply", map[string]any{"id": rec.ID, "text": text})
		} else if livePane {
			a.runAction("pane.send", map[string]any{"id": paneID, "text": text})
		} else {
			a.runAction("pane.spawn", map[string]any{
				"harness": cmp.Or(rec.StringProp("harness"), a.defaultHarness()),
				"taskId":  taskID,
				"prompt":  text,
			})
		}
		a.ui.cache.epoch = -1
		a.refreshCacheIfNeeded()
	})
}

func (a *App) openProfilePickerForFeed() {
	var items []pickerItem
	for _, p := range a.ui.cache.profiles {
		items = append(items, pickerItem{
			id:     p.ID,
			label:  p.Title(),
			badge:  p.StringProp("harness"),
			detail: p.StringProp("effort") + " · " + p.StringProp("permissionMode"),
			color:  "violet",
		})
	}
	a.openPicker("Pick Model Profile", "Fuzzy search profiles", items, func(it pickerItem) {
		a.ui.composerProfileID = it.id
		a.setStatus("Profile -> "+it.label, false)
	})
}

func (a *App) openWorkspacePicker() {
	a.openPicker("Switch Agent Workspace", "Filter panes by Task (fuzzy search)", a.taskPickerItems(true), func(it pickerItem) {
		a.ui.agentWorkspaceTask = it.id
		a.ui.agentIdx = 0
		if it.id == "" {
			a.setStatus("Workspace -> All Panes", false)
		} else {
			a.setStatus("Workspace -> "+strings.TrimSpace(it.label), false)
		}
	})
}

func (a *App) openArtifactsPickerForFocused() {
	rec, ok := a.focusedRecord()
	var paneID, taskID, scopeLabel string
	if ok {
		scopeLabel = rec.Title()
		switch rec.Kind {
		case "task":
			taskID = rec.ID
		case "pane":
			paneID = rec.ID
			taskID = rec.StringProp("taskId")
		default:
			paneID = rec.StringProp("paneId")
			taskID = rec.StringProp("taskId")
		}
	}
	arts := a.artifactsForPaneOrTask(paneID, taskID)
	if len(arts) == 0 {
		// Fall back to all workspace signals so V is always useful!
		arts = a.feedSignalRecords()
		scopeLabel = "All Workspace"
	}
	if len(arts) == 0 {
		a.setStatus("No captured artifacts yet", false)
		return
	}
	byKey := map[string]domain.Record{}
	var items []pickerItem
	for _, art := range arts {
		key := art.Ref().String()
		byKey[key] = art
		detail := art.StringProp("status")
		if p := art.StringProp("path"); p != "" {
			detail = p
		} else if u := art.StringProp("url"); u != "" {
			detail = u
		} else if lang := art.StringProp("language"); lang != "" {
			detail = lang
		}
		icon, _, colName := a.nounStyle(art.Kind, a.ui.cache.palette)
		items = append(items, pickerItem{
			id:     key,
			label:  art.Title(),
			badge:  icon + " " + strings.ToUpper(art.Kind),
			detail: detail,
			color:  colName,
		})
	}
	a.openPicker("Artifacts · "+truncateTitle(scopeLabel, 32), "Enter to open / answer / copy / inspect", items, func(chosen pickerItem) {
		art, found := byKey[chosen.id]
		if !found {
			return
		}
		a.actOnArtifact(art)
	})
}

func (a *App) actOnArtifact(art domain.Record) {
	switch art.Kind {
	case "question":
		a.answerQuestion(art)
	case "document":
		a.runAction("document.open", map[string]any{"id": art.ID})
	case "pr":
		a.runAction("pr.open", map[string]any{"id": art.ID})
	case "link":
		a.runAction("link.open", map[string]any{"id": art.ID})
	case "video":
		a.runAction("video.play", map[string]any{"id": art.ID})
	case "snippet":
		a.runAction("snippet.copy", map[string]any{"id": art.ID})
	default:
		// Jump straight to Data explorer focused on this record!
		a.ui.page = pageData
		a.ui.dataSidebar = false
		a.setStatus("Inspecting "+art.Ref().String(), false)
	}
}

func (a *App) openAddStepDialog() {
	if len(a.ui.cache.pipelines) == 0 {
		return
	}
	selPipe := a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))]
	a.actionForm("step.create", map[string]any{"pipelineId": selPipe.ID})
}
func (a *App) cycleComposerTarget() {
	panes := a.mux.List()
	if len(panes) == 0 {
		a.ui.composerTgt = ""
		return
	}
	if a.ui.composerTgt == "" {
		a.ui.composerTgt = panes[0].ID
		return
	}
	for i, p := range panes {
		if p.ID == a.ui.composerTgt {
			if i+1 < len(panes) {
				a.ui.composerTgt = panes[i+1].ID
			} else {
				a.ui.composerTgt = ""
			}
			return
		}
	}
	a.ui.composerTgt = ""
}

func (a *App) loadComposerDraft() {
	if a.store == nil {
		return
	}
	rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "draft", ID: "composer"})
	if err != nil {
		return
	}
	if text := rec.StringProp("text"); text != "" {
		a.ui.composerBuf.Set(text)
	}
	if hist, ok := rec.Props["history"].([]any); ok {
		for _, item := range hist {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				a.ui.composerHistory = append(a.ui.composerHistory, s)
			}
		}
		a.ui.composerHistIdx = len(a.ui.composerHistory)
	}
}

func (a *App) saveComposerDraft() {
	if a.store == nil {
		return
	}
	hist := a.ui.composerHistory
	if len(hist) > 50 {
		hist = hist[len(hist)-50:]
	}
	_, _ = a.store.Upsert(context.Background(), "draft", "composer", map[string]any{
		"title":   "Feed Prompt Draft",
		"text":    a.ui.composerBuf.String(),
		"history": hist,
	})
}

func (a *App) recordPromptHistory(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if n := len(a.ui.composerHistory); n == 0 || a.ui.composerHistory[n-1] != text {
		a.ui.composerHistory = append(a.ui.composerHistory, text)
		if len(a.ui.composerHistory) > 50 {
			a.ui.composerHistory = a.ui.composerHistory[len(a.ui.composerHistory)-50:]
		}
	}
	a.ui.composerHistIdx = len(a.ui.composerHistory)
}

func (a *App) composerHistoryStep(delta int) {
	h := a.ui.composerHistory
	if len(h) == 0 {
		return
	}
	if a.ui.composerHistIdx == len(h) {
		a.ui.composerDraft = a.ui.composerBuf.String()
	}
	next := a.ui.composerHistIdx + delta
	if next < 0 {
		next = 0
	}
	if next > len(h) {
		next = len(h)
	}
	a.ui.composerHistIdx = next
	if next == len(h) {
		a.ui.composerBuf.Set(a.ui.composerDraft)
	} else {
		a.ui.composerBuf.Set(h[next])
	}
	a.saveComposerDraft()
}

func (a *App) submitFeedPrompt() {
	text := strings.TrimSpace(a.ui.composerBuf.String())
	if text != "" {
		// Always preserve in prompt history BEFORE attempting send/spawn so text can NEVER be lost.
		a.recordPromptHistory(text)
	}

	if a.ui.composerTgt != "" {
		if text == "" {
			a.setStatus("Nothing typed to send (clear Target with t to launch a blank pane)", false)
			return
		}
		res, err := a.dispatcher.Execute(context.Background(), "pane.send", map[string]any{"id": a.ui.composerTgt, "text": text})
		if err != nil {
			// Target pane may have exited — KEEP the prompt intact and reset stale target!
			a.ui.composerTgt = ""
			a.saveComposerDraft()
			a.setStatus("Send failed ("+err.Error()+") — prompt kept! Press Enter to launch fresh pane", true)
			return
		}
		if a.ui.feedPaneTurnIdx != nil {
			a.ui.feedPaneTurnIdx[a.ui.composerTgt] = 0
		}
		a.ui.composerBuf.Clear()
		a.ui.composerDraft = ""
		a.ui.composerTgt = ""
		a.ui.composerTaskID = ""
		a.ui.feedIdx = 0
		a.ui.feedScroll = 0
		a.ui.feedSignalsView = false
		a.saveComposerDraft()
		a.setStatus(res.Message, false)
		return
	}
	prof := a.activeProfile()
	harness := prof.StringProp("harness")
	if harness == "" {
		harness = a.defaultHarness()
	}
	taskID := a.ui.composerTaskID
	// If composer is empty, spawn a clean interactive session with an empty prompt ("") —
	// never inject filler text or unasked-for task context into an empty launch.
	fullPrompt := text
	if text != "" && taskID != "" && !strings.EqualFold(harness, "shell") {
		if tree, err := a.store.TaskTree(context.Background(), taskID); err == nil && len(tree) > 0 {
			fullPrompt = text + "\n\n" + store.FormatTaskTreePrompt(tree)
		}
	}
	paneTitle := prof.Title()
	if taskID != "" {
		paneTitle = truncateTitle(a.taskTitleByID(taskID), 24)
	} else if text != "" {
		paneTitle = truncateTitle(text, 24)
	}
	res, err := a.dispatcher.Execute(context.Background(), "pane.spawn", map[string]any{
		"harness": harness,
		"title":   paneTitle,
		"taskId":  taskID,
		"prompt":  fullPrompt,
	})
	if err != nil {
		// NEVER clear composerBuf when spawn fails!
		a.saveComposerDraft()
		a.setStatus("Agent spawn failed ("+err.Error()+") — prompt kept in composer", true)
		return
	}
	if text != "" {
		a.ui.composerBuf.Clear()
		a.ui.composerDraft = ""
		a.saveComposerDraft()
	}
	a.ui.composerTgt = ""
	a.ui.composerTaskID = ""
	a.ui.feedIdx = 0
	a.ui.feedScroll = 0
	a.ui.feedSignalsView = false
	a.setStatus(res.Message, false)
}

func truncateTitle(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func (a *App) activateConfigRow() {
	rec, ok := a.focusedRecord()
	if !ok {
		return
	}
	switch rec.Kind {
	case "mode":
		a.runAction("ui.minor_mode.toggle", map[string]any{"mode": rec.ID})
	case "theme":
		a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.theme", "key": "value", "value": rec.ID})
	case "profile":
		a.ui.composerProfileID = rec.ID
		a.setStatus("Active profile -> "+rec.Title(), false)
	case "schedule":
		a.runAction("schedule.toggle", map[string]any{"id": rec.ID})
	case "pomodoro":
		a.runAction("pomodoro.toggle", map[string]any{"id": rec.ID})
	default:
		a.executeBoundAction("record.set", nil)
	}
}

func (a *App) setStatus(msg string, isErr bool) {
	a.ui.statusMsg = msg
	a.ui.statusIsErr = isErr
}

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
	"bright/internal/page"
	"bright/internal/page/agents"
	"bright/internal/page/composer"
	"bright/internal/page/data"
	"bright/internal/page/feed"
	"bright/internal/page/picker"
	"bright/internal/page/pipelines"
	"bright/internal/page/reply"
	"bright/internal/page/sandbox"
	"bright/internal/page/show"
	"bright/internal/page/tasks"
	"bright/internal/pipeline"
	"bright/internal/proto"
	"bright/internal/proto/gallery"
	"bright/internal/render"
	"bright/internal/scheduler"
	"bright/internal/signals"
	"bright/internal/store"
	"bright/internal/vt"
	"bright/internal/web"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

// App is the strictly encapsulated interactive TUI runtime.
// It runs zero blocking I/O on the UI loop, coalesces streaming PTY updates at 60Hz,
// and flushes minimal Mode-2026 cell diffs in a single write syscall per frame.
type App struct {
	taskIndex   taskIndex
	dotCache    dotViewCache
	store       *store.Store
	catalog     *catalog.Catalog
	keymap      *keymap.Resolver
	mux         mux.Backend
	pipeline    pipeline.Runner
	scheduler   *scheduler.Engine
	signals     *signals.Extractor
	dispatcher  *dispatch.Dispatcher
	screen      *render.Screen
	ui          *uiState
	prototypes  *prototypesPage
	found       recordFinder
	hosted      *pageHost
	composer    *composer.Box
	reply       *reply.Box
	reads       *pageReads
	about       *aboutState
	mouse       *mouseState
	copyMode    *copyModeState
	terms       *termViewportState
	replay      *replayHost
	summarizer  *summaryDebouncer
	localWebSrv *web.Server
	demo        bool

	dirtyCh     chan struct{}
	remoteKeyCh chan []keymap.Key
	quit        atomic.Bool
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
	comp := composer.New()
	a := &App{
		store:       opts.Store,
		catalog:     opts.Catalog,
		keymap:      keymap.NewResolver(opts.Catalog, nil),
		mux:         opts.Mux,
		pipeline:    opts.Pipeline,
		scheduler:   opts.Scheduler,
		signals:     signals.NewExtractor(opts.Store),
		dispatcher:  opts.Dispatcher,
		screen:      render.NewScreen(140, 42),
		ui:          newUIState(),
		prototypes:  newPrototypesPage(opts.Prototypes()),
		hosted:      newPageHost(comp),
		composer:    comp,
		reply:       reply.New(),
		reads:       newPageReads(opts.Store),
		about:       newAboutState(),
		mouse:       newMouseState(),
		terms:       newTermViewportState(),
		replay:      newReplayHost(),
		demo:        opts.Demo,
		dirtyCh:     make(chan struct{}, 1),
		remoteKeyCh: make(chan []keymap.Key, 64),
	}
	a.summarizer = newSummaryDebouncer(a.writeAutoTurnSummary)
	a.dispatcher.SetUIHandler(a.handleUIAction)
	a.dispatcher.SetFocusProvider(func() any {
		if rec, ok := a.focusedRecord(); ok {
			return rec
		}
		return nil
	})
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
		type appKeySubscriber interface {
			SetAppKeyCallback(fn func(keys []keymap.Key))
		}
		if sub, ok := a.mux.(appKeySubscriber); ok {
			sub.SetAppKeyCallback(a.EnqueueKeys)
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

	newest, _ := a.store.SettleTurns(ctx, info.ID)
	if tr, ok := newest[info.ID]; ok {
		tail := cleanTailLines(plainText, 12)
		patch := map[string]any{"status": domain.TurnStatus(tr.StringProp("status"), info.Status, info.ExitCode)}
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
		_, _ = os.Stdout.WriteString(mouseDisableSeq + "\x1b[?2004l\x1b[?25h\x1b[?1049l\x1b[0m")
		_ = term.Restore(fd, oldState)
		if a.summarizer != nil {
			a.summarizer.stop()
		}
		a.StopPaneArchiver()
		a.stopSysStats()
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
	a.refreshCacheIfNeeded()
	a.syncTerminalMouseMode(os.Stdout)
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
		case keys := <-a.remoteKeyCh:
			for _, k := range keys {
				a.handleKey(k)
				if a.quit.Load() {
					if exePath, ok := a.ReloadExecPath(); ok {
						return &ErrReloadExec{ExePath: exePath}
					}
					return nil
				}
			}
			a.renderAndFlush(os.Stdout)
			needsRender = false
		case <-a.dirtyCh:
			needsRender = true
		case <-frameTick.C:
			now := time.Now()
			moved := a.reply.Tick(now)
			if a.tickPrototypes(now) || moved || needsRender || a.hostedWakeDue(now) {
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
	a.reads.forget()
	a.pollReplayPane()
	a.reconcileExitedPanes()
	a.settleReply()
	a.syncFocusedDots()

	sw, sh := a.screen.Size()
	pal := a.ui.cache.palette
	a.screen.BeginFrame(pal.Bg)
	a.terms.reset()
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

	mainRect := a.dockReply(render.Rect{X: leftX, Y: bodyY, W: availW, H: bodyH}, pal)
	switch a.ui.page {
	case pagePrototypes:
		a.drawPrototypesPage(mainRect, pal)
	default:
		a.drawHostedPage(mainRect, pal)
	}

	if inspW > 0 {
		a.drawInspector(render.Rect{X: leftX + availW, Y: bodyY, W: inspW, H: bodyH}, pal, facts)
	}

	// 2b. Snapshot all rendered indicators before overlays/modals cover them, and apply any active highlight.
	a.captureRenderedIndicators()
	a.applyIndicatorHighlight(pal)

	// 3. Universal Reusable Overlay (Palette / Actions / Help / Input)
	if a.ui.overlay != overlayNone {
		a.drawOverlay(render.Rect{X: 0, Y: bodyY, W: sw, H: bodyH}, pal, facts)
	}

	// 3b. Resolve single terminal size owner per paneID, blit clipped VT frames,
	// and draw visible-only locked overlays over secondary viewports.
	a.renderTermViewports(pal)

	// 4. Bottom Contextual Key-Hint & Status Bar (row sh-1)
	a.drawBottomBar(sw, sh-1, pal, facts)

	if w == os.Stdout {
		a.syncTerminalMouseMode(w)
	}
	_, _, _ = a.screen.Flush(w)
	a.ui.lastFrameUs = time.Since(start).Microseconds()
	a.ui.frameCount++
}

func (a *App) drawTopBar(sw int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: 0, W: sw, H: 1}, ' ', pal.Text, pal.Surface, 0)
	x := 1
	x = a.screen.DrawBadge(x, 0, sw, "bright", pal.Bg, pal.Accent, true) + 1

	tabs := a.topBarTabs()
	activeShown := false
	for i, tab := range tabs {
		active := a.isTabActive(tab)
		if active {
			activeShown = true
		}
		label := tab.label
		if tab.num != "" {
			label = a.topTabLabel(tab.num, tab.label, active, sw)
		}
		bg := pal.Accent
		if tab.pinned && tab.color != "" && tab.color != "accent" {
			bg = pal.SemanticColor(tab.color)
		}
		startX := x
		if active {
			x = a.screen.DrawBadge(x, 0, sw-28, label, pal.Bg, bg, true) + 1
		} else {
			fg := pal.Muted
			if tab.pinned {
				fg = pal.TextDim
			}
			x = a.screen.DrawText(x, 0, sw-28-x, label+" ", fg, pal.Surface, 0) + 1
		}
		if tabW := x - startX - 1; tabW > 0 {
			hitID := string(tab.id)
			if tab.id == pageCustom && tab.customID != "" {
				hitID = "custom:" + tab.customID
			}
			a.screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: 0, W: tabW, H: 1},
				Scope: "shell",
				Kind:  "tab",
				ID:    hitID,
				Index: i,
			})
		}
	}
	if !activeShown {
		cur := a.ui.currentPage()
		if cur == pageToday {
			x = a.screen.DrawBadge(x, 0, sw-28, "☀ Today", pal.Bg, pal.Amber, true) + 1
		} else if cur == pageSchedules {
			x = a.screen.DrawBadge(x, 0, sw-28, "⏱ Schedules", pal.Bg, pal.Cyan, true) + 1
		} else if cur == pageCustom {
			title := "Custom Page"
			if cid := a.activeCustomPageID(); cid != "" {
				if rec, ok := a.storedRecord(domain.Ref{Kind: "page", ID: cid}); ok && rec.Title() != "" {
					title = truncateTitle(rec.Title(), 20)
				} else {
					title = truncateTitle(cid, 20)
				}
			}
			x = a.screen.DrawBadge(x, 0, sw-28, "▤ "+title, pal.Bg, pal.Violet, true) + 1
		} else if f, _ := a.hostedFacts(); f.Badge.Text != "" {
			x = a.screen.DrawBadge(x, 0, sw-28, f.Badge.Text, pal.Bg, pal.SemanticColor(f.Badge.Color), true) + 1
		}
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
		a.screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: rx, Y: 0, W: modeW, H: 1},
			Scope: "shell",
			Kind:  "badge",
			ID:    "mode",
		})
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
			a.screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: rx, Y: 0, W: qw, H: 1},
				Scope: "shell",
				Kind:  "badge",
				ID:    "questions",
			})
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
		box := a.searchBox()
		x = a.screen.DrawText(x, y, sw-2, "/ "+box.Text+"  (enter apply · esc clear · Readline)", pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.SetCursor(3+min(box.Caret, sw-6), y, true)
		return
	}
	x = a.drawBottomLeftSysStats(x, y, max(0, sw-x-24), pal)
	if a.ui.vimCount > 0 {
		x = a.screen.DrawBadge(x, y, sw, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 2
	}
	if pending := a.keymap.Pending(); pending != "" {
		x = a.screen.DrawBadge(x, y, sw, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.leaderPending || a.cardModalLeader() {
		x = a.screen.DrawBadge(x, y, sw, "LEADER ctrl+a … (d detach · z zoom · [ copy | any outside key)", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.isWinPrefixPending() {
		x = a.screen.DrawBadge(x, y, sw, "WIN ctrl+w … (h/j/k/l/w focus)", pal.Bg, pal.Cyan, true) + 2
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
	a.settleReply()
	if a.handleSandboxKey(k) {
		return
	}
	if k.IsMouse() {
		a.handleMouse(k)
		return
	}
	if a.strayKey(k) {
		return
	}
	a.syncFocusedDots()

	// Global clipboard paste/attachment capture across live panes, insert textboxes, and normal mode.
	if a.handleClipboardAttach(k) {
		return
	}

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

	if !a.dialogOpen() && a.modalKey(k.Name, "normal") {
		return
	}
	switch a.ui.overlay {
	case overlayCopyMode:
		a.handleCopyModeKey(k)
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
		if a.replyFocused() {
			a.replyKey(k)
			return
		}
		if mode == "insert" && k.Rune != 0 {
			if buf := a.inputBuffer(); buf != nil {
				// Only pass literal text. A disabled binding must stay disabled.
				buf.HandleReadline(keymap.Key{Rune: k.Rune})
				a.afterInput(buf)
			} else {
				a.pageType(k.Rune)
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
		switch k.Name {
		case "esc":
			a.ui.searchEditing = false
			a.clearSearch()
		case "enter":
			if a.ui.pasting {
				a.pasteSearch(" ")
			} else {
				a.ui.searchEditing = false
			}
		}
		return
	}

	// 4. Inline text editing inside a hosted page
	if mode == "insert" && a.pageEditing() {
		a.pageKey(k.Name, mode)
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
			pane = a.enrichPaneInfo(panes[clampIdx(a.agentPane(), len(panes))])
			found = true
		}
	}
	if !found || pane.Status == "exited" {
		a.ui.detachTerminal()
		a.reconcileExitedPanes()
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
				a.tellModal(overlayCard, feed.Zoom())
				a.setStatus(fmt.Sprintf("Live modal zoom=%v (ctrl+a z toggle · ctrl+a d detach)", a.cardModalZoomed()), false)
			} else {
				a.setStatus(fmt.Sprintf("Live pane zoom=%v (ctrl+a z toggle · ctrl+a d detach)", a.toggleAgentsZoom()), false)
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
	if a.matchesDirectLiveDetach(k.Name) {
		a.ui.detachTerminal()
		a.resetPrefixes()
		a.setStatus("Detached from "+pane.Title, false)
		return
	}
	if len(k.Raw) > 0 {
		_ = a.mux.Write(pane.ID, k.Raw)
	}
	a.trackLiveTerminalTurnInput(pane, k)
}

// matchesDirectLiveDetach checks whether keyName matches any enabled single-key
// (non-chord) `pane.detach` binding in `minor.pane.live` (e.g., default `f14`, or
// any custom key rebound by the owner).
func (a *App) matchesDirectLiveDetach(keyName string) bool {
	if keyName == "" || strings.Contains(keyName, " ") {
		return false
	}
	facts := a.baseFacts()
	for _, b := range a.keymap.ActiveBindings(facts) {
		if b.Mode == "minor.pane.live" && b.Action == "pane.detach" && !strings.Contains(b.Key, " ") && b.Key == keyName {
			return true
		}
	}
	return false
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
			a.tell(pageFeed, feed.ResetPaneTurn(pane.ID))
			if a.ui.overlay == overlayCard {
				a.tellModal(overlayCard, feed.UpdateModalTurn(tr.ID))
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
	if a.keymap.Pending() == "" && a.hosted.keysFirst(a.ui.page) && a.pageKey(k.Name, "normal") {
		return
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
		if !hadPrefix && a.searchBox().Text != "" {
			a.clearSearch()
			a.setStatus("Cleared filter", false)
		} else if f, _ := a.hostedFacts(); !hadPrefix && (f.Extra["hubFocus"] == "true" || f.Extra["dockFocus"] == "true") {
			a.tellShown(page.Command{Name: "esc"})
		}
		return
	}

	// Vim window switching: ctrl+w w / ctrl+w h/j/k/l cycles Main <-> Split / Dock / Sidebars.
	if a.ui.winPrefixPending {
		a.ui.winPrefixPending = false
		switch k.Name {
		case "w", "ctrl+w":
			if a.ui.page == pageTasks {
				f, _ := a.hostedFacts()
				if f.Extra["dockFocus"] == "true" {
					a.tellShown(page.Window{Step: -1, Vertical: true})
					return
				}
				if f.Extra["hubFocus"] != "true" && f.Extra["split"] == "true" {
					a.tellShown(page.Window{Step: 1})
					return
				}
				a.tellShown(page.Window{Step: -1})
			}
			if a.ui.page == pageAgents {
				side := agents.Terminals()
				if a.agentTerminalsFocused() {
					side = agents.Sidebar()
				}
				a.tell(pageAgents, side)
			}
			a.setStatus(a.focusPaneLabel(), false)
			return
		case "h", "left":
			a.tellShown(page.Window{Step: -1})
			return
		case "l", "right":
			a.tellShown(page.Window{Step: 1})
			return
		case "j", "down":
			a.tellShown(page.Window{Step: 1, Vertical: true})
			return
		case "k", "up":
			a.tellShown(page.Window{Step: -1, Vertical: true})
			return
		}
		return
	}
	if k.Name == "ctrl+w" {
		a.ui.vimCount = 0
		a.ui.winPrefixPending = true
		return
	}
	if k.Name == "backtab" && a.ui.page == pageTasks && a.tasksFacts().Extra["hubFocus"] != "true" && a.tasksFacts().Extra["dockFocus"] != "true" && a.pageKey(k.Name, "normal") {
		return
	}

	if a.keymap.Pending() == "" {
		if k.Name == "enter" && a.ui.dots.HasFocus() {
			a.resolveKey(k)
			return
		}

		if a.pageKey(k.Name, "normal") {
			return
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
			if a.ui.page == pageAgents {
				a.moveCursor(1)
			}
			return
		case "backspace", "ctrl+o", "alt+o", "ctrl+shift+o":
			a.ui.vimCount = 0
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
	case "rule.create_guided":
		a.openGuidedRulePicker()
		return
	case sandbox.BindAction:
		a.openSandboxBindFlow(domain.FormatValue(args["key"]))
		return
	case "record.toggle_mark":
		if strings.TrimSpace(domain.FormatValue(args["id"])) == "" || ok {
			a.toggleFocusedMark()
			return
		}
	case "bulk.apply":
		if strings.TrimSpace(domain.FormatValue(args["operation"])) == "" {
			a.openBulkActionsPicker()
			return
		}
	case "pane.spawn_shell":
		_, _ = a.SpawnCompanionPane(false)
		return
	case "pane.spawn_editor":
		_, _ = a.SpawnCompanionPane(true)
		return
	case "record.show":
		viewOverride := domain.FormatValue(args["view"])
		if k, id := domain.FormatValue(args["kind"]), domain.FormatValue(args["id"]); k != "" && id != "" {
			a.openRecordShowWithView(domain.Ref{Kind: k, ID: id}, viewOverride)
			return
		}
		if !ok {
			a.setStatus("No focused record to show", true)
			return
		}
		a.openRecordShowWithView(rec.Ref(), viewOverride)
		return

	case "view.use":
		if a.ui.onPage(pageShow) && domain.FormatValue(args["view"]) == "" {
			a.tell(pageShow, show.PickView())
			return
		}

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
		a.openTailoredRecordEditor(rec)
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

	case "project.capture":
		if !ok {
			a.setStatus("No focused record to add to project", true)
			return
		}
		a.openAddToProjectModal(rec)
		return

	case "project.add_dir":
		if ok && rec.Kind == "project" {
			a.actionForm(actionID, map[string]any{"id": rec.ID})
			return
		}
		if pid := a.activeProjectID(); pid != "" {
			a.actionForm(actionID, map[string]any{"id": pid})
			return
		}

	case "project.add_context":
		if ok && rec.Kind == "project" {
			a.actionForm(actionID, map[string]any{"id": rec.ID})
			return
		}
		if pid := a.activeProjectID(); pid != "" {
			a.actionForm(actionID, map[string]any{"id": pid})
			return
		}

	case "project.context":
		pid := domain.FormatValue(args["id"])
		if pid == "" && ok && rec.Kind == "project" {
			pid = rec.ID
		}
		if pid == "" {
			pid = a.activeProjectID()
		}
		if pid != "" {
			a.openRecordShow(domain.Ref{Kind: "project", ID: pid})
			return
		}
		a.openProjectFilterPicker()
		return

	case "task.assign":
		if !ok {
			a.setStatus("No focused record to assign to tasks", true)
			return
		}
		a.openTaskAssignPicker(rec)
		return

	case "project.items":
		if !ok || rec.Kind != "project" {
			a.openProjectFilterPicker()
			return
		}
		a.ui.activeProjectFilter = rec.ID
		a.reloadCache()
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
		a.reloadCache()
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
		if f, _ := a.hostedFacts(); f.NewKind != "" {
			kind = f.NewKind
		} else if a.ui.page == pageAgents {
			a.openSpawnDialog()
			return
		} else if a.ui.page == pagePipelines {
			a.tellShown(pipelines.AddStep())
			return
		}
		a.createForm(kind)
		return
	case "pane.pick_layout":
		if l := domain.FormatValue(args["layout"]); l != "" {
			a.ui.muxLayout = l
			a.tell(pageAgents, agents.Unzoom())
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
			a.composer.Insert(txt)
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
			a.reloadCache()
			if pasted, okP := res.Data.(domain.Record); okP && pasted.Kind == "task" {
				if td := a.activeTodayFilterDate(); td != "" {
					_, _ = a.store.Patch(context.Background(), pasted.Ref(), map[string]any{
						"todayDate":    td,
						"todayHistory": []string{td},
					})
					a.reloadCache()
				}
				if a.tasksModalOpen() {
					a.tellModal(overlayTasks, page.Show{Record: pasted})
				} else {
					a.tell(pageTasks, page.Show{Record: pasted})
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
			if activeProj := a.activeProjectID(); activeProj != "" {
				callArgs["projectId"] = activeProj
			}
			res, err := a.dispatcher.Execute(context.Background(), "record.paste", callArgs)
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.reloadCache()
			if pasted, okP := res.Data.(domain.Record); okP {
				if td := a.activeTodayFilterDate(); td != "" {
					_, _ = a.store.Patch(context.Background(), pasted.Ref(), map[string]any{
						"todayDate":    td,
						"todayHistory": []string{td},
					})
					a.reloadCache()
				}
				if a.tasksModalOpen() {
					a.tellModal(overlayTasks, page.Show{Record: pasted})
				} else {
					a.tell(pageTasks, page.Show{Record: pasted})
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
		outdent := actionID == "task.outdent"
		switch {
		case a.tasksModalOpen():
			a.tellModal(overlayTasks, tasks.Indent(outdent))
		case a.ui.page == pageTasks:
			a.tell(pageTasks, tasks.Indent(outdent))
		case ok && rec.Kind == "task":
			a.runAction(actionID, map[string]any{"id": rec.ID})
			a.refreshCacheIfNeeded()
			a.tell(pageTasks, page.Show{Record: rec})
		}
		return

	case "pipeline.attach_step":
		selPipe, found := a.selectedPipeline()
		if !found {
			a.setStatus("No pipelines available", true)
			return
		}
		a.openAttachStepPicker(selPipe)
		return
	case "pipeline.detach_step":
		if pipeID := a.pipelineChoice("pipeline"); pipeID != "" && ok && rec.Kind == "step" {
			a.runAction("pipeline.detach_step", map[string]any{"pipelineId": pipeID, "stepId": rec.ID})
		}
		return
	case "pipeline.pick":
		if id := domain.FormatValue(args["id"]); id != "" {
			for i, pl := range a.ui.cache.pipelines {
				if pl.ID == id {
					a.openHostedPage(pagePipelines, pipelines.Switch(i))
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
			a.openPicker("Attach to task", "Choose task (or type new task title to create & assign)", a.taskPickerItems(false), func(it picker.Item) { a.runAction(actionID, map[string]any{"id": rec.ID, "taskId": it.ID}) })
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
	case "shell.run":
		if strings.TrimSpace(domain.FormatValue(args["command"])) == "" {
			a.openShellRunnerDialog()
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

	case "web.open":
		a.openWebUI()
		return

	case "app.send":
		if hasAppSendInput(args) {
			a.runAction("app.send", args)
			return
		}
		a.openInputDialog("Send Keystrokes", "Key sequence (e.g. g 3, j j enter, ctrl+k, esc)", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("app.send", map[string]any{"keys": val})
		})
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
		a.openPicker("Assign Task to "+rec.Title(), "Fuzzy search tasks (or type new task title to create & assign)", a.taskPickerItems(false), func(it picker.Item) {
			a.runAction("pane.assign_task", map[string]any{"id": rec.ID, "taskId": it.ID})
		})
		a.enablePickerCreate("task")
		return

	case "turn.reply":
		if domain.FormatValue(args["text"]) == "" && ok && rec.Kind == "turn" {
			a.startReply(rec)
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
		items := make([]picker.Item, 0, len(pipes))
		for _, p := range pipes {
			steps := pipeline.LoadSteps(context.Background(), a.store, p)
			items = append(items, picker.Item{
				ID:     p.ID,
				Label:  p.Title(),
				Badge:  fmt.Sprintf("%d steps", len(steps)),
				Detail: truncateTitle(p.StringProp("description"), 56),
				Color:  "cyan",
			})
		}
		taskID := rec.ID
		taskTitle := rec.Title()
		a.openPicker("Run Pipeline on "+truncateTitle(taskTitle, 32), "Fuzzy search reusable pipelines (or type new name to create & run)", items, func(chosen picker.Item) {
			a.pipeline.RunAsyncForTask(chosen.ID, taskID)
			if !a.stayOnTasksOnSpawn() {
				a.ui.page = pagePipelines
				a.setStatus("Started "+chosen.Label+" on "+truncateTitle(taskTitle, 28), false)
			} else {
				a.setStatus("Started "+chosen.Label+" on "+truncateTitle(taskTitle, 28)+" (g 5 Pipelines)", false)
			}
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
			if runID := a.pipelineChoice("run"); runID != "" {
				if args == nil {
					args = map[string]any{}
				}
				args["runId"] = runID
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
					a.tell(pageAgents, agents.Jump(pid))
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
	setPreset := func(k, v string) {
		if v == "" {
			return
		}
		if preset == nil {
			preset = map[string]any{}
		}
		preset[k] = v
	}
	if rec, ok := a.focusedRecord(); ok {
		parentPaneID := ""
		switch rec.Kind {
		case "pane":
			parentPaneID = rec.ID
		case "turn":
			parentPaneID = rec.StringProp("paneId")
		}
		if parentPaneID != "" {
			setPreset("parentId", parentPaneID)
			if tid := rec.StringProp("taskId"); tid != "" {
				setPreset("taskId", tid)
			}
		}
		if rec.Kind == "project" {
			setPreset("projectId", rec.ID)
		} else if projs := a.projectsForRecord(rec.Ref()); len(projs) > 0 {
			setPreset("projectId", projs[0].ID)
		}
	}
	if preset["projectId"] == nil {
		if activeProj := a.activeProjectID(); activeProj != "" {
			setPreset("projectId", activeProj)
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

func (a *App) stayOnTasksOnSpawn() bool {
	return (a.baseFacts().Page == string(pageTasks) || a.tasksModalOpen()) && a.settingBool("ui.tasks_stay_on_spawn", true)
}

func (a *App) openWebUI() {
	url := ""
	if a.mux != nil {
		type webURLProvider interface{ WebURL() string }
		if wp, ok := a.mux.(webURLProvider); ok {
			url = strings.TrimSpace(wp.WebURL())
		}
	}
	if url == "" {
		if a.localWebSrv == nil {
			ws := web.NewServer(a.store, a.catalog, a.mux, a.dispatcher, os.Getenv("BRIGHT_WEB_ADDR"))
			u, err := ws.Start()
			if err != nil {
				a.setStatus("Start Web UI failed: "+err.Error(), true)
				return
			}
			a.localWebSrv = ws
			url = u
		} else {
			url = a.localWebSrv.URL()
		}
	}
	if err := web.OpenBrowser(url); err != nil {
		a.setStatus("Web UI at "+url+" (open browser failed: "+err.Error()+")", true)
		return
	}
	a.setStatus("Opened Web UI -> "+url, false)
}

func (a *App) launchAndFocusShellPane(actionID string, callArgs map[string]any, statusLabel string) {
	res, err := a.dispatcher.Execute(context.Background(), actionID, callArgs)
	if err != nil {
		a.setStatus("Shell command failed: "+err.Error(), true)
		return
	}
	a.reloadCache()
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		a.tell(pageAgents, agents.Jump(rec.ID))
	}
	if a.stayOnTasksOnSpawn() {
		a.setStatus("Running in new zsh: "+truncateTitle(statusLabel, 42)+" (g 3 Agents)", false)
		return
	}
	if a.ui.page != pageAgents {
		a.pushNavHistory()
		a.ui.page = pageAgents
	}
	a.tell(pageAgents, agents.Terminals())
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
		if activeProj := a.activeProjectID(); activeProj != "" {
			callArgs["projectId"] = activeProj
		}
		a.launchAndFocusShellPane("pane.run_shell", callArgs, cmdText)
	})
}

func (a *App) openStarredCommandsPicker() {
	taskID, parentID, cwd := a.shellContextDefaults()
	var items []picker.Item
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
				items = append(items, picker.Item{
					ID:     rec.ID,
					Label:  "★ " + rec.Title(),
					Badge:  "zsh",
					Detail: detail,
					Color:  "emerald",
				})
			}
		}
	}
	items = append(items, picker.Item{
		ID:     "__new__",
		Label:  "+ Save new CLI command…",
		Badge:  "new",
		Detail: "Create a saved CLI command (star with * to show here)",
		Color:  "cyan",
	})
	hint := "Choose a starred command · Enter opens a new zsh shell & runs it"
	if len(items) == 1 {
		hint = "No starred CLI commands yet · Enter to save one (or star any command with *)"
	}
	a.openPicker("Starred CLI Commands", hint, items, func(chosen picker.Item) {
		if chosen.ID == "__new__" {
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
		callArgs := map[string]any{"id": chosen.ID}
		if taskID != "" {
			callArgs["taskId"] = taskID
		}
		if parentID != "" {
			callArgs["parentId"] = parentID
		}
		if cwd != "" {
			callArgs["cwd"] = cwd
		}
		a.launchAndFocusShellPane("command.run", callArgs, strings.TrimPrefix(chosen.Label, "★ "))
	})
}
func (a *App) runAction(actionID string, args map[string]any) error {
	if handled, err := a.HandleSafePaneArchive(actionID, args); handled {
		return err
	}
	res, err := a.dispatcher.Execute(context.Background(), actionID, args)
	if err != nil {
		a.setStatus(err.Error(), true)
		return err
	}
	if actionID == "record.delete" || actionID == "pane.stop" {
		if id, ok := args["id"].(string); ok && id == a.composer.Target() {
			a.composer.SetTarget("")
		}
		a.tell(pageAgents, agents.Pane(clampIdx(a.agentPane(), len(a.mux.List()))))
	}
	if res.Message != "" {
		a.setStatus(res.Message, false)
	}
	if res.UIEffect == "focus_agents" {
		if rec, ok := res.Data.(domain.Record); ok && rec.Kind == "pane" && rec.ID != "" {
			a.tell(pageAgents, agents.Jump(rec.ID))
		}
		if a.stayOnTasksOnSpawn() {
			if res.Message != "" {
				a.setStatus(res.Message+" (g 3 Agents)", false)
			}
		} else {
			a.ui.page = pageAgents
		}
	} else if res.UIEffect == "rule.create_guided" {
		a.openGuidedRulePicker()
	} else if res.UIEffect == "bulk.apply" {
		a.openBulkActionsPicker()
	} else if res.UIEffect == "pane.spawn_shell" {
		_, _ = a.SpawnCompanionPane(false)
	} else if res.UIEffect == "pane.spawn_editor" {
		_, _ = a.SpawnCompanionPane(true)
	} else if res.UIEffect == "ui.sandbox.open" {
		a.openSandboxPage()
	} else if res.UIEffect == "page.open" {
		if rec, ok := res.Data.(domain.Record); ok && rec.Kind == "page" && rec.ID != "" {
			a.openCustomPage(rec.ID)
		} else {
			a.openCustomPagesPicker()
		}
	}
	return nil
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
				a.switchPage(p.id)
				return dispatch.Result{Message: "Page -> " + p.label}, true, nil
			}
		}
		if target == string(pageFiles) {
			a.switchPage(pageFiles)
			return dispatch.Result{Message: "Page -> File Picker Prototypes"}, true, nil
		}
		if target == string(pageReplay) {
			a.switchPage(pageReplay)
			return dispatch.Result{Message: "Page -> Replay Player & Editor"}, true, nil
		}
		if target == string(pageActivity) {
			a.switchPage(pageActivity)
			return dispatch.Result{Message: "Page -> Activity & Background History"}, true, nil
		}
		if target == string(pagePrompts) {
			a.switchPage(pagePrompts)
			return dispatch.Result{Message: "Page -> Saved Prompts"}, true, nil
		}
		if target == string(pageToday) {
			a.switchPage(pageToday)
			return dispatch.Result{Message: "Page -> Today"}, true, nil
		}
		if target == string(pageSchedules) {
			a.switchPage(pageSchedules)
			return dispatch.Result{Message: "Page -> Schedules"}, true, nil
		}
		return dispatch.Result{}, true, fmt.Errorf("unknown page %q", target)
	case "today.open_page":
		a.switchPage(pageToday)
		return dispatch.Result{Message: "Page -> Today (" + a.activeTodayDate() + ")"}, true, nil
	case "today.open_modal":
		a.openModal(overlayToday, page.Show{})
		return dispatch.Result{Message: "Opened Today modal"}, true, nil
	case "ui.page.schedules":
		a.switchPage(pageSchedules)
		return dispatch.Result{Message: "Page -> Schedules & Background Monitor"}, true, nil
	case "ui.page.files":
		a.switchPage(pageFiles)
		return dispatch.Result{Message: "Page -> File Picker Prototypes (tab/v/1-5 cycle)"}, true, nil
	case "ui.page.replay":
		a.switchPage(pageReplay)
		return dispatch.Result{Message: "Page -> Replay Player & Checklist Editor (o setup · e checklist)"}, true, nil
	case "ui.page.activity":
		a.switchPage(pageActivity)
		return dispatch.Result{Message: "Page -> Activity & Background History (f/tab category · / search · enter show · r refresh)"}, true, nil
	case "ui.page.prompts":
		a.switchPage(pagePrompts)
		return dispatch.Result{Message: "Page -> Saved Prompts (l/enter drill · h/bksp back · n new · r run)"}, true, nil
	case "ui.page.pin":
		_, msg, err := a.togglePinPage(domain.FormatValue(args["page"]))
		return dispatch.Result{Message: msg}, true, err
	case "ui.page.pins":
		a.openPagePinsEditor()
		return dispatch.Result{Message: "Opened Page Pins & Tailored Editors"}, true, nil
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
	case "ui.sandbox.open", sandbox.BindAction:
		return a.handleSandboxAction(actionID, args)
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
			a.reloadCache()
			return dispatch.Result{Message: "Filtered by #" + a.ui.activeTagFilter}, true, nil
		}
		a.openTagFilterPicker()
		return dispatch.Result{Message: "Tag filter picker"}, true, nil
	case "ui.filter_project":
		if projArg, ok := args["project"].(string); ok && strings.TrimSpace(projArg) != "" {
			a.ui.activeProjectFilter = strings.TrimSpace(projArg)
			a.reloadCache()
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
	case "ui.contextual_settings":
		res, err := a.execContextualSettings(args)
		return res, true, err
	case "ui.indicators.help":
		msg, err := a.openIndicatorsModal()
		return dispatch.Result{Message: msg}, true, err
	case "attachment.paste":
		recs, err := a.pasteClipboardAttachment()
		if err != nil {
			return dispatch.Result{}, true, err
		}
		return dispatch.Result{Message: formatAttachmentToast(recs), Data: recs}, true, nil
	case "scope.pick":
		if id := strings.TrimSpace(domain.FormatValue(args["id"])); id != "" {
			a.switchScope(id)
			return dispatch.Result{Message: "Switched scope -> " + id}, true, nil
		}
		a.openScopePicker()
		return dispatch.Result{Message: "Scope picker"}, true, nil
	case "ui.quit":
		a.quit.Store(true)
		return dispatch.Result{Message: "Quitting bright"}, true, nil
	case "app.about":
		a.openAboutModal()
		return dispatch.Result{Message: "Opened About modal"}, true, nil
	case "app.upgrade":
		msg, err := a.triggerLocalUpgrade()
		return dispatch.Result{Message: msg}, true, err
	case "app.send":
		res, err := a.execAppSend(args)
		return res, true, err
	case "pane.attach":
		panes := a.visibleWorkspacePanes()
		if len(panes) == 0 && a.mux != nil {
			panes = a.mux.List()
		}
		if len(panes) == 0 {
			return dispatch.Result{}, true, fmt.Errorf("no live panes to attach (press n to spawn)")
		}
		target := panes[clampIdx(a.agentPane(), len(panes))]
		if id := domain.FormatValue(args["id"]); id != "" {
			if p, ok := a.mux.Get(id); ok {
				target = p
			}
		}
		if a.ui.overlay != overlayCard && a.ui.page != pageFeed {
			a.ui.page = pageAgents
		}
		a.terms.clearScroll(target.ID)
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
			a.tellModal(overlayCard, feed.CycleView())
			f, _ := a.modalFacts(overlayCard)
			return dispatch.Result{Message: "Expanded pane view -> " + f.Extra["viewLabel"]}, true, nil
		}
		rec, ok := a.actionRecord(actionID, args)
		if !ok || rec.Kind != "pane" {
			return dispatch.Result{}, true, fmt.Errorf("no focused pane")
		}
		a.tell(pageFeed, feed.CycleCardView(rec))
		return dispatch.Result{Message: "Pane view -> " + a.feedFacts().Extra["lastLabel"]}, true, nil
	case "pane.zoom":
		if a.ui.overlay == overlayCard {
			a.tellModal(overlayCard, feed.Zoom())
			return dispatch.Result{Message: fmt.Sprintf("Expanded card zoom=%v", a.cardModalZoomed())}, true, nil
		}
		return dispatch.Result{Message: fmt.Sprintf("Pane zoom=%v", a.toggleAgentsZoom())}, true, nil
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
			a.tellModal(overlayCard, feed.CycleView())
			f, _ := a.modalFacts(overlayCard)
			return dispatch.Result{Message: "Expanded card view -> " + f.Extra["viewLabel"]}, true, nil
		}
		rec, ok := a.actionRecord(actionID, args)
		if !ok || rec.Kind != "turn" {
			return dispatch.Result{}, true, fmt.Errorf("no focused turn")
		}
		a.tell(pageFeed, feed.CycleCardView(rec))
		return dispatch.Result{Message: "Card view -> " + a.feedFacts().Extra["lastLabel"]}, true, nil
	case "turn.toggle_expand", "pane.toggle_expand":
		a.toggleFeedExpand(a.actionRecord(actionID, args))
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
		a.tell(pageFeed, feed.ExpandAll())
		return dispatch.Result{Message: "Toggled expand all Feed cards"}, true, nil
	case "task.fold":
		state := strings.TrimSpace(domain.FormatValue(args["state"]))
		taskID := strings.TrimSpace(domain.FormatValue(args["id"]))
		if a.tasksModalOpen() {
			a.tellModal(overlayTasks, tasks.Fold(state, taskID))
		} else {
			a.tell(pageTasks, tasks.Fold(state, taskID))
		}
		return dispatch.Result{}, true, nil
	case "feed.toggle_signals":
		a.tell(pageFeed, feed.Filter("signals"))
		return dispatch.Result{Message: fmt.Sprintf("Feed signals view=%s", a.feedFacts().Extra["signals"])}, true, nil
	case "feed.filter_unread":
		a.tell(pageFeed, feed.Filter("unread"))
		return dispatch.Result{Message: fmt.Sprintf("Filter unread=%s", a.feedFacts().Extra["unread"])}, true, nil
	case "feed.filter_starred":
		a.tell(pageFeed, feed.Filter("starred"))
		return dispatch.Result{Message: fmt.Sprintf("Filter starred=%s", a.feedFacts().Extra["starred"])}, true, nil
	case "feed.filter_active":
		a.tell(pageFeed, feed.Filter("active"))
		return dispatch.Result{Message: fmt.Sprintf("Filter active=%s", a.feedFacts().Extra["active"])}, true, nil
	case "feed.filter_live":
		a.tell(pageFeed, feed.Filter("live"))
		return dispatch.Result{Message: fmt.Sprintf("Filter live panes only (hide exited)=%s", a.feedFacts().Extra["liveOnly"])}, true, nil
	case "feed.filter_task":
		a.tell(pageFeed, feed.Filter("task"))
		return dispatch.Result{Message: fmt.Sprintf("Filter this task=%s", a.feedFacts().Extra["taskOnly"])}, true, nil
	case "feed.filter_reset":
		a.tell(pageFeed, feed.Filter("reset"))
		return dispatch.Result{Message: "Cleared all Feed filters"}, true, nil
	case "turn.open_pane":
		rec, ok := a.actionRecord(actionID, args)
		if !ok || rec.Kind != "turn" {
			return dispatch.Result{}, true, fmt.Errorf("no focused turn")
		}
		pid := rec.StringProp("paneId")
		if pid == "" {
			return dispatch.Result{}, true, fmt.Errorf("turn %s has no linked live pane", rec.ID)
		}
		if p, ok := a.mux.Get(pid); ok {
			a.openHostedPage(pageAgents, agents.Jump(pid))
			return dispatch.Result{Message: "Opened live pane " + p.Title}, true, nil
		}
		return dispatch.Result{}, true, fmt.Errorf("pane %s is no longer running", pid)
	}
	return dispatch.Result{}, false, nil
}

func (a *App) toggleFeedExpand(rec domain.Record, ok bool) {
	if !ok || (rec.Kind != "turn" && rec.Kind != "pane") {
		return
	}
	if a.ui.page == pageFeed || rec.Kind == "pane" {
		if a.ui.overlay == overlayCard && a.cardModalRef() == rec.Ref() {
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

func (a *App) switchPage(id pageID) {
	if a.ui.page != id {
		a.pushNavHistory()
	}
	a.ui.page = id
}

func (a *App) stepPage(delta int) {
	tabs := a.topBarTabs()
	if len(tabs) == 0 {
		return
	}
	cur := -1
	for i, tab := range tabs {
		if a.isTabActive(tab) {
			cur = i
			break
		}
	}
	var next int
	if cur < 0 {
		if delta >= 0 {
			next = 0
		} else {
			next = len(tabs) - 1
		}
	} else {
		next = (cur + delta + len(tabs)) % len(tabs)
	}
	target := tabs[next]
	if target.id == pageCustom && target.customID != "" {
		a.openCustomPage(target.customID)
		return
	}
	a.switchPage(target.id)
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

func (a *App) taskPickerItems(includeAll bool) []picker.Item {
	var items []picker.Item
	if includeAll {
		items = append(items, picker.Item{
			ID:     "",
			Label:  "All Workspaces (every pane)",
			Badge:  "ALL",
			Detail: fmt.Sprintf("%d live", len(a.mux.List())),
			Color:  "cyan",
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
		items = append(items, picker.Item{
			ID:     t.ID,
			Label:  indent + title,
			Badge:  strings.ToUpper(t.StringProp("priority")),
			Detail: t.StringProp("status"),
			Color:  t.StringProp("status"),
		})
	}
	return items
}

func (a *App) openTaskPickerForFeed() {
	items := append([]picker.Item{{
		ID:     "",
		Label:  "None (no task)",
		Badge:  "NONE",
		Detail: "Send without linking a task (resets to none after submit)",
		Color:  "muted",
	}}, a.taskPickerItems(false)...)
	a.openPicker("Pick Task for Prompt", "Choose None, pick a task, or type a new task title (resets after submit)", items, func(it picker.Item) {
		a.composer.SetTask(it.ID)
		if it.ID == "" {
			a.setStatus("Feed task -> none", false)
		} else {
			a.setStatus("Feed task -> "+strings.TrimSpace(it.Label), false)
		}
	})
	a.enablePickerCreate("task")
}

func (a *App) openTargetPickerForFeed() {
	items := []picker.Item{{
		ID:     "",
		Label:  "New pane (spawn fresh agent session)",
		Badge:  "NEW",
		Detail: a.activeProfile().Title(),
		Color:  "emerald",
	}}
	for _, p := range a.mux.List() {
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  p.Title,
			Badge:  p.Status,
			Detail: a.taskTitleByID(p.TaskID),
			Color:  p.Status,
		})
	}
	a.openPicker("Pick Target Pane (1 prompt)", "Fuzzy search live panes or type title to spawn & target (resets after send)", items, func(it picker.Item) {
		a.composer.SetTarget(it.ID)
		if it.ID == "" {
			a.setStatus("Target -> New pane", false)
		} else {
			a.setStatus("Target -> "+it.Label+" (1 prompt)", false)
		}
	})
	a.enablePickerCreate("pane")
}

func (a *App) openProfilePickerForFeed() {
	var items []picker.Item
	for _, p := range a.ui.cache.profiles {
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  p.Title(),
			Badge:  p.StringProp("harness"),
			Detail: p.StringProp("effort") + " · " + p.StringProp("permissionMode"),
			Color:  "violet",
		})
	}
	a.openPicker("Pick Model Profile", "Fuzzy search profiles", items, func(it picker.Item) {
		a.composer.SetProfile(it.ID)
		a.setStatus("Profile -> "+it.Label, false)
	})
}

func (a *App) openWorkspacePicker() {
	a.openPicker("Switch Agent Workspace", "Filter panes by Task (fuzzy search)", a.taskPickerItems(true), func(it picker.Item) {
		a.tell(pageAgents, agents.Workspace(it.ID))
		if it.ID == "" {
			a.setStatus("Workspace -> All Panes", false)
		} else {
			a.setStatus("Workspace -> "+strings.TrimSpace(it.Label), false)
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
		arts = a.feedSignalFallback()
		scopeLabel = "All Workspace"
	}
	if len(arts) == 0 {
		a.setStatus("No captured artifacts yet", false)
		return
	}
	byKey := map[string]domain.Record{}
	var items []picker.Item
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
		items = append(items, picker.Item{
			ID:     key,
			Label:  art.Title(),
			Badge:  icon + " " + strings.ToUpper(art.Kind),
			Detail: detail,
			Color:  colName,
		})
	}
	a.openPicker("Artifacts · "+truncateTitle(scopeLabel, 32), "Enter to open / answer / copy / inspect", items, func(chosen picker.Item) {
		art, found := byKey[chosen.ID]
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
		a.openHostedPage(pageData, data.Table())
		a.setStatus("Inspecting "+art.Ref().String(), false)
	}
}

func (a *App) loadComposerDraft() {
	if a.store == nil {
		return
	}
	rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "draft", ID: "composer"})
	if err != nil {
		return
	}
	var history []string
	if hist, ok := rec.Props["history"].([]any); ok {
		for _, item := range hist {
			if s, ok := item.(string); ok {
				history = append(history, s)
			}
		}
	}
	a.composer.Load(rec.StringProp("text"), history)
}

func (a *App) saveComposerDraft() {
	if a.store == nil {
		return
	}
	_, _ = a.store.Upsert(context.Background(), "draft", "composer", map[string]any{
		"title":   "Feed Prompt Draft",
		"text":    a.composer.Text(),
		"history": a.composer.History(),
	})
}

func (a *App) recordPromptHistory(text string) {
	a.composer.RecordHistory(text)
}

func (a *App) submitFeedPrompt() {
	text := strings.TrimSpace(a.composer.Text())
	if text != "" {
		// Always preserve in prompt history BEFORE attempting send/spawn so text can NEVER be lost.
		a.composer.RecordHistory(text)
	}

	if tgt := a.composer.Target(); tgt != "" {
		if text == "" {
			a.setStatus("Nothing typed to send (clear Target with t to launch a blank pane)", false)
			return
		}
		res, err := a.dispatcher.Execute(context.Background(), "pane.send", map[string]any{"id": tgt, "text": text})
		if err != nil {
			// Target pane may have exited — KEEP the prompt intact and reset stale target!
			a.composer.SetTarget("")
			a.saveComposerDraft()
			a.setStatus("Send failed ("+err.Error()+") — prompt kept! Press Enter to launch fresh pane", true)
			return
		}
		a.tell(pageFeed, feed.ResetPaneTurn(tgt))
		a.composer.ResetAfterSubmit(true)
		a.tell(pageFeed, feed.ResetAfterSubmit())
		a.saveComposerDraft()
		a.setStatus(res.Message, false)
		return
	}
	prof := a.activeProfile()
	harness := prof.StringProp("harness")
	if harness == "" {
		harness = a.defaultHarness()
	}
	taskID := a.composer.Task()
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
	spawnArgs := map[string]any{
		"harness": harness,
		"title":   paneTitle,
		"taskId":  taskID,
		"prompt":  fullPrompt,
	}
	if activeProj := a.activeProjectID(); activeProj != "" && taskID == "" {
		spawnArgs["projectId"] = activeProj
	}
	res, err := a.dispatcher.Execute(context.Background(), "pane.spawn", spawnArgs)
	if err != nil {
		// NEVER clear composer when spawn fails!
		a.saveComposerDraft()
		a.setStatus("Agent spawn failed ("+err.Error()+") — prompt kept in composer", true)
		return
	}
	a.composer.ResetAfterSubmit(text != "")
	if text != "" {
		a.saveComposerDraft()
	}
	a.tell(pageFeed, feed.ResetAfterSubmit())
	a.setStatus(res.Message, false)
}

func truncateTitle(s string, max int) string { return render.Truncate(s, max) }

func (a *App) setStatus(msg string, isErr bool) {
	a.ui.statusMsg = msg
	a.ui.statusIsErr = isErr
}

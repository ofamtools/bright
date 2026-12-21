package app

import (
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
	"bright/internal/render"
	"bright/internal/scheduler"
	"bright/internal/signals"
	"bright/internal/store"
	"bright/internal/vt"

	"golang.org/x/term"
)

// App is the strictly encapsulated interactive TUI runtime.
// It runs zero blocking I/O on the UI loop, coalesces streaming PTY updates at 60Hz,
// and flushes minimal Mode-2026 cell diffs in a single write syscall per frame.
type App struct {
	store      *store.Store
	catalog    *catalog.Catalog
	keymap     *keymap.Resolver
	mux        *mux.Multiplexer
	pipeline   *pipeline.Engine
	scheduler  *scheduler.Engine
	signals    *signals.Extractor
	dispatcher *dispatch.Dispatcher
	screen     *render.Screen
	ui         *uiState
	demo       bool

	dirtyCh chan struct{}
	quit    atomic.Bool
}

// Options configures a new App instance.
type Options struct {
	Store      *store.Store
	Catalog    *catalog.Catalog
	Mux        *mux.Multiplexer
	Pipeline   *pipeline.Engine
	Scheduler  *scheduler.Engine
	Dispatcher *dispatch.Dispatcher
	Demo       bool
}

// New creates a strictly encapsulated TUI App wired to the unified Store, Catalog,
// Multiplexer, Pipeline Engine, Scheduler, Signal Extractor, and Dispatcher.
func New(opts Options) *App {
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
		demo:       opts.Demo,
		dirtyCh:    make(chan struct{}, 1),
	}
	a.dispatcher.SetUIHandler(a.handleUIAction)
	if a.mux != nil {
		a.mux.SetDirtyCallback(func(_ string) {
			a.markDirty()
		})
		a.mux.SetStateChangeCallback(a.onPaneStateChange)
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
	_, _ = a.store.Upsert(ctx, "pane", info.ID, map[string]any{
		"title":     info.Title,
		"harness":   info.Harness,
		"model":     info.Model,
		"runStatus": info.Status,
		"command":   info.Command,
		"cwd":       info.Cwd,
		"taskId":    info.TaskID,
	})

	turns, err := a.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": info.ID}, Limit: 1})
	if err == nil && len(turns) > 0 {
		tr := turns[0]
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
			if info.ExitCode != 0 {
				newStatus = "failed"
			} else {
				newStatus = "done"
			}
		}
		tail := cleanTailLines(plainText, 12)
		patch := map[string]any{"status": newStatus}
		if tail != "" {
			patch["response"] = tail
		}
		_, _ = a.store.Patch(ctx, tr.Ref(), patch)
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
		if a.scheduler != nil {
			a.scheduler.Stop()
		}
		if a.mux != nil {
			a.mux.StopAll()
		}
	}()

	if a.scheduler != nil {
		a.scheduler.Start()
	}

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
					return nil
				}
			}
			// Immediate sub-millisecond render on every keypress for zero input lag!
			a.renderAndFlush(os.Stdout)
			needsRender = false
		case <-a.dirtyCh:
			needsRender = true
		case <-frameTick.C:
			if needsRender {
				a.renderAndFlush(os.Stdout)
				needsRender = false
			}
		}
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

	sw, sh := a.screen.Size()
	pal := a.ui.cache.palette
	a.screen.BeginFrame(pal.Bg)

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

	if a.ui.tasksDrawerOpen && sw >= 100 {
		drawerW := 32
		a.drawTasksDrawer(render.Rect{X: 0, Y: bodyY, W: drawerW, H: bodyH}, pal)
		leftX = drawerW
		availW -= drawerW
	}

	inspW := 0
	if a.ui.inspectorOpen && availW >= 86 {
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
	}

	if inspW > 0 {
		a.drawInspector(render.Rect{X: leftX + availW, Y: bodyY, W: inspW, H: bodyH}, pal, facts)
	}

	// 3. Universal Reusable Overlay (Palette / Actions / Help / Input)
	if a.ui.overlay != overlayNone {
		a.drawOverlay(render.Rect{X: 0, Y: bodyY, W: sw, H: bodyH}, pal, facts)
	}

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
		label := fmt.Sprintf("[%s] %s", p.num, p.label)
		if p.id == a.ui.page {
			x = a.screen.DrawBadge(x, 0, sw-28, label, pal.Bg, pal.Accent, true) + 1
		} else {
			x = a.screen.DrawText(x, 0, sw-28-x, label+" ", pal.Muted, pal.Surface, 0) + 1
		}
	}

	// Right-aligned live status: Pomodoro countdown + open questions + minor mode + major mode + frame telemetry
	right := fmt.Sprintf("%.1fms", float64(a.ui.lastFrameUs)/1000.0)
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
	}
	rx := sw - len(right) - 2
	a.screen.DrawText(rx, 0, len(right)+1, right, pal.Muted, pal.Surface, 0)
	rx -= len(modeLabel) + 3
	if rx > x {
		a.screen.DrawBadge(rx, 0, rx+len(modeLabel)+2, modeLabel, modeFG, modeBG, true)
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
			rx -= len(pLabel) + 3
			if rx > x {
				a.screen.DrawBadge(rx, 0, rx+len(pLabel)+2, pLabel, pal.Bg, pBG, true)
			}
		}
	}
	if openQ := a.openAgentQuestionCount(); openQ > 0 {
		qLabel := fmt.Sprintf("? %dQ", openQ)
		rx -= len(qLabel) + 3
		if rx > x {
			a.screen.DrawBadge(rx, 0, rx+len(qLabel)+2, qLabel, pal.Bg, pal.Amber, true)
		}
	}
	if len(facts.MinorModes) > 0 {
		minorTxt := "λ " + strings.Join(facts.MinorModes, ",") + " "
		if rx-len(minorTxt)-1 > x {
			a.screen.DrawText(rx-len(minorTxt)-1, 0, len(minorTxt), minorTxt, pal.Emerald, pal.Surface, 0)
		}
	}
}

func (a *App) drawBottomBar(sw, y int, pal render.Palette, facts domain.Facts) {
	a.screen.FillRect(render.Rect{X: 0, Y: y, W: sw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	x := 1

	if a.ui.searchEditing {
		x = a.screen.DrawText(x, y, sw-2, "/ "+a.ui.searchBuf.String()+"  (enter apply · esc clear · Readline)", pal.Amber, pal.Surface, vt.AttrBold)
		a.screen.SetCursor(3+min(a.ui.searchBuf.Cursor(), sw-6), y, true)
		return
	}
	if a.ui.vimCount > 0 {
		x = a.screen.DrawBadge(x, y, sw, fmt.Sprintf("COUNT: %d", a.ui.vimCount), pal.Bg, pal.Cyan, true) + 2
	}
	if pending := a.keymap.Pending(); pending != "" {
		x = a.screen.DrawBadge(x, y, sw, "CHORD: "+pending+" …", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.leaderPending {
		x = a.screen.DrawBadge(x, y, sw, "LEADER ctrl+a … (d detach | any outside key)", pal.Bg, pal.Amber, true) + 2
	}
	if a.ui.statusMsg != "" {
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
			a.ui.searchBuf.Clear()
		case "enter":
			if a.ui.pasting {
				a.ui.searchBuf.InsertText(" ")
			} else {
				a.ui.searchEditing = false
			}
		default:
			a.ui.searchBuf.HandleReadline(k)
		}
		return
	}

	// 4. Inline Outliner Task Editing (Tasks Drawer OR [4] Tasks) — full GNU Readline!
	if a.ui.taskEditing && a.ui.majorMode == "insert" {
		a.handleTaskEditKey(k)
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
		case "ctrl+p", "up":
			a.composerHistoryStep(-1)
		case "ctrl+n", "down":
			a.composerHistoryStep(1)
		default:
			if a.ui.composerBuf.HandleReadline(k) {
				a.ui.composerHistIdx = len(a.ui.composerHistory)
				if !a.ui.pasting {
					a.saveComposerDraft()
				}
			}
		}
		return
	}

	// 6. Normal mode Vim motions + data-driven keymap resolver
	a.handleNormalKey(k)
}

func (a *App) handleTerminalKey(k keymap.Key) {
	panes := a.mux.List()
	if len(panes) == 0 {
		a.ui.majorMode = "normal"
		a.ui.leaderPending = false
		return
	}
	pane := panes[clampIdx(a.ui.agentIdx, len(panes))]

	if a.ui.leaderPending {
		a.ui.leaderPending = false
		switch k.Name {
		case "d", "esc":
			a.ui.majorMode = "normal"
			a.setStatus("Detached from "+pane.Title, false)
			return
		case "ctrl+a":
			_ = a.mux.Write(pane.ID, []byte{0x01})
			return
		default:
			// Universal leader fallthrough: evaluate key as if in outside normal mode!
			a.ui.majorMode = "normal"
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
}

func (a *App) handleNormalKey(k keymap.Key) {
	// Esc clears any in-progress count, window prefix, or chord prefix.
	if k.Name == "esc" {
		a.ui.vimCount = 0
		a.ui.winPrefixPending = false
		a.keymap.Reset()
		return
	}

	// Vim window switching: ctrl+w w / ctrl+w h / ctrl+w l cycles Tasks Drawer <-> Main <-> Agents Context Sidebar.
	if a.ui.winPrefixPending {
		a.ui.winPrefixPending = false
		switch k.Name {
		case "w", "ctrl+w":
			if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
				a.ui.tasksDrawerFocus = false
				a.ui.agentContextFocus = false
			} else if a.ui.page == pageAgents && !a.ui.agentContextFocus {
				a.ui.agentContextFocus = true
			} else if a.ui.tasksDrawerOpen {
				a.ui.agentContextFocus = false
				a.ui.tasksDrawerFocus = true
			} else {
				a.ui.agentContextFocus = false
			}
			a.setStatus(a.focusPaneLabel(), false)
			return
		case "h", "left":
			if a.ui.page == pageAgents && a.ui.agentContextFocus {
				a.ui.agentContextFocus = false
				a.setStatus("Focus -> Agents Terminals", false)
			} else if a.ui.tasksDrawerOpen {
				a.ui.tasksDrawerFocus = true
				a.setStatus("Focus -> Tasks Drawer", false)
			}
			return
		case "l", "right":
			if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
				a.ui.tasksDrawerFocus = false
				a.setStatus("Focus -> Main ("+string(a.ui.page)+")", false)
			} else if a.ui.page == pageAgents {
				a.ui.agentContextFocus = true
				a.setStatus("Focus -> Pane Context & Artifacts", false)
			}
			return
		}
		return
	}
	if k.Name == "ctrl+w" {
		a.ui.winPrefixPending = true
		return
	}
	if k.Name == "backtab" && a.ui.tasksDrawerOpen {
		a.ui.tasksDrawerFocus = !a.ui.tasksDrawerFocus
		a.setStatus(a.focusPaneLabel(), false)
		return
	}

	// Alt+1..Alt+7 jump directly to pages 1..7 from anywhere.
	for _, p := range pageOrder {
		if k.Name == "alt+"+p.num {
			a.ui.vimCount = 0
			a.ui.page = p.id
			a.setStatus("Page -> "+p.label, false)
			return
		}
	}

	// When a `g` chord is pending: `g g` jumps to top (or `<count>gg`), `g 1..7` jumps to page.
	if a.keymap.Pending() == "g" {
		if k.Name == "g" {
			cnt := a.takeVimCount(0)
			a.keymap.Reset()
			if cnt > 0 {
				a.setCursorAbsolute(cnt - 1)
			} else {
				a.setCursorAbsolute(0)
			}
			return
		}
		for _, p := range pageOrder {
			if k.Name == p.num {
				a.ui.vimCount = 0
				a.keymap.Reset()
				a.ui.page = p.id
				a.setStatus("Page -> "+p.label, false)
				return
			}
		}
	}

	// Numeric Vim count accumulation (1..9 start count; 0 extends count, else BOL motion).
	if a.keymap.Pending() == "" && len(k.Name) == 1 && k.Name[0] >= '0' && k.Name[0] <= '9' {
		d := int(k.Name[0] - '0')
		if d > 0 || a.ui.vimCount > 0 {
			if a.ui.vimCount < 10000 {
				a.ui.vimCount = a.ui.vimCount*10 + d
			}
			return
		}
	}

	// Vim motions & page-local controls when no chord is pending
	if a.keymap.Pending() == "" {
		// Vertical Vim motions across EVERY page outside insert mode
		switch k.Name {
		case "j", "down":
			a.moveCursor(a.takeVimCount(1))
			return
		case "k", "up":
			a.moveCursor(-a.takeVimCount(1))
			return
		case "G":
			cnt := a.takeVimCount(0)
			if cnt > 0 {
				a.setCursorAbsolute(cnt - 1)
			} else {
				a.setCursorAbsolute(a.currentListLen() - 1)
			}
			return
		case "ctrl+d", "pgdn":
			a.moveCursor(a.takeVimCount(1) * 10)
			return
		case "ctrl+u", "pgup":
			a.moveCursor(-a.takeVimCount(1) * 10)
			return
		case "ctrl+f":
			a.moveCursor(a.takeVimCount(1) * 20)
			return
		case "ctrl+b":
			a.moveCursor(-a.takeVimCount(1) * 20)
			return
		case "H":
			a.ui.vimCount = 0
			a.setCursorAbsolute(0)
			return
		case "M":
			a.ui.vimCount = 0
			a.setCursorAbsolute(a.currentListLen() / 2)
			return
		case "L":
			a.ui.vimCount = 0
			a.setCursorAbsolute(a.currentListLen() - 1)
			return
		}

		// Effortless Outliner Task Editing in Tasks Drawer OR [4] Tasks
		if a.taskFocusActive() {
			switch k.Name {
			case "i", "a", "A", "enter":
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

		// Agents workspace switcher (`W`) opens fuzzy Task/Workspace Picker!
		if !a.ui.tasksDrawerFocus && a.ui.page == pageAgents && k.Name == "W" {
			a.ui.vimCount = 0
			a.openWorkspacePicker()
			return
		}
		if !a.ui.tasksDrawerFocus && a.ui.page == pagePipelines && a.ui.pipeFocusSteps {
			switch k.Name {
			case "o":
				a.ui.vimCount = 0
				a.openAddStepDialog()
				return
			case "J":
				a.ui.vimCount = 0
				if rec, ok := a.focusedRecord(); ok && rec.Kind == "step" {
					a.runAction("step.move", map[string]any{"id": rec.ID, "direction": "down"})
					a.moveCursor(1)
				}
				return
			case "K":
				a.ui.vimCount = 0
				if rec, ok := a.focusedRecord(); ok && rec.Kind == "step" {
					a.runAction("step.move", map[string]any{"id": rec.ID, "direction": "up"})
					a.moveCursor(-1)
				}
				return
			}
		}

		// Horizontal & word Vim motions on Feed composer buffer when in NORMAL mode
		if !a.ui.tasksDrawerFocus && a.ui.page == pageFeed {
			switch k.Name {
			case "i", "a", "A", "C", "D", "x", "u", "w", "b", "e", "0", "^", "$", "h", "l", "left", "right":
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
		case "h", "left":
			a.ui.vimCount = 0
			if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
				return
			}
			if a.ui.page == pageData {
				a.ui.dataSidebar = true
			} else if a.ui.page == pageConfig {
				a.ui.cfgTabIdx = (a.ui.cfgTabIdx + 4) % 5
				a.ui.cfgRowIdx = 0
			} else if a.ui.page == pagePipelines && len(a.ui.cache.pipelines) > 0 {
				a.ui.pipeIdx = (a.ui.pipeIdx + len(a.ui.cache.pipelines) - 1) % len(a.ui.cache.pipelines)
				a.ui.pipeRunIdx = 0
			} else if a.ui.page == pageAgents {
				a.moveCursor(-1)
			}
			return
		case "l", "right":
			a.ui.vimCount = 0
			if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
				a.ui.tasksDrawerFocus = false
				a.setStatus("Focus -> Main ("+string(a.ui.page)+")", false)
				return
			}
			if a.ui.page == pageData {
				a.ui.dataSidebar = false
			} else if a.ui.page == pageConfig {
				a.ui.cfgTabIdx = (a.ui.cfgTabIdx + 1) % 5
				a.ui.cfgRowIdx = 0
			} else if a.ui.page == pagePipelines && len(a.ui.cache.pipelines) > 0 {
				a.ui.pipeIdx = (a.ui.pipeIdx + 1) % len(a.ui.cache.pipelines)
				a.ui.pipeRunIdx = 0
			} else if a.ui.page == pageAgents {
				a.moveCursor(1)
			}
			return
		case "0", "^":
			a.ui.vimCount = 0
			a.setCursorAbsolute(0)
			return
		case "$":
			a.ui.vimCount = 0
			a.setCursorAbsolute(a.currentListLen() - 1)
			return
		case "w":
			a.moveCursor(a.takeVimCount(1) * 3)
			return
		case "b":
			a.moveCursor(-a.takeVimCount(1) * 3)
			return
		case "tab":
			a.ui.vimCount = 0
			if a.ui.page == pageFeed {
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
		case "enter":
			a.ui.vimCount = 0
			if a.ui.page == pageFeed {
				a.toggleFeedExpand()
				return
			}
			if a.ui.page == pageConfig {
				a.activateConfigRow()
				return
			}
			if a.ui.page == pageData && a.ui.dataSidebar {
				a.ui.dataSidebar = false
				return
			}
		}
	}

	// Data-driven Keymap Resolver (Vim major + Emacs stackable minor modes!)
	facts := a.currentFacts()
	res := a.keymap.Feed(k.Name, facts)
	if res.Pending {
		return
	}
	a.ui.vimCount = 0
	if res.Matched {
		a.executeBoundAction(res.Binding.Action, res.Binding.Args)
	}
}

func (a *App) executeBoundAction(actionID string, staticArgs map[string]any) {
	args := map[string]any{}
	for k, v := range staticArgs {
		args[k] = v
	}
	if rec, ok := a.focusedRecord(); ok {
		if _, has := args["id"]; !has {
			args["id"] = rec.ID
		}
		if _, has := args["kind"]; !has {
			args["kind"] = rec.Kind
		}
	}

	// Interactive prompt forms for actions that benefit from quick text entry
	switch actionID {
	case "record.set":
		rec, ok := a.focusedRecord()
		if !ok {
			a.setStatus("No focused record to edit", true)
			return
		}
		a.openInputDialog("Edit Property on "+rec.Ref().String(), "Enter key=value (adds new prop if absent)", "status=", func(val string) {
			parts := strings.SplitN(val, "=", 2)
			if len(parts) != 2 {
				a.setStatus("Format: key=value", true)
				return
			}
			a.runAction("record.set", map[string]any{"kind": rec.Kind, "id": rec.ID, "key": strings.TrimSpace(parts[0]), "value": strings.TrimSpace(parts[1])})
		})
		return

	case "record.create":
		kind := "task"
		if a.ui.page == pageData {
			kind = a.selectedDataKind()
		} else if a.ui.page == pageAgents {
			a.openSpawnDialog()
			return
		}
		a.openInputDialog("Create New "+kind, "Enter title (zero-migration record)", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("record.create", map[string]any{"kind": kind, "title": val})
		})
		return

	case "noun.define":
		a.openInputDialog("Define New Noun (Zero Migrations)", "Enter singular noun kind (e.g. deployment, incident, note)", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("noun.define", map[string]any{"kind": strings.TrimSpace(val)})
		})
		return

	case "pane.spawn":
		a.openSpawnDialog()
		return

	case "pane.send":
		rec, ok := a.focusedRecord()
		if !ok {
			return
		}
		a.openInputDialog("Prompt Pane "+rec.ID, "Enter prompt to send to live PTY", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("pane.send", map[string]any{"id": rec.ID, "text": val})
		})
		return

	case "pane.assign_task":
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "pane" {
			return
		}
		a.openPicker("Assign Task to "+rec.Title(), "Fuzzy search tasks", a.taskPickerItems(false), func(it pickerItem) {
			a.runAction("pane.assign_task", map[string]any{"id": rec.ID, "taskId": it.id})
		})
		return

	case "question.answer":
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "question" {
			return
		}
		a.openInputDialog("Answer: "+truncateTitle(rec.Title(), 46), "Enter answer (forwards straight to agent PTY if live)", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("question.answer", map[string]any{"id": rec.ID, "answer": val})
		})
		return

	case "task.add_subtask":
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "task" {
			return
		}
		a.openInputDialog("Add Subtask under "+rec.Title(), "Enter subtask title", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("task.add_subtask", map[string]any{"id": rec.ID, "title": val})
		})
		return

	case "task.run_pipeline":
		rec, ok := a.focusedRecord()
		if !ok || rec.Kind != "task" {
			return
		}
		pipes := a.ui.cache.pipelines
		if len(pipes) == 0 {
			a.setStatus("No reusable pipelines defined yet — add one on Pipelines page", true)
			return
		}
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
		a.openPicker("Run Pipeline on "+truncateTitle(taskTitle, 32), "Fuzzy search reusable pipelines (Enter to launch)", items, func(chosen pickerItem) {
			a.pipeline.RunAsyncForTask(chosen.id, taskID)
			a.ui.page = pagePipelines
			a.setStatus("Started "+chosen.label+" on "+truncateTitle(taskTitle, 28), false)
		})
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

	a.runAction(actionID, args)
}

func (a *App) openSpawnDialog() {
	a.openInputDialog("Spawn Agent Pane", "Format: harness [title]  (claude | codex | antigravity | omp | shell)", "claude ", func(val string) {
		fields := strings.Fields(val)
		if len(fields) == 0 {
			return
		}
		harness := fields[0]
		title := ""
		if len(fields) > 1 {
			title = strings.Join(fields[1:], " ")
		}
		a.runAction("pane.spawn", map[string]any{"harness": harness, "title": title})
		a.ui.page = pageAgents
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
	a.setStatus(res.Message, false)
	if res.UIEffect == "focus_agents" {
		a.ui.page = pageAgents
	}
}

func (a *App) handleUIAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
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
				a.ui.page = p.id
				return dispatch.Result{Message: "Page -> " + p.label}, true, nil
			}
		}
		return dispatch.Result{}, true, fmt.Errorf("unknown page %q", target)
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
		a.ui.overlayIdx = 0
		return dispatch.Result{Message: "Opened contextual help"}, true, nil
	case "ui.inspector.toggle":
		a.ui.inspectorOpen = !a.ui.inspectorOpen
		return dispatch.Result{Message: fmt.Sprintf("Inspector=%v", a.ui.inspectorOpen)}, true, nil
	case "ui.tasks_drawer.toggle":
		a.ui.tasksDrawerOpen = !a.ui.tasksDrawerOpen
		if a.ui.tasksDrawerOpen {
			// Opening the Tasks drawer immediately gives it focus!
			a.ui.tasksDrawerFocus = true
			return dispatch.Result{Message: "Tasks drawer focused (ctrl+w w main · o/O/enter edit)"}, true, nil
		}
		a.ui.tasksDrawerFocus = false
		if a.ui.taskEditing {
			a.commitTaskEdit()
		}
		return dispatch.Result{Message: "Tasks drawer closed"}, true, nil
	case "ui.search.open":
		a.ui.searchEditing = true
		return dispatch.Result{Message: "Filter mode"}, true, nil
	case "ui.quit":
		a.quit.Store(true)
		return dispatch.Result{Message: "Quitting bright"}, true, nil
	case "pane.attach":
		panes := a.mux.List()
		if len(panes) == 0 {
			return dispatch.Result{}, true, fmt.Errorf("no live panes to attach (press n to spawn)")
		}
		a.ui.page = pageAgents
		a.ui.majorMode = "terminal"
		return dispatch.Result{Message: "Attached live PTY (ctrl+a d to detach)"}, true, nil
	case "pane.zoom":
		a.ui.agentZoom = !a.ui.agentZoom
		return dispatch.Result{Message: fmt.Sprintf("Pane zoom=%v", a.ui.agentZoom)}, true, nil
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
	case "turn.toggle_expand":
		a.toggleFeedExpand()
		return dispatch.Result{Message: "Toggled Feed card expand"}, true, nil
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
	case "feed.filter_task":
		a.ui.feedTaskOnly = !a.ui.feedTaskOnly
		a.ui.feedIdx = 0
		return dispatch.Result{Message: fmt.Sprintf("Filter this task=%v", a.ui.feedTaskOnly)}, true, nil
	case "feed.filter_reset":
		a.ui.feedUnreadOnly = false
		a.ui.feedStarredOnly = false
		a.ui.feedActiveOnly = false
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
	if !ok || rec.Kind != "turn" {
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

func (a *App) currentListLen() int {
	if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
		return len(a.ui.cache.tasks)
	}
	switch a.ui.page {
	case pageFocus:
		return len(a.focusItems())
	case pageFeed:
		if a.ui.feedSignalsView {
			return len(a.feedSignalRecords())
		}
		return len(a.filteredTurns())
	case pageAgents:
		panes := a.visibleWorkspacePanes()
		if a.ui.agentContextFocus && len(panes) > 0 {
			p := panes[clampIdx(a.ui.agentIdx, len(panes))]
			return len(a.artifactsForPaneOrTask(p.ID, p.TaskID))
		}
		return len(panes)
	case pageTasks:
		return len(a.ui.cache.tasks)
	case pagePipelines:
		if a.ui.pipeFocusSteps {
			return len(a.stepsForSelectedPipeline())
		}
		runs := a.runsForSelectedPipeline()
		if len(runs) > 0 {
			return len(runs)
		}
		return len(a.ui.cache.pipelines)
	case pageData:
		if a.ui.dataSidebar {
			return len(a.dataKinds())
		}
		return len(a.ui.cache.dataRows)
	case pageConfig:
		return len(a.configTabRows())
	}
	return 0
}

func (a *App) setCursorAbsolute(pos int) {
	if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
		a.ui.taskIdx = clampIdx(pos, len(a.ui.cache.tasks))
		return
	}
	switch a.ui.page {
	case pageFocus:
		a.ui.focusIdx = clampIdx(pos, len(a.focusItems()))
	case pageFeed:
		if a.ui.feedSignalsView {
			a.ui.feedIdx = clampIdx(pos, len(a.feedSignalRecords()))
		} else {
			a.ui.feedIdx = clampIdx(pos, len(a.filteredTurns()))
		}
	case pageAgents:
		panes := a.visibleWorkspacePanes()
		if a.ui.agentContextFocus && len(panes) > 0 {
			p := panes[clampIdx(a.ui.agentIdx, len(panes))]
			a.ui.agentContextIdx = clampIdx(pos, len(a.artifactsForPaneOrTask(p.ID, p.TaskID)))
		} else {
			a.ui.agentIdx = clampIdx(pos, len(panes))
		}
	case pageTasks:
		a.ui.taskIdx = clampIdx(pos, len(a.ui.cache.tasks))
	case pagePipelines:
		if a.ui.pipeFocusSteps {
			a.ui.pipeStepIdx = clampIdx(pos, len(a.stepsForSelectedPipeline()))
		} else {
			runs := a.runsForSelectedPipeline()
			if len(runs) > 0 {
				a.ui.pipeRunIdx = clampIdx(pos, len(runs))
			} else {
				a.ui.pipeIdx = clampIdx(pos, len(a.ui.cache.pipelines))
			}
		}
	case pageData:
		if a.ui.dataSidebar {
			a.ui.dataKindIdx = clampIdx(pos, len(a.dataKinds()))
			a.ui.dataRowIdx = 0
		} else {
			a.ui.dataRowIdx = clampIdx(pos, len(a.ui.cache.dataRows))
		}
	case pageConfig:
		a.ui.cfgRowIdx = clampIdx(pos, len(a.configTabRows()))
	}
}

func (a *App) moveCursor(delta int) {
	if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
		a.ui.taskIdx = clampIdx(a.ui.taskIdx+delta, len(a.ui.cache.tasks))
		return
	}
	switch a.ui.page {
	case pageFocus:
		a.ui.focusIdx = clampIdx(a.ui.focusIdx+delta, len(a.focusItems()))
	case pageFeed:
		if a.ui.feedSignalsView {
			a.ui.feedIdx = clampIdx(a.ui.feedIdx+delta, len(a.feedSignalRecords()))
		} else {
			a.ui.feedIdx = clampIdx(a.ui.feedIdx+delta, len(a.filteredTurns()))
		}
	case pageAgents:
		panes := a.visibleWorkspacePanes()
		if a.ui.agentContextFocus && len(panes) > 0 {
			p := panes[clampIdx(a.ui.agentIdx, len(panes))]
			a.ui.agentContextIdx = clampIdx(a.ui.agentContextIdx+delta, len(a.artifactsForPaneOrTask(p.ID, p.TaskID)))
		} else {
			a.ui.agentIdx = clampIdx(a.ui.agentIdx+delta, len(panes))
		}
	case pageTasks:
		a.ui.taskIdx = clampIdx(a.ui.taskIdx+delta, len(a.ui.cache.tasks))
	case pagePipelines:
		if a.ui.pipeFocusSteps {
			a.ui.pipeStepIdx = clampIdx(a.ui.pipeStepIdx+delta, len(a.stepsForSelectedPipeline()))
		} else {
			runs := a.runsForSelectedPipeline()
			if len(runs) > 0 {
				a.ui.pipeRunIdx = clampIdx(a.ui.pipeRunIdx+delta, len(runs))
			} else {
				a.ui.pipeIdx = clampIdx(a.ui.pipeIdx+delta, len(a.ui.cache.pipelines))
			}
		}
	case pageData:
		if a.ui.dataSidebar {
			a.ui.dataKindIdx = clampIdx(a.ui.dataKindIdx+delta, len(a.dataKinds()))
			a.ui.dataRowIdx = 0
		} else {
			a.ui.dataRowIdx = clampIdx(a.ui.dataRowIdx+delta, len(a.ui.cache.dataRows))
		}
	case pageConfig:
		a.ui.cfgRowIdx = clampIdx(a.ui.cfgRowIdx+delta, len(a.configTabRows()))
	}
}

func (a *App) focusPaneLabel() string {
	if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
		return "Focus -> Tasks Drawer"
	}
	return "Focus -> Main (" + string(a.ui.page) + ")"
}

// --- Effortless Outliner Task Editing (Tasks Drawer & [4] Tasks) ---

func (a *App) startTaskEdit(trigger string) {
	a.refreshCacheIfNeeded()
	if len(a.ui.cache.tasks) == 0 {
		a.insertTaskRelative(false)
		return
	}
	idx := clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))
	tk := a.ui.cache.tasks[idx]
	a.ui.taskEditID = tk.ID
	a.ui.taskEditBuf.Set(tk.StringProp("title"))
	if trigger == "i" {
		// Position at start of line for `i`, end of line for `a`/`A`/`enter`.
		a.ui.taskEditBuf.HandleReadline(keymap.Key{Name: "ctrl+a"})
	}
	a.ui.taskEditing = true
	a.ui.majorMode = "insert"
}

func (a *App) commitTaskEdit() {
	if !a.ui.taskEditing {
		return
	}
	id := a.ui.taskEditID
	title := a.ui.taskEditBuf.String()
	a.ui.taskEditing = false
	a.ui.taskEditID = ""
	a.ui.majorMode = "normal"
	// Always save the task title verbatim — NEVER delete a blank task on Escape!
	if id != "" {
		_, _ = a.store.SetProperty(context.Background(), domain.Ref{Kind: "task", ID: id}, "title", title)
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
		// Enter saves the current task and creates a new blank task immediately below in INSERT mode.
		a.commitTaskEdit()
		a.insertTaskRelative(false)
		return

	case "backspace", "ctrl+h":
		// Backspace on a blank task deletes it and jumps to the end of the previous task in INSERT mode!
		if a.ui.taskEditBuf.Len() == 0 {
			a.refreshCacheIfNeeded()
			idx := clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))
			if idx > 0 {
				delID := a.ui.taskEditID
				prevTask := a.ui.cache.tasks[idx-1]
				if delID != "" {
					_ = a.store.Delete(context.Background(), domain.Ref{Kind: "task", ID: delID})
				}
				a.refreshCacheIfNeeded()
				// Find prevTask index after deletion and place cursor at end of its title.
				for i, t := range a.ui.cache.tasks {
					if t.ID == prevTask.ID {
						a.ui.taskIdx = i
						break
					}
				}
				a.ui.taskEditID = prevTask.ID
				a.ui.taskEditBuf.Set(prevTask.StringProp("title"))
				a.ui.taskEditing = true
				a.ui.majorMode = "insert"
				return
			}
		}
		a.ui.taskEditBuf.HandleReadline(k)
		return

	default:
		a.ui.taskEditBuf.HandleReadline(k)
	}
}

// insertTaskRelative inserts a new blank task either at the current slot (above=true, `O`,
// pushing current task down) or immediately below (above=false, `o` / `enter`), reindexing
// sibling order values deterministically and entering INSERT mode on the new blank task.
func (a *App) insertTaskRelative(above bool) {
	ctx := context.Background()
	a.refreshCacheIfNeeded()

	parentID := ""
	level := 1
	targetIdx := 0
	if len(a.ui.cache.tasks) > 0 {
		curIdx := clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))
		cur := a.ui.cache.tasks[curIdx]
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
	newRec, err := a.store.Create(ctx, "task", "", map[string]any{
		"title":    "",
		"status":   "todo",
		"priority": "p1",
		"level":    level,
		"parentId": parentID,
		"harness":  "claude",
	})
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
	if len(a.ui.cache.tasks) > 0 {
		curID = a.ui.cache.tasks[clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))].ID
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
	for i, t := range a.ui.cache.tasks {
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
			badge:  t.ID,
			detail: t.StringProp("status"),
			color:  t.StringProp("status"),
		})
	}
	return items
}

func (a *App) openTaskPickerForFeed() {
	a.openPicker("Pick Task for Prompt", "Type to fuzzy-filter hundreds of tasks", a.taskPickerItems(false), func(it pickerItem) {
		a.ui.composerTaskID = it.id
		a.setStatus("Feed task -> "+strings.TrimSpace(it.label), false)
	})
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
	a.openPicker("Pick Target Pane", "Fuzzy search live panes", items, func(it pickerItem) {
		a.ui.composerTgt = it.id
		if it.id == "" {
			a.setStatus("Target -> New pane", false)
		} else {
			a.setStatus("Target -> "+it.label, false)
		}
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
		items = append(items, pickerItem{
			id:     key,
			label:  art.Title(),
			badge:  strings.ToUpper(art.Kind),
			detail: detail,
			color:  artifactBadgeColor(art.Kind),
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

func artifactBadgeColor(kind string) string {
	switch kind {
	case "question":
		return "amber"
	case "pr":
		return "pink"
	case "document":
		return "emerald"
	case "snippet":
		return "violet"
	default:
		return "cyan"
	}
}

func (a *App) actOnArtifact(art domain.Record) {
	switch art.Kind {
	case "question":
		a.openInputDialog("Answer: "+truncateTitle(art.Title(), 46), "Enter answer (forwards straight to agent PTY if live)", art.StringProp("answer"), func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("question.answer", map[string]any{"id": art.ID, "answer": val})
		})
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
	a.openInputDialog("Add Step to "+selPipe.Title(), "Format: kind name  (agent|shell|gate|record)", "agent ", func(val string) {
		fields := strings.Fields(val)
		if len(fields) < 2 {
			a.setStatus("Format: kind name", true)
			return
		}
		a.runAction("step.create", map[string]any{
			"pipelineId": selPipe.ID,
			"stepKind":   fields[0],
			"name":       strings.Join(fields[1:], " "),
			"harness":    "claude",
		})
	})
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
	if text == "" {
		return
	}
	// Always preserve in prompt history BEFORE attempting send/spawn so text can NEVER be lost.
	a.recordPromptHistory(text)

	if a.ui.composerTgt != "" {
		res, err := a.dispatcher.Execute(context.Background(), "pane.send", map[string]any{"id": a.ui.composerTgt, "text": text})
		if err != nil {
			// Target pane may have exited — KEEP the prompt intact and reset stale target!
			a.ui.composerTgt = ""
			a.saveComposerDraft()
			a.setStatus("Send failed ("+err.Error()+") — prompt kept! Press Enter to launch fresh pane", true)
			return
		}
		a.ui.composerBuf.Clear()
		a.ui.composerDraft = ""
		a.saveComposerDraft()
		a.setStatus(res.Message, false)
		return
	}
	prof := a.activeProfile()
	harness := prof.StringProp("harness")
	if harness == "" {
		harness = "claude"
	}
	taskID := a.ui.composerTaskID
	fullPrompt := text
	if taskID != "" {
		if tree, err := a.store.TaskTree(context.Background(), taskID); err == nil && len(tree) > 0 {
			fullPrompt = text + "\n\n" + store.FormatTaskTreePrompt(tree)
		}
	}
	paneTitle := truncateTitle(text, 24)
	if taskID != "" {
		paneTitle = truncateTitle(a.taskTitleByID(taskID), 24)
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
	a.ui.composerBuf.Clear()
	a.ui.composerDraft = ""
	a.saveComposerDraft()
	if pRec, ok := res.Data.(domain.Record); ok {
		a.ui.composerTgt = pRec.ID
	}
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

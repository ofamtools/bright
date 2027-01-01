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

	"ofam.dev/mabuchii/internal/app/mousebar"
	"ofam.dev/mabuchii/internal/app/turncache"
	"ofam.dev/mabuchii/internal/app/uiasync"
	"ofam.dev/mabuchii/internal/appstate"
	"ofam.dev/mabuchii/internal/appstate/storeport"
	"ofam.dev/mabuchii/internal/brandicon"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/reply"
	"ofam.dev/mabuchii/internal/page/sidetabs"
	"ofam.dev/mabuchii/internal/page/subline"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/scheduler"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
	"ofam.dev/mabuchii/internal/web"

	"golang.org/x/term"
)

// App is the strictly encapsulated interactive TUI runtime.
// A frame takes what the window has: it asks no table and no daemon (TestFramesReadNoTables and
// TestDrawingNeverWaitsForTheDaemon). It is written in one go, and only the cells that changed.
type App struct {
	projecting     bool      // this window has an event loop to receive background results
	savesLater     bool      // it also shows what came of a write; without one, whoever writes waits
	liveOut        io.Writer // non-nil only while Run() owns the terminal stdout
	projectionSize *[3]int   // main width, height and full width captured for a worker

	daemonBlockerSince time.Time
	blockerCache       releaseBlockerCache

	frame       frameClock
	taskIndex   taskIndex
	projectIdx  projectIndex
	dotCache    dotViewCache
	dotSettings page.SettingsRead
	joined      joinedSubagents // the list of subagents, when no daemon makes it
	subs        subline.Index   // the same list by pane
	store       *store.Store
	catalog     *catalog.Catalog
	keymap      *keymap.Resolver
	bound       boundKeys
	mux         mux.Backend
	pipeline    pipeline.Runner
	scheduler   *scheduler.Engine
	signals     *signals.Extractor
	dispatcher  *dispatch.Dispatcher
	screen      *render.Screen
	ui          *uiState
	lib         *library
	search      *searching
	mail        *mail
	guide       *actionGuide
	chrome      *chrome
	over        *overlays
	dots        *DotStrip
	trail       navTrail
	typed       typedPrompts
	found       recordFinder
	hosted      *pageHost
	composer    *composer.Box
	reply       *reply.Box
	reads       *pageReads
	async       *uiasync.State
	versions    recordVersions
	turnTexts   *turncache.Cache
	revealed    *revealState
	chosenMode  filterChoice
	chosenStyle filterChoice // search or filter, as chosen with alt+/
	about       *aboutState
	splash      *splashState
	mouse       *mousebar.State
	copyMode    *copyModeState
	terms       *termViewportState
	replay      *replayHost
	queue       *paneQueue
	boards      *backgroundRead[page.ShowBoards]
	checkouts   *backgroundRead[page.ShowRepos]
	pulls       pullsHost
	pull        pullHost
	dirty       *dirtyHost
	outIn       *outInHost
	system      *systemHost
	audio       *audioHost
	paste       panePaste
	keysOf      pageKeys
	steps       *stepsStrip
	pageTabs    *pageTabs
	decisions   *decisionNews
	sideTabs    *sidetabs.List[sideOrigin]
	sidePlan    sideProjection
	tagUses     tagUses
	moves       *pageMoves
	runs        *runsHost
	helpers     *helpersHost
	branches    *branchesHost
	run         *actionRun
	resume      resumeHost
	brand       brandBadge
	navAnim     navActivity
	brandIcon   brandicon.Icon
	updates     *updateWatch
	calls       *windowCalls
	regs        *registerState
	prefixes    *inputPrefixState
	triggers    *inputTriggerState
	virtualFS   map[domain.Ref]string // in-memory paths for browsed/viewed file & dir records not yet persisted
	localWebSrv atomic.Pointer[web.Server]
	demo        bool

	recordingAction int
	recordedSeq     uint64

	input        daemon.KeyQueue
	pictures     panePictures
	replayReady  chan func()
	inputFailure atomic.Pointer[error]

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
	Demo       bool
	Resume     *Resume // where the owner was before an update, or nil
	Notice     string  // a problem from before the start, such as an upgrade that did not happen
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
	var regBank *domain.RegisterBank
	if opts.Dispatcher != nil {
		regBank = opts.Dispatcher.Registers()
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
		dots:        NewDotStrip(),
		hosted:      newPageHost(comp),
		composer:    comp,
		reply:       reply.New(),
		reads:       newPageReads(opts.Store),
		async:       uiasync.New(),
		about:       newAboutState(),
		splash:      newSplashState(opts.Resume != nil),
		updates:     newUpdateWatch(),
		mouse:       mousebar.NewState(),
		terms:       newTermViewportState(),
		replay:      newReplayHost(),
		queue:       newPaneQueue(),
		boards:      &backgroundRead[page.ShowBoards]{},
		checkouts:   &backgroundRead[page.ShowRepos]{},
		dirty:       &dirtyHost{},
		outIn:       &outInHost{},
		system:      &systemHost{},
		audio:       newAudioHost(),
		steps:       &stepsStrip{},
		pageTabs:    &pageTabs{},
		decisions:   &decisionNews{},
		sideTabs:    &sidetabs.List[sideOrigin]{},
		moves:       &pageMoves{},
		runs:        &runsHost{},
		helpers:     &helpersHost{},
		branches:    &branchesHost{},
		run:         &actionRun{},
		calls:       &windowCalls{},
		regs:        newRegisterState(regBank),
		prefixes:    newInputPrefixState(),
		triggers:    newInputTriggerState(),
		demo:        opts.Demo,
		dirtyCh:     make(chan struct{}, 1),
		remoteKeyCh: make(chan []keymap.Key, 64),
	}
	a.ui = newUIState(appstate.New(storeport.New(opts.Store), a.sessionFrame))
	a.ui.lists().showFrom(a.reads.shown())
	a.share()
	a.turnTexts = turncache.New(opts.Store, turncache.KeepTurnTexts, a.markDirty)
	a.ui.onLeaveTool(a.leaveTool)
	if opts.Notice != "" {
		a.setStatus(opts.Notice, true)
	}
	if a.dispatcher != nil {
		if a.signals != nil {
			a.dispatcher.SetSignals(a.signals)
		}
		a.dispatcher.SetUIHandler(a.handleUIAction)
		a.dispatcher.SetOwner(a.queue.byUser)
		a.dispatcher.SetFocusProvider(func() any {
			if rec, ok := a.focusedRecord(); ok {
				return rec
			}
			return nil
		})
		a.dispatcher.SetWebInfo(func() (string, string) {
			webURL, _, _, tok, _, _, _ := a.probeWebInfo()
			return webURL, tok
		})
	}
	if a.mux != nil {
		a.mux.SetDirtyCallback(func(paneID string) {
			if paneID == "__store__" {
				// The daemon wrote something. This refreshes only if we have not seen it yet.
				_, _ = a.store.CheckOutside(context.Background())
			}
			a.markDirty()
		})
		if !a.mux.IsRemote() {
			a.mux.SetStateChangeCallback(a.onPaneStateChange)
		}
		a.hearPages()
		type appKeySubscriber interface {
			SetAppKeyCallback(fn func(keys []keymap.Key))
		}
		if sub, ok := a.mux.(appKeySubscriber); ok {
			sub.SetAppKeyCallback(a.EnqueueKeys)
		}
		a.hearNotices()
	}
	if a.scheduler != nil {
		a.scheduler.SetTickCallback(func() {
			a.markDirty()
		})
	}
	a.store.Subscribe(func(_ domain.Event) {
		a.markDirty()
	})
	a.store.OnSnapshot(a.markDirty) // also for what no event tells of
	a.loadComposerDraft()
	a.resume.hold(opts.Resume)
	return a
}

// onPaneStateChange runs off the UI thread whenever a live PTY changes state or emits
// new output: persists pane.runStatus, updates active Feed turn status + clean summary,
// and scans output for PRs, links, documents, code snippets, and agent questions.
func (a *App) onPaneStateChange(info mux.PaneInfo, plainText string) {
	ctx := domain.WithBackgroundOrigin(context.Background(), "Mabuchii")
	props := map[string]any{
		"harness":   info.Harness,
		"model":     info.Model,
		"runStatus": info.Status,
		"command":   info.Command,
		"cwd":       info.Cwd,
	}
	if info.TermStatus != "" {
		props["termStatus"] = info.TermStatus
	}
	existing, gerr := a.stored(ctx, domain.Ref{Kind: "pane", ID: info.ID})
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
		if info.Status != "running" && existing.StringProp("runStatus") == "running" {
			props[domain.LastWorkProp] = time.Now().UTC().Format(time.RFC3339Nano)
		}
		statusOrMetaChanged := existing.StringProp("runStatus") != info.Status ||
			existing.StringProp("harness") != info.Harness ||
			existing.StringProp("model") != info.Model ||
			existing.StringProp("command") != info.Command ||
			existing.StringProp("cwd") != info.Cwd
		if !statusOrMetaChanged && info.Status != "running" {
			props["updatedAt"] = existing.UpdatedAt
		}
	}
	_, _ = a.store.Upsert(ctx, "pane", info.ID, props)

	_, _ = turns.For(a.store).Settle(ctx, info.ID, func(newest map[string]domain.Record) (domain.Record, map[string]any, bool) {
		tr, ok := newest[info.ID]
		if !ok {
			return domain.Record{}, nil, false
		}
		if patch, handled := signals.CommandScreenPatch(tr, info); handled {
			return tr, patch, len(patch) != 0
		}
		tail := cleanTailLines(plainText, 12)
		patch := map[string]any{"status": domain.TurnStatus(tr.StringProp("status"), info.Status, info.ExitCode)}
		if holds, _ := signals.HookHolds(tr); tail != "" && !holds {
			patch["response"] = tail
		}
		return tr, patch, true
	})

	if a.signals != nil && !info.Alive {
		a.signals.ClearSubagents(info.ID)
	}
	if a.signals != nil && plainText != "" {
		a.signals.ScanScreen(ctx, info.ID, info.TaskID, plainText, signals.NewTyping(info.Unsent, info.Box == mux.BoxUnsure))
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

// outsideEvery is how often an open app looks for writes by the daemon, CLI and MCP.
const outsideEvery = 500 * time.Millisecond

// Run starts the raw terminal event loop until the user quits (ctrl+q) or SIGINT/SIGTERM.
func (a *App) Run(ctx context.Context) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return fmt.Errorf("Mabuchii TUI requires an interactive terminal (use `mabu help` for CLI/MCP)")
	}
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("enter raw mode: %w", err)
	}
	a.projecting, a.savesLater, a.liveOut = true, true, os.Stdout
	defer func() { a.projecting, a.savesLater, a.liveOut = false, false, nil }()
	kbProtocolEnabled := false
	defer func() {
		a.saveComposerDraft()
		a.endTools()
		kbOff := ""
		if kbProtocolEnabled {
			kbOff = keymap.KeyboardProtocolDisable
		}
		a.brandIcon.Cleanup(os.Stdout)
		_, _ = os.Stdout.WriteString(mousebar.DisableSeq + kbOff + "\x1b]8;;\x1b\\\x1b[?2004l\x1b[?25h\x1b[?1049l\x1b[0m")
		_ = term.Restore(fd, oldState)
		a.StopPaneArchiver()
		a.branches.stop()
		a.stopSysStats()
		a.stopAgentContextUsage()
		a.pictures.stop()
		a.input.Close()
		if a.replayReady != nil {
			<-a.replayReady
		}
		if a.scheduler != nil {
			a.scheduler.StopWithin(time.Second) // the caller closes the store next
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
	// accidentally submit prompts, enable enhanced keyboard protocol (so shift+enter is
	// distinguishable from enter; opt-out via ui.keyboard_protocol=false), and hide cursor.
	a.refreshCacheIfNeeded()
	kbOn := ""
	if a.ui.settingBool("ui.keyboard_protocol", true) {
		kbOn = keymap.KeyboardProtocolEnable
		kbProtocolEnabled = true
	}
	_, _ = os.Stdout.WriteString("\x1b[?1049h\x1b[?2004h" + kbOn + "\x1b[?25l\x1b[2J")
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go a.store.WatchOutside(watchCtx, outsideEvery)
	a.syncTerminalMouseMode(os.Stdout)
	if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		a.screen.Resize(w, h)
	}
	a.comeBack(time.Now())
	a.startSplash(time.Now())

	if a.demo {
		a.spawnDemoPanes()
	}

	// Non-blocking input reader goroutine.
	keyCh := make(chan []keymap.Key, 64)
	go func() {
		var decoder keymap.Decoder
		buf := make([]byte, 64*1024)
		for {
			asked := time.Now()
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				keys := decoder.Decode(buf[:n], time.Since(asked))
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
	defer a.saveMove()
	defer a.keepTypedText()
	defer a.endDictation()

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
				a.brandIcon.Invalidate()
				a.renderAndFlush(os.Stdout)
				needsRender = false
			}
		case keys := <-keyCh:
			if motionOnlyKeyBatch(keys) {
				last := keys[len(keys)-1]
				if a.handleMouseMotionFast(last.Mouse.X, last.Mouse.Y) {
					needsRender = true // pace hover redraws at 60Hz instead of unpaced flood
				}
				break
			}
			for _, k := range keys {
				a.handleKey(k)
				if a.quit.Load() {
					if exePath, ok := a.ReloadExecPath(); ok {
						return a.reloadExec(exePath)
					}
					return nil
				}
			}
			// What a key did is drawn at once, without waiting for the next tick.
			a.renderAndFlush(os.Stdout)
			needsRender = false
		case keys := <-a.remoteKeyCh:
			for _, k := range keys {
				a.handleRemoteKey(k)
				if a.quit.Load() {
					if exePath, ok := a.ReloadExecPath(); ok {
						return a.reloadExec(exePath)
					}
					return nil
				}
			}
			a.renderAndFlush(os.Stdout)
			needsRender = false
		case apply := <-a.replayReady:
			a.replayReady = nil
			apply()
			needsRender = true
		case <-a.dirtyCh:
			needsRender = true
		case <-frameTick.C:
			now := time.Now()
			moved := a.reply.Tick(now)
			a.readHelpers(now)
			a.drainAudioEvents()
			a.readDirty(now)
			a.readFollowed(now)
			a.watchUpdates(now)
			if a.tickReleaseBlocker(now) {
				needsRender = true
			}
			if a.tickSplash(now) || a.tickPageOrder(now) || a.systemDue(now) || a.audioDue(now) || a.tickPaneQueue(now) || a.pageTabs.over(now) || a.decisions.due(now) || moved || needsRender || a.over.hostedWakeDue(now) || a.over.modalWakeDue(now) {
				a.renderAndFlush(os.Stdout)
				needsRender = false
			}
			a.tickBrand(os.Stdout, now)
			a.tickNavActivity(os.Stdout, now)
		}
	}
	if exePath, ok := a.ReloadExecPath(); ok {
		return a.reloadExec(exePath)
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

// HandleKeyForTest injects a key event into the app (used by headless tests), and waits until what
// the key wrote is saved.
func (a *App) HandleKeyForTest(k keymap.Key) {
	a.handleKey(k)
	a.savedFirst()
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
		Command: `printf '\033[1;38;2;167;139;250m● mabuchii workspace shell\033[0m — press \033[1mn\033[0m to spawn claude, codex, antigravity, or omp\r\n'; exec zsh -i`,
	})
}

func (a *App) switchPage(id pageID) {
	from := a.currentPageToken()
	id = a.ui.shownPage(id)
	if id != pageDashboard {
		a.clearOmniReturnAndPageModal()
	}
	if !a.ui.onPage(id) {
		a.pushNavHistory()
		if id == pageWhatsNew {
			a.refreshVersionStatusAsync() // a newer version may be installed by now
		}
	}
	a.ui.standOn(id)
	a.recordPageSwitch(from, a.currentPageToken())
}

func (a *App) stepPage(delta int) {
	tabs := a.topBarTabs()
	if len(tabs) == 0 {
		return
	}
	cur := a.ui.currentTab(tabs, a.openPageID())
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
	a.switchPage(a.frontTab(target.id))
}

func (u *uiState) takeVimCount(def int) int {
	c := u.currentVimCount()
	u.setVimCount(0)
	if c <= 0 {
		return def
	}
	return c
}

func (u *uiState) focusPaneLabel() string {
	return "Focus -> Main (" + string(u.currentPage()) + ")"
}

func truncateTitle(s string, max int) string { return render.Truncate(s, max) }

func (a *App) livePane(id string) (mux.PaneInfo, bool) { return uiasync.LivePane(a.mux, id) }

func (a *App) setStatus(msg string, isErr bool) {
	a.ui.setStatus(msg, isErr)
}

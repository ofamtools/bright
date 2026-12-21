# Technical Architecture Report: State, Mutations, Rendering & Action Triggering in `bright`

Code-grounded audit of `/Users/unixsuperhero/proj/bright/gemini-neon` covering how state is owned across panes, views, overlays, and domain records; how synchronous and asynchronous mutations flow; how state renders into templates/framebuffer cells; how all 5 action entry points trigger behavior; and an honest gap analysis.

---

## 1. State Management (Pane, View, Domain, Overlay & Scroll State)

`bright` separates state into three distinct tiers — **persistent domain state** (`internal/store`), **live PTY/VT100 state** (`internal/mux` + `internal/vt`), and **ephemeral UI/view state** (`internal/app`) — plus an epoch-invalidated read cache bridging SQLite to the 60Hz TUI loop.

### 1.1 Persistent Domain State (`internal/store/store.go`)
All persistent entities (`task`, `pane`, `turn`, `pipeline`, `step`, `run`, `pr`, `slack_message`, `video`, `link`, `document`, `snippet`, `question`, `profile`, `schedule`, `pomodoro`, `mode`, `binding`, `theme`, `setting`, `harness`, `noun`, `draft`, and any user-defined noun) share one universal value type (`domain.Record` in `internal/domain/record.go:34-41`) stored in a zero-migration SQLite WAL database (`internal/store/store.go:31-39, 106-156`):

```go
// internal/store/store.go:31-39
type Store struct {
	mu          sync.RWMutex
	db          *sql.DB
	path        string
	epoch       atomic.Int64
	subMu       sync.RWMutex
	subscribers map[int]func(domain.Event)
	nextSubID   int
}
```

- **SQLite configuration (`Open`, `initSchema`, lines 43–156):** `db.SetMaxOpenConns(1)` serializes writers against `SQLITE_BUSY`; pragmas enable `journal_mode=WAL`, `synchronous=NORMAL`, `busy_timeout=5000`, `foreign_keys=ON`.
- **Three tables (lines 118–146):**
  - `records(kind, id, props_json, created_at, updated_at, epoch)` — primary key `(kind, id)`, indexed on `(kind, updated_at DESC)`. Even core metadata (`id`, `kind`, `createdAt`, `updatedAt`) is exposed via `Record.Prop()`/`Record.AllProperties()` (`internal/domain/record.go:56-74, 194-214`) and editable via `Store.Patch` (`store.go:253-348`).
  - `relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at)` — directed typed graph edges, indexed on `(to_kind, to_id, edge)`.
  - `events(seq, ts, kind, ref_kind, ref_id, payload_json)` — append-only audit & undo ledger storing `before`/`after` snapshots inside the same transaction as each write (`appendEventTx`, lines 928–951).
- **Monotonic write `epoch` (`atomic.Int64`):** hydrated on startup from `SELECT MAX(epoch) FROM records` (lines 151–154), incremented atomically on every `Create`, `Patch`, `Delete`, `Relate`, and `Unrelate`, and read lock-free via `Store.Epoch()` (lines 86–88).

### 1.2 Live PTY & Virtual Terminal State (`internal/mux/mux.go`, `internal/vt/terminal.go`)
- **`mux.Multiplexer` & `paneSession` (`internal/mux/mux.go:55-92`):**
  - `Multiplexer` holds `panes map[string]*paneSession`, creation-ordered `order []string`, `onDirty func(paneID string)`, `onStateChange StateChangeFunc`, and `stopCh chan struct{}` guarded by `sync.RWMutex`.
  - Each `paneSession` owns its OS process (`cmd *exec.Cmd`), PTY master fd (`ptmx *os.File`), emulator (`term *vt.Terminal`), geometry (`cols`, `rows`), lifecycle (`alive`, `exitCode`, `needsInput`, `lastOutput`), and state-change deduplication watermarks (`lastStatus`, `lastScanEp`).
  - Callers never touch `paneSession`; they receive immutable `PaneInfo` snapshots (`mux.go:36-53`) via `Get()`/`List()` (`mux.go:365-392`) where `Status` (`running`, `idle`, `needs_input`, `exited`) is derived from `alive`, `needsInput`, `time.Since(lastOut)`, and `detectIdlePrompt(s.term.RecentLines(3))` (`paneSession.info`, lines 513–558).
- **`vt.Terminal` (`internal/vt/terminal.go:39-68`, `internal/vt/cell.go:10-61`):**
  - Stores flat primary and alternate grids (`cells []Cell`, `altCells []Cell`, `inAlt bool`), cursor & scroll-region state (`curX`, `curY`, `savedX`, `savedY`, `scrollTop`, `scrollBot`, `cursorVisible`, `wrapPending`), SGR pen (`fg`, `bg`, `attrs`), UTF-8/CSI/OSC parser state, and a bounded ring scrollback (`scrollback [][]Cell`, `maxScroll: 1000`, populated on primary-screen `scrollUp` at lines 397–405).
  - Compact comparable `vt.Cell` (`Rune rune`, `FG Color`, `BG Color`, `Attrs Attr`, `Width uint8`, `cell.go:53-59`) with 24-bit TrueColor / 256-indexed packed into `uint32`.
  - Atomic `epoch atomic.Uint64` (`terminal.go:67, 102, 144`) enables lock-free dirty checks in `mux.monitorLoop`. `Snapshot(dst []Cell)` (`terminal.go:149-168`) copies `activeGrid()` into a caller-supplied buffer.

### 1.3 Ephemeral UI / View State (`internal/app/state.go`)
All interactive TUI state lives in `uiState` (`internal/app/state.go:111-180`), owned exclusively by `App`'s single-threaded event loop:

```go
// internal/app/state.go:111-180 (abbreviated)
type uiState struct {
	page             pageID          // focus, feed, agents, tasks, pipelines, data, config
	majorMode        string          // normal, insert, terminal, command, search
	inspectorOpen    bool
	tasksDrawerOpen  bool
	tasksDrawerFocus bool
	winPrefixPending bool
	searchBuf        *textedit.Buffer
	searchEditing    bool
	statusMsg        string
	statusIsErr      bool
	leaderPending    bool
	vimCount         int

	// Outliner inline task edit, Feed facets/composer, Agents workspace/zoom/layout,
	// Tasks/Pipelines/Data/Config selection indices:
	focusIdx, feedIdx, feedScroll, agentIdx, agentContextIdx int
	taskIdx, pipeIdx, pipeRunIdx, pipeStepIdx                int
	dataKindIdx, dataRowIdx, cfgTabIdx, cfgRowIdx            int
	scrolls          map[string]int  // per-viewport top visible index

	// Single reusable overlay container state:
	overlay       overlayKind        // "", palette, actions, help, input, picker, form
	overlayBuf    *textedit.Buffer
	overlayIdx    int
	overlayInsert bool
	dialog        *inputDialog
	picker        *pickerDialog
	form          *recordForm
	draft         *formDraft

	// Epoch-invalidated read snapshot:
	cache       dataCache
	vtScratch   []byte
	lastFrameUs int64
	frameCount  uint64
}
```

- **Read cache (`dataCache`, `state.go:77-107`):** Caches `epoch`, `dataKind`, `dataSearch`, `labels map[domain.Ref]string`, `schemas`, `counts`, 20 per-kind `[]domain.Record` slices, and resolved `palette render.Palette`.
- **Scroll state (`internal/app/scroll.go:21-84`):** Every scrollable list/table persists its top visible index in `ui.scrolls[key]` via `computeScrollWindow` (fixed-height rows) or `computeVariableScrollWindow` (Tasks tree spacers, Focus section headers), except Feed cards which use dedicated `ui.feedScroll` (`pages_focus_feed.go:278-297`) and forms which use `recordForm.scroll` (`form.go:24, 441-446`).
- **Text buffers (`internal/textedit/buffer.go:20-26`):** `searchBuf`, `taskEditBuf`, `composerBuf`, `overlayBuf`, `dialog.buf`, `form.editBuf`, and `formDropdown.buf` are strictly encapsulated `textedit.Buffer` instances with private `runes`, `cursor`, `killRing`, and `undoStack`.

### 1.4 Strict Encapsulation Verification
`TestStrictEncapsulationBoundaries` (`internal/archtest/architecture_test.go:24-88`) parses Go ASTs for **15 files / 16 stateful structs** and fails if any field is exported:
- `store.Store`, `catalog.Catalog`, `keymap.Resolver`, `vt.Terminal`, `mux.Multiplexer`, `mux.paneSession`, `pipeline.Engine`, `signals.Extractor`, `scheduler.Engine`, `dispatch.Dispatcher`, `render.Screen`, `textedit.Buffer`, `cli.Runner`, `mcp.Server`, `app.App`, `app.uiState`.
- Verified in source: all 16 structs — plus internal UI structs (`recordForm`, `formDropdown`, `formDraft`, `dataCache`, `inputDialog`, `pickerDialog`) — have **zero exported fields**. Only immutable value/DTO/spec structs (`domain.Record`, `domain.Facts`, `domain.NounSchema`, `catalog.ActionSpec`, `mux.PaneInfo`, `vt.Snapshot`, `vt.Cell`, `render.Palette`, `render.Rect`, `dispatch.Result`) export fields.

---

## 2. How State Is Mutated (Sync & Async Paths)

```mermaid
flowchart LR
    subgraph Triggers["Action Entry Points (5 Surfaces + Internal)"]
        KBD["Keyboard (os.Stdin -> DecodeKeys)"]
        PAL["Palette / Actions / Forms (: ; e)"]
        CLI["CLI (internal/cli)"]
        MCP["MCP JSON-RPC 2.0 (internal/mcp)"]
        AUTO["Pipeline & Scheduler Engines"]
    end

    subgraph Control["Dispatch & Mutation"]
        KM["keymap.Resolver.Feed(key, Facts)"]
        DISP["dispatch.Dispatcher.Execute"]
        UIH["App.handleUIAction / UIEffect"]
        ST["store.Store (SQLite WAL + events + epoch++)"]
        MUX["mux.Multiplexer (PTY + vt.Terminal)"]
        SIG["signals.Extractor.Scan"]
    end

    subgraph ViewLoop["Reactive Render Loop (60Hz Coalesced)"]
        DIRTY["dirtyCh (cap 1) + 16ms frameTick"]
        CACHE["App.refreshCacheIfNeeded (epoch check)"]
        FACTS["App.currentFacts()"]
        DRAW["draw*Page / drawInspector / drawOverlay"]
        SCR["render.Screen (back/front []vt.Cell diff + Mode 2026 Flush)"]
    end

    KBD --> KM --> DISP
    PAL --> DISP
    CLI --> DISP
    MCP --> DISP
    AUTO --> DISP

    DISP --> UIH
    DISP --> ST
    DISP --> MUX
    UIH --> DIRTY

    MUX -- "readLoop / monitorLoop (400ms)" --> SIG --> ST
    MUX -- "onDirty" --> DIRTY
    ST -- "Subscribe(Event)" --> DIRTY
    AUTO -- "onTick" --> DIRTY

    DIRTY --> CACHE --> FACTS --> DRAW --> SCR
    FACTS -. "when guards & minor modes" .-> KM
```

### 2.1 Synchronous Domain Mutations (Dispatcher -> Store -> Reactive Wakeup)
1. Callers invoke `Dispatcher.Execute(ctx, actionID, args)` (`internal/dispatch/dispatcher.go:93-155`).
2. `Execute` loads `catalog.ActionSpec`, merges `ParamSpec.Default` values, resolves fuzzy human labels / IDs on `ref` params (`resolveRefParams`, lines 158–185), and recursively expands declarative `spec.Composes` steps if present (lines 118–139).
3. Non-UI actions route to `dispatchBuiltin` (`internal/dispatch/handlers.go:23-1356`), which calls `Store.Create` / `Patch` / `SetProperty` / `Upsert` / `Delete` / `Relate` / `Unrelate` / `Undo`.
4. Inside `Store` (`internal/store/store.go`), each write acquires `s.mu.Lock()`, opens a SQLite transaction, writes `records`/`relations`, appends a `before`/`after` event row via `appendEventTx`, atomically increments `s.epoch.Add(1)`, commits, unlocks, and fans out `s.notify(ev)` to subscribers (lines 953–963).
5. `App.New` subscribes (`internal/app/app.go:90-92`):
   ```go
   a.store.Subscribe(func(_ domain.Event) {
       a.markDirty()
   })
   ```
   `markDirty()` (`app.go:283-288`) performs a non-blocking send to buffered `dirtyCh chan struct{}` (capacity 1), coalescing bursts of writes.

### 2.2 Asynchronous Off-UI-Thread Mutations
Three background subsystems mutate state concurrently off the UI goroutine:

1. **PTY Output & Lifecycle (`internal/mux/mux.go` -> `internal/app/app.go:100-149` -> `internal/signals/extractor.go`):**
   - Per-pane `readLoop` (`mux.go:404-426`) drains 32KB chunks from `ptmx.Read`, writes into `sess.term.Write(chunk)` (incrementing `vt.Terminal.epoch`), runs `detectNeedsInput(chunk)`, updates `lastOutput`, and calls `m.fireDirty(sess.id)` -> `App.markDirty()`.
   - Per-pane `waitLoop` (`mux.go:428-451`) reaps process exit, sets `alive = false`, `exitCode`, and triggers `m.fireDirty` + `m.notifyStateChange(sess)`.
   - Multiplexer-wide `monitorLoop` (`mux.go:453-489`) ticks every **400ms**; whenever a pane's derived `info.Status` or `sess.term.Epoch()` changed, it invokes `onStateChange(info, sess.term.PlainText())` -> `App.onPaneStateChange` (`app.go:100-149`), which:
     - Calls `store.Upsert(ctx, "pane", info.ID, ...)` to persist live `runStatus`.
     - Looks up the latest `turn` for `paneId`, maps `running -> working`, `idle -> answered`, `exited -> done/failed` (preserving already `answered`/`done` turns on SIGTERM/SIGHUP), and calls `store.Patch` with `status` + last 12 non-empty lines (`response`).
     - Calls `a.signals.Scan(ctx, info.ID, info.TaskID, plainText)` (`internal/signals/extractor.go:46-177`), which deduplicates via private `seen` map and regex-extracts `pr`, `link`, `document`, `snippet`, and `question` records via `store.Upsert` + `store.Relate` (`captured`, `has_artifact`).
     - Calls `a.markDirty()`.
2. **Pipeline Engine (`internal/pipeline/engine.go`):**
   - `RunAsyncForTask` (`engine.go:225-229`) runs `RunForTask` in a goroutine.
   - Creates a `run` record (`status: "running"`), links `executes`/`tracks` relations, and loops serially through steps (`LoadSteps`, lines 480–526):
     - `shell`: executes `sh -c` with template expansion (`{{lastOutput}}`, `{{taskId}}`, `{{taskTitle}}`, `{{pipelineTitle}}`).
     - `gate`: blocks on `advanceCh` (`needs_input`) for interactive QA approval (`pipeline.advance`) or matches substring `Expect`.
     - `record`: invokes any catalog action through `e.invoker` (wired to `Dispatcher.Execute` in `dispatch.New`, `dispatcher.go:68-78`).
     - `agent`: calls `mux.Spawn`, persists `pane` + `works_on` relation, and polls `waitForAgentStep` (500ms tick, lines 371–442) until exit, `BRIGHT_STEP_DONE` marker, manual `Advance()`, or `Cancel()`.
   - Every progress/completion transition calls `persistRun` -> `store.Patch`, which bumps `epoch` and wakes the TUI.
3. **Scheduler & Pomodoro Engine (`internal/scheduler/engine.go`):**
   - `Start()` launches a 1-second ticker calling `TickOnce(ctx, now.UTC())` (`engine.go:70-171`).
   - Decrements `remainingSec` on active `pomodoro` records (`focus`/`break`), transitions phases on zero, and optionally fires `onCompleteAction`.
   - Fires due `schedule` records (`FireSchedule`, lines 174–237) via `e.invoker` (`Dispatcher.Execute`) and patches `runCount`, `lastRunAt`, `nextRunAt`, `lastStatus`.
   - Calls `onTick` (`App.markDirty()`) when anything changed.

### 2.3 Local Ephemeral UI Mutations
Handled synchronously on `App`'s event loop without touching SQLite (except draft/outliner persistence):
- **UI actions via `Dispatcher` -> `App.handleUIAction` (`app.go:972-1122`):** page navigation (`ui.page.prev/next/goto`), overlay opens (`ui.palette/actions/help.open`), panel toggles (`ui.inspector.toggle`, `ui.tasks_drawer.toggle`), Feed filter toggles (`feed.filter_*`, `feed.toggle_signals`), mux layout/zoom/attach (`pane.zoom`, `pane.cycle_layout`, `pane.attach`), Vim motions (`ui.motion` -> `applyMotion` in `motions.go:253-336`), Readline edits (`ui.readline` -> `applyReadline` in `motions.go:100-127`), and `UIEffect: "focus_agents"` (`runAction`, `app.go:967-969`).
- **Direct ephemeral mutations in `App`:** focus switches (`ctrl+w`), scroll windows (`ui.scrolls`), overlay/dialog/picker/form/draft states (`overlays.go`, `form.go`, `forms.go`), and composer history.
- **Note:** Inline outliner editing (`commitTaskEdit`, `mergeBlankTask`, `insertTaskRelative` in `app.go:1185-1305`) and composer autosave (`saveComposerDraft`, `app.go:1596-1607`) write directly to `a.store` bypassing `Dispatcher.Execute`.

---

## 3. How State Renders Into Views / Templates (and Framebuffer Pipeline)

### 3.1 60Hz Coalesced Render Loop (`internal/app/app.go:163-267`)
`App.Run` enters terminal raw mode (`term.MakeRaw`), enables alternate screen + bracketed paste (`\x1b[?1049h\x1b[?2004h\x1b[?25l`), spawns a dedicated `os.Stdin` reader goroutine emitting decoded `[]keymap.Key` slices on `keyCh` (cap 64), listens for `SIGWINCH`/`SIGINT`/`SIGTERM`, and runs a `16ms` (60Hz) `frameTick`:

```go
// internal/app/app.go:230-265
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
			if a.quit.Load() { return nil }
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
```

- **Keypresses & resizes bypass the 16ms wait** and call `renderAndFlush(os.Stdout)` immediately.
- **Background PTY/store/scheduler bursts** coalesce into `needsRender = true` and render at most once per 16ms frame.

### 3.2 Cache Refresh, `Facts` Projection & Layout Partitioning (`app.go:302-361`, `state.go:205-293, 639-676`)
Every `renderAndFlush(w)` executes five deterministic stages:
1. **`a.refreshCacheIfNeeded()` (`state.go:205-293`):** Short-circuits if `cache.epoch == store.Epoch() && cache.dataKind == selectedDataKind() && cache.dataSearch == searchBuf.String()`. On mismatch, reloads all 20 record slices from SQLite, orders `tasks` into a DFS tree (`orderTaskTree`), resolves active theme from `setting:ui.theme` + `theme:<id>` (`render.PaletteFromRecord`), applies live Pomodoro background/accent tinting (`focusBg`/`breakBg`/`pausedBg`), and calls `a.keymap.Reload(a.catalog, c.bindings)`.
2. **`a.screen.BeginFrame(pal.Bg)` (`screen.go:72-78`):** Zero-allocation clear of `back []vt.Cell` and reset of hardware cursor flag.
3. **`facts := a.currentFacts()` (`state.go:639-676`):** Projects read-only `domain.Facts` (`Page`, `MajorMode`, active `MinorModes` matching `focusedRecord().Kind` where `mode.enabled == true`, `FocusedKind`, `FocusedID`, `HasFocus`, `OverlayOpen`, `OverlayKind`, `LiveAttach`, `Filtering`, plus `Empty`, `AtTop`, `AtBottom` from `motionTarget` or `inputBuffer`).
4. **Rectangle Partitioning (`app.go:310-355`):**
   - **Top Bar:** row `0`, full width `sw` (`drawTopBar` — page tabs `[1]..[7]`, minor modes, open questions badge, Pomodoro countdown, major mode badge, last frame time in ms).
   - **Body:** `Y = 1`, `H = sh - 2`.
     - **Tasks Drawer (optional):** left `32` cols when `tasksDrawerOpen && sw >= 100` (`drawTasksDrawer`).
     - **Inspector (optional):** right `36` cols when `inspectorOpen && availW >= 86` (`drawInspector`).
     - **Main Page:** remaining center `Rect{X: leftX, Y: bodyY, W: availW, H: bodyH}` dispatched via `switch a.ui.page`.
   - **Reusable Overlay (optional):** centered modal box over full body rect when `ui.overlay != overlayNone` (`drawOverlay`).
   - **Bottom Bar:** row `sh - 1`, full width `sw` (`drawBottomBar` — inline search bar, numeric `COUNT`, pending `CHORD`, `LEADER`, status message, and live contextual key hints from `a.keymap.ActiveBindings(facts)`).
5. **`a.screen.Flush(w)` (`screen.go:257-315`):** Diffs `back` vs `front`, writes ANSI delta, updates `lastFrameUs` and `frameCount`.

### 3.3 Honest Assessment: Data-Driven vs. Imperative Go Rendering Today
There is **no declarative `ViewNode` tree or data-driven page template engine** yet. Every surface paints directly onto `render.Screen` in imperative Go:

| Surface / File | What IS Data-Driven Today | What Is Imperative Go Drawing Code |
| --- | --- | --- |
| **Theme & Colors** (`render/theme.go`, `state.go:254-289`) | Full 24-bit theme palette from `theme` records, `setting:ui.theme`, Pomodoro tint overrides, exclusive `Focus`/`FocusBg` token separation. | `SemanticColor(name)` switch (`theme.go:93-113`) maps semantic token strings to fixed struct fields. |
| **Data Explorer** (`pages_pipe_data_cfg.go:317-458`) | Noun sidebar list, icons, colors, counts, table columns (`NounSchema.Columns`), label resolution (`EffectiveLabelProp`), and ref-to-label display (`propertyText`). | Split layout geometry (`sideW = 24`), column width division, row striping, scroll badge placement. |
| **Typed Record & Action Forms** (`form.go:401-725`, `forms.go:503-532`) | Field list generated dynamically from `NounSchema.Properties` + extra ad-hoc props + `id`/`kind` (zero hidden fields); `setting.value` reads `valueType`/`options`/`targetKind`; enum widget style controlled by `setting:ui.enum_widget` (`radio`/`dropdown`/`multiselect`); action forms generated from `ActionSpec.Params`. | Imperative widget drawing (`drawFormFieldWidget`, `drawFormDropdown`), modal sizing (`w = min(92, r.W-4)`). |
| **Inspector & Key Hints** (`overlays.go:17-140`, `app.go:429-463`) | Minor modes from `mode` records, `TOP ACTIONS` & bottom hints from `keymap.ActiveBindings(facts)`, `PROPERTIES` from `rec.AllProperties()` (complete transparency). | Hardcoded `ARTIFACTS` section for `task`/`turn`/`pane` with per-kind glyph switch (`overlays.go:84-121`). |
| **Focus, Feed, Agents, Tasks, Pipelines, Config Pages** (`pages_focus_feed.go`, `pages_agents_tasks.go`, `pages_pipe_data_cfg.go`) | Records, statuses, pipeline steps (`kind="step"`), and config rows come from `store`. | **100% imperative Go layout & per-section/per-kind switches**: hardcoded `pageOrder` (7 pages), hardcoded Focus sections (`NEEDS YOUR INPUT`, `RECENT PROMPTS`, etc.), Feed composer & card measurement, Agents 4-layout tiling (`computePaneTiles`) + live `BlitVT` + Context Sidebar, Tasks outliner indentation, Pipelines matrix + step rail, Config 7-tab switch (`cfgTabIdx % 7`) with per-kind summary formatting (`pages_pipe_data_cfg.go:494-516`). |
| **Overlay Container** (`overlays.go:240-416`) | Single centered modal box (`DrawBox`) reused for all overlays. | Internal `switch a.ui.overlay` dispatching 6 Go renderers (`overlayForm`, `overlayInput`, `overlayPalette`, `overlayActions`, `overlayPicker`, `overlayHelp`). |

### 3.4 Double-Buffered `render.Screen` Diff, `BlitVT` & Mode 2026 Flush (`internal/render/screen.go`)
- **Double buffer (`Screen`, lines 23–33):** Maintains `front []vt.Cell`, `back []vt.Cell`, and a single reused `buf bytes.Buffer`.
- **Direct VT blitting (`BlitVT`, lines 217–253):** Copies `vt.Snapshot.Cells` cell-by-cell straight into `s.back` clipped to `Rect`, substituting default FG/BG and reversing the cursor cell when attached — zero intermediate string formatting.
- **Minimal diff & synchronized flush (`Flush`, lines 257–315):**
  1. Resets `s.buf` and prefixes `\x1b[?2026h\x1b[?25l` (DEC Mode 2026 begin synchronized update + hide cursor).
  2. Iterates `(y, x)`; skips unchanged cells via value equality `if !s.fullRedraw && cell == s.front[idx]` (line 272).
  3. Tracks `(lastX, lastY)` and `(curFG, curBG, curAttrs)` to emit `\x1b[row;colH` and SGR codes only when cursor jumps or style changes (using stack-allocated `strconv.AppendInt` in `writeUint`, lines 371–375).
  4. Re-shows hardware cursor if `s.cursorShow`, appends `\x1b[?2026l` (end synchronized update), and executes **one `w.Write(data)` syscall**.
  5. Documented benchmark (`BenchmarkScreenDiff220x60` in `internal/render/screen_test.go:70-83`): `29,637 ns/op` (`0.03 ms`), `0 B/op`, `0 allocs/op` on `220×60` (note: measures `Screen.BeginFrame` + `DrawText` + `Flush` alone, not full `App.renderAndFlush` which allocates during cache refresh and `SnapshotCells(p.ID, nil)`).

---

## 4. How Actions Are Triggered (All 5 Entry Points & Unidirectional Flow)

Every action is declared once as a `catalog.ActionSpec` (`internal/catalog/catalog.go:33-47`, `builtins.go`) and executed through `dispatch.Dispatcher.Execute` (`internal/dispatch/dispatcher.go:93-155`), verified for 100% parity by `TestSurfaceParity` (`internal/archtest/architecture_test.go:92-123`).

```mermaid
sequenceDiagram
    participant User as User / PTY / Timer
    participant Stdin as os.Stdin / DecodeKeys
    participant App as App (Event Loop)
    participant KM as keymap.Resolver
    participant Disp as dispatch.Dispatcher
    participant Store as store.Store (SQLite WAL)
    participant Mux as mux.Multiplexer + Signals
    participant Scr as render.Screen

    Note over User,Scr: Path A — Interactive Keystroke (Immediate <1ms Flush)
    User->>Stdin: Raw bytes (e.g. "2 j" or "a")
    Stdin->>App: keyCh <- []keymap.Key
    App->>App: handleKey() -> inputMode() -> resolveKey()
    App->>KM: Feed(keyName, currentFacts())
    KM-->>App: MatchResult{Matched, Binding, Args}
    App->>Disp: Execute(ctx, actionID, mergedArgs)
    alt UI Action (ui.*, feed.*, pane.zoom, etc.)
        Disp->>App: uiHook -> handleUIAction()
        App-->>Disp: Result{Message}
    else Domain / PTY Action
        Disp->>Store: Create / Patch / SetProperty / Relate (epoch++, events)
        Store-->>App: Subscribe callback -> markDirty()
        Disp-->>App: Result{Data, UIEffect}
    end
    App->>App: renderAndFlush(os.Stdout)
    App->>Store: refreshCacheIfNeeded() (if epoch changed)
    App->>Scr: BeginFrame -> draw* -> Flush (Mode 2026 write)

    Note over User,Scr: Path B — Async Agent PTY Output (60Hz Coalesced)
    Mux->>Mux: readLoop (32KB) -> vt.Terminal.Write() -> onDirty -> markDirty()
    Mux->>App: monitorLoop (400ms) -> onPaneStateChange(info, plainText)
    App->>Store: Upsert("pane") + Patch("turn")
    App->>Mux: signals.Extractor.Scan() -> Upsert(pr/doc/link/question)
    Store-->>App: Subscribe -> markDirty() -> dirtyCh
    App->>App: frameTick (16ms) -> needsRender -> renderAndFlush()
```

### 4.1 Entry Point 1: Keyboard Input Path (`app.go`, `motions.go`, `keymap/`)
1. **Decoding (`internal/app/app.go:196-209`, `internal/keymap/key.go:18-177`):** Background goroutine reads raw bytes from `os.Stdin` and calls `keymap.DecodeKeys(buf[:n])`, preserving exact `Key.Raw` bytes for PTY passthrough while normalizing CSI/SS3/Alt/Ctrl/bracketed-paste (`200~`/`201~`) into canonical `Key.Name`.
2. **Routing (`App.handleKey`, `app.go:465-558`):**
   - If `majorMode == "terminal"`: `handleTerminalKey` (`app.go:560-600`) forwards `k.Raw` straight to `mux.Write(pane.ID, k.Raw)`, except `ctrl+a` sets `leaderPending = true`; the next key either detaches (`d`/`esc`), sends literal `0x01` (`ctrl+a`), or falls through to `handleNormalKey(k)` (universal leader mirror).
   - Bracketed paste (`paste_start`/`paste_end`) toggles `ui.pasting` so pasted newlines never submit prompts.
   - `inputMode()` (`motions.go:47-58`) maps open overlays to `"insert"` (when `overlayInsert`) or `"picker"`, `searchEditing` to `"insert"`, else `ui.majorMode`.
   - Non-`normal` modes try `resolveKey(k)` first (allowing data-driven `insert` Readline and `picker` motion bindings), then insert literal runes into `inputBuffer()`, then delegate remaining keys (`enter`, `esc`, modal-specific shortcuts) to `handleOverlayKey` / `handleTaskEditKey` / composer handler.
   - In `normal` mode: `handleNormalKey` (`app.go:602-776`) processes `esc`, `ctrl+w` window switching, page-local shortcuts, and then calls `resolveKey(k)` (`motions.go:18-45`).
3. **Resolution (`resolveKey` -> `keymap.Resolver.Feed`, `keymap.go:142-193`):**
   - Accumulates Vim numeric prefixes into `ui.vimCount` when no chord is pending.
   - `Resolver.Feed(k.Name, a.currentFacts())` filters the priority-sorted binding table (user overrides `100` > `minor.*` `60` > major/global `5-10`) via `modeMatches(b.Mode, facts)` and `EvalWhen(b.When, facts)` (`&&`, `!flag`, `field==value`, `field!=value`, `minor:<name>`), handles multi-key chords (`g g`, `g 1`, `F u`, etc.), and returns `Matched` or `Pending`.
   - For `ui.motion`, `resolveKey` injects `count` and `hasCount` into `args`, then calls `executeBoundAction` (`app.go:778-947`).
4. **Execution (`executeBoundAction` -> `Dispatcher.Execute`):** Injects focused record `id`/`kind` when the action's `Noun` matches, intercepts interactive prompt actions (opening forms/pickers/dialogs), checks `needsInput(spec, args)` to launch an auto-generated `actionForm`, and executes via `runAction` -> `Dispatcher.Execute`.

### 4.2 Entry Point 2: Command Palette, Contextual Actions & Typed Forms (`overlays.go`, `form.go`, `forms.go`)
- **`:` (`ui.palette.open`) / `;` (`ui.actions.open`):** Opens the reusable overlay backed by `Catalog.Search(query)` (filtered to active minor modes + `normal` for `;`). Pressing Enter runs `paletteAction` (`forms.go:118-153`), which pre-fills focused `id`/`kind`, opens `openRecordForm` for `record.set`, `createForm` for `record.create`, `actionForm` if required params are missing, or executes directly via `executeBoundAction`.
- **`e` (`record.set`) -> `openRecordForm` (`form.go:66-195`):** Builds typed fields (`bool`, `int`, `color`, `ref`, `enum`, `multi_enum`, `tags`, `json`, `string`) from `NounSchema` + extra props + `id`/`kind`. Every toggle/step/dropdown/text save calls `commitFormFieldValue` (`form.go:382-399`) -> `a.dispatcher.Execute(ctx, "record.set", ...)`, immediately persisting to SQLite and refreshing `cache`.
- **Draft forms (`forms.go:20-333`):** `createForm`, `actionForm`, and nested `editEntries` reuse `recordForm` widgets locally via `formDraft` until `submitDraft()` invokes `a.runAction(...)` -> `Dispatcher.Execute`.

### 4.3 Entry Point 3: Catalog-Driven CLI (`internal/cli/cli.go`)
- `cmd/bright/main.go:96-99` routes any subcommand args to `cli.Runner.Execute` (`cli.go:37-107`).
- Supports `bright <noun> <verb> [--flag val] [--prop k=v] [--json]`, `bright action run <id>`, `bright version`, `bright about`, and `bright mcp ...`.
- Looks up `catalog.FindByNounVerb(noun, verb)` (zero duplicate command tree), parses flags + positional/alias normalization (`parseFlags`, `normalizeParams`, lines 183–296), executes `r.dispatcher.Execute(ctx, spec.ID, parsed)` (reusing the same fuzzy `resolveRefParams` as MCP), and formats text or `--json` output (`writeResult`, lines 331–357).

### 4.4 Entry Point 4: MCP JSON-RPC 2.0 Gateway (`internal/mcp/server.go`)
- `bright mcp serve` invokes `mcp.Server.ServeStdio` (`server.go:184-200`), reading NDJSON lines and calling `HandleLine` (`server.go:120-181`).
- `tools/list` projects 100% of `catalog.All()` via `Server.Tools()` (`server.go:57-111`), auto-generating JSON Schema `properties`, `required`, `enum`, `x-targetKind`/`x-targetKindFrom` from `ActionSpec.Params`.
- `tools/call` invokes `s.CallTool(ctx, params.Name, params.Arguments)` -> `s.dispatcher.Execute(...)`, returning indented JSON result content or `isError: true`. `bright mcp list` and `bright mcp call` expose the exact same methods over CLI (`cli.go:109-145`).

### 4.5 Entry Point 5: Internal Automation (`internal/pipeline/engine.go`, `internal/scheduler/engine.go`)
- Both engines accept an `ActionInvoker` callback wired in `dispatch.New` (`dispatcher.go:68-78`) and `Dispatcher.SetScheduler` (`dispatcher.go:47-60`) directly to `Dispatcher.Execute`.
- Pipeline `record` steps (`pipeline/engine.go:296-318`), Pomodoro `onCompleteAction` (`scheduler/engine.go:125-130`), and recurring `schedule` records (`scheduler/engine.go:174-215`) all trigger arbitrary catalog actions through this exact same execution gateway.

---

## 5. Honest Critique & Gaps

### 5.1 What Is Clean and Strong Today
- **Real zero-lag framebuffer & PTY isolation:** `render.Screen` double-buffered `[]vt.Cell` diffing + Mode 2026 single-syscall flush + `BlitVT` + off-thread 32KB PTY readers + 60Hz coalesced ticks with immediate keypress flush is solid, clean, and genuinely fast.
- **Zero-migration universal store & strict encapsulation:** One SQLite schema (`records`, `relations`, `events`) with `epoch` reactivity, transactional audit/undo log, zero hidden properties (`Record.AllProperties()`), and AST-enforced zero exported fields across 16 core structs (`TestStrictEncapsulationBoundaries`).
- **True 5-surface catalog parity:** One `ActionSpec` catalog drives Keybindings, Palette, Help/Inspector, CLI, and MCP JSON-RPC 2.0 with shared fuzzy reference resolution (`resolveRefParams`) and automated parity/hygiene tests (`TestSurfaceParity`, `TestNoBindingClashes`, `TestPageSwitchBindingHygiene`).
- **Data-driven keymap & forms:** Vim major modes + Emacs stackable minor modes + `when` guards over `domain.Facts` + live binding reloads from SQLite `binding` records; schema-driven typed property forms (`form.go`/`forms.go`) work uniformly across all built-in and user-defined nouns and settings.

### 5.2 Architectural Leaks, Imperative Switches & Gaps

1. **No Declarative `ViewNode` / Page Template Architecture (Biggest Gap):**
   - `pageOrder` (`state.go:25-37`), `cfgTabIdx % 7` (`state.go:620-637`), `overlayKind` (`state.go:39-48`), and all 7 page renderers (`pages_focus_feed.go`, `pages_agents_tasks.go`, `pages_pipe_data_cfg.go`) are imperative Go drawing functions with hardcoded coordinates, section names, and per-kind `switch rec.Kind` branches (`drawConfigPage:494-516`, `drawInspector:88-120`, `drawPaneContextSidebar:202-215`).
   - Users and agents can define new *nouns*, *bindings*, and *themes* at runtime, but cannot define or compose new *pages*, *views*, *widgets*, or *modal layouts* as data yet.

2. **Render-Time Side Effects & Store Queries Inside `draw*` Functions:**
   - `drawAgentsPage` (`pages_agents_tasks.go:108-115`) calls `a.mux.Resize(...)` (`TIOCSWINSZ` syscalls) and `a.mux.SnapshotCells(p.ID, nil)` (allocating a new `[]vt.Cell` slice per pane per frame; `ui.vtScratch` in `state.go:177` is unused).
   - `drawPipelinesPage` (`pages_pipe_data_cfg.go:45`) calls `pipeline.LoadSteps(context.Background(), a.store, selPipe)` (SQLite read inside paint) even though `a.stepsForSelectedPipeline()` already has `cache.steps` in memory on line 46.
   - `drawInspector` / `drawDataPage` (`forms.go:38-49`) and `drawRecordForm` (`form.go:277-285`) execute live `a.store.Get` queries during rendering to resolve reference labels.

3. **Expensive Full-Cache Rebuild on Every Epoch Tick (`state.go:205-293`):**
   - `refreshCacheIfNeeded()` executes **20+ SQLite `List` queries** and rebuilds/re-sorts the entire `keymap.Resolver` table (`a.keymap.Reload`) on *every* `store.Epoch()` increment — including every 1-second Pomodoro tick and every 400ms live pane update.

4. **Hardcoded Key Interception Bypassing `keymap.Resolver`:**
   - `handleNormalKey` (`app.go:602-776`) intercepts `ctrl+w`, `backtab`, task outliner `i/a/A/enter/o/O`, Agents `W`, Pipelines `o/J/K`, Feed composer motions, `w/b/tab/enter` *before* reaching `a.resolveKey(k)` (line 775).
   - `handleOverlayKey` (`overlays.go:500-643`) and `handleFormKey` (`form.go:727-996`) similarly hardcode `j/k/g/G/h/l/space/enter/q/i/a` switches instead of relying solely on data-driven `picker`/`form` bindings.

5. **Direct Store Writes, Monolithic Files & Undo Behavior:**
   - `commitTaskEdit`, `mergeBlankTask`, `insertTaskRelative` (`app.go:1185-1305`), and `saveComposerDraft` (`app.go:1596-1607`) write directly to `a.store`, bypassing `Dispatcher.Execute`.
   - `internal/app/app.go` is **1,749 lines** and `internal/dispatch/handlers.go` is **1,492 lines**; `dispatcher.go:142` hardcodes UI-routed action IDs instead of reading a field on `ActionSpec`.
   - Minor defects: `scrollOffset` (`scroll.go:11-17`) is unused dead code; `Store.Undo` (`store.go:649-693`) writes a new event on undo so consecutive `u` presses toggle the last change instead of walking backward through history; `TestStrictEncapsulationBoundaries` does not yet list `recordForm`/`formDropdown`/`formDraft`/`dataCache`.

### 5.3 Concrete Next Steps to Close These Gaps
1. **Introduce a pure `ViewNode` presenter layer (`internal/view`):** Project `dataCache` + `uiState` + `Facts` into a pure, store-free `[]ViewNode` tree (`split`, `region`, `scroll`, `overlay`, `table`, `list`, `form`, `terminal`, `card`), making `render.Screen` a dumb layout/paint walker and enabling user/agent-authored `page`/`view`/`template` records.
2. **Eliminate all render-time I/O and per-frame allocations:** Move `mux.Resize` to layout-change hooks, reuse a `[]vt.Cell` scratch slice in `SnapshotCells`, remove `pipeline.LoadSteps` from `drawPipelinesPage` (use `cache.steps`), and pre-populate `cache.labels` during cache refresh.
3. **Granular cache invalidation by changed `Event.Ref.Kind`:** Track per-kind epochs (`Store.KindEpoch(kind)`) so a 1s Pomodoro tick only reloads `pomodoros` and only `binding` edits trigger `keymap.Reload`.
4. **Move remaining hardcoded keys into `Catalog` + `bindings.json`:** Replace `handleNormalKey`/`handleOverlayKey`/`handleFormKey` switches with mode-scoped catalog bindings, add a routing tag on `ActionSpec`, and route inline task/draft edits through `Dispatcher.Execute`.
5. **Decompose god files & fix multi-step undo:** Split `app.go` and `handlers.go` into `< 1,000` LOC domain files, add `TestNoGodFiles` + cover `recordForm`/`formDraft`/`dataCache` in `TestStrictEncapsulationBoundaries`, delete unused `scrollOffset`/`vtScratch`, and track an undo cursor (`record.undone`) so consecutive undos step cleanly backward.

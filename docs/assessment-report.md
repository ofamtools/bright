# Bright — Comprehensive Technical & Product Assessment

**Assessed Commit:** `15ad567` (`main`) · **Date:** 2026-12-20  
**Scope:** Full source audit (49 files, 15,386 LOC), architectural review, test suite verification, and live CLI/MCP execution.

---

## Executive Summary

**Verdict:** `bright` is a remarkably cohesive, fast, ambitious early prototype with **genuinely strong low-level foundations** (zero-alloc Mode-2026 renderer, custom VT100 emulator with capability replies, zero-migration SQLite store, 5-surface catalog parity, and delightful outliner UX) — **currently held back from daily-driver readiness by three things:**

1. **Keybinding collisions & incomplete wiring** inside a 1,705-line `app.go` that breaks advertised flows (`a` on Tasks, `a`/`D` on Feed Signals, Config `h`/`l` tabs, Model Profiles, and workspace-filtered PTY attach).
2. **No daemon / cross-process reactivity**, leaving CLI and MCP unable to control live PTYs or notify a running TUI of external writes (including `agent.event` hooks).
3. **Several headline features are still prototype-grade** (the 7-step TDD pipeline demo fails at Step 5 when run live, 5 of 7 pages don't vertically scroll, Undo ping-pongs infinitely, and several minor-mode actions are stubs).

| Dimension | Rating | Notes |
|---|---|---|
| Core rendering & PTY foundation | **9 / 10** | Crisp Mode-2026 cell diffing, 0-alloc hot path, real VT100 + DSR/DA/OSC replies |
| Data model & 5-surface catalog | **8.5 / 10** | Clean zero-migration SQLite WAL + 84 actions synced across Keymap/Palette/Help/CLI/MCP |
| UX vision & ergonomics | **8 / 10** | Outliner editing, Emacs minor modes, Pomodoro mood tinting, `ctrl+a` leader mirroring |
| Everyday reliability & wiring | **5 / 10** | Shadowed keys, missing list scrolling, dead settings, ignored profile params, broken undo |
| Multi-process / autonomous readiness | **4 / 10** | No daemon, stale cross-process cache, fire-and-forget pipeline agent steps |

### Snapshot Metrics

| Metric | Measured Value |
|---|---|
| Total codebase | 15,386 lines across 49 `.go` & `.md` files |
| Direct Go dependencies | **4** (`creack/pty`, `go-runewidth`, `x/term`, `modernc.org/sqlite`) |
| Compiled binary size | 12 MB (`go1.27.1 darwin/arm64`) |
| Registered Catalog / MCP actions | **84** (100% parity verified by `TestSurfaceParity`) |
| `go vet ./...` & `go test -race ./...` | **Pass** across all 14 packages (`gofmt -l .` clean) |
| Framebuffer diff benchmark (`220×60`) | **29,632 ns/op (`0.03 ms`), `0 B/op`, `0 allocs/op`** (Apple M1 Max) |
| Largest source files | `internal/app/app.go` (1,705 LOC), `internal/dispatch/handlers.go` (1,327 LOC) |

---

## 1. The Pretty (Visuals, UX, Ergonomics & Craft)

- **Zero-lag terminal rendering done right (`internal/render/screen.go`):**
  Double-buffered flat `[]vt.Cell` grid with run-length SGR diffing wrapped in DEC Mode 2026 Synchronized Output (`\x1b[?2026h` ... `\x1b[?2026l`) flushed in one `write(2)` syscall. Keypresses flush immediately; high-throughput PTY streams coalesce on a 60Hz tick (`16ms`) off the UI thread.
- **High-craft TUI visual hierarchy (`internal/render/theme.go`, `internal/app/pages_*.go`):**
  The Obsidian Violet palette, subtle `▎` magenta focus rails, semantic pill badges, muted secondary metadata, and lack of cluttered nested borders look far closer to a modern desktop tool than a typical terminal app.
- **Pomodoro ambient mood tinting (`internal/app/state.go:239-260`):**
  Running a Pomodoro dynamically shifts `pal.Bg` and `pal.Accent` across `focus` (deep emerald), `break` (warm amber), and `paused` (muted violet), plus displays a live `◉ FOCUS 24:59` badge in the top bar. Subtle, tactile, genuinely pleasant.
- **Effortless outliner task editing (`internal/app/app.go:1369-1511`):**
  `o` (insert below), `O` (insert in place pushing current down), `Enter` (commit & open new blank sibling below in Insert mode), `Backspace` on a blank task (delete & jump cursor to end of previous task in Insert mode), and `Esc` (commit verbatim — **never** deletes blank tasks) feel immediately natural. Tested explicitly in `TestTasksDrawerFocusAndOutlinerEditing`.
- **Emacs stackable minor modes driving 4 surfaces in lockstep (`internal/app/state.go:658-680`, `internal/keymap/keymap.go`):**
  Moving focus across heterogeneous records on `[1] Focus` (e.g., `question` -> `turn` -> `task` -> `pane` -> `pr` -> `slack_message`) seamlessly swaps the top-bar `λ minor.*` indicator, right-hand Inspector `TOP ACTIONS`, footer key hints, and live single-key dispatch with zero stale listeners.
- **Universal `ctrl+a` leader mirroring inside live PTYs (`internal/app/app.go:536-559`):**
  Instead of maintaining a duplicate tmux-style key table, `ctrl+a <any outside key>` cleanly drops to normal mode and routes through the regular handler (`ctrl+a ctrl+a` forwards literal `0x01`, `ctrl+a d` detaches).
- **Consistent GNU Readline + kill ring everywhere (`internal/textedit/buffer.go`):**
  Every text field (Feed composer, `/` search, `:` palette, `;` actions, input dialogs, inline task editor) shares one encapsulated `textedit.Buffer` supporting `ctrl+a/e/b/f/h/d/w/u/k/y/t`, `alt+b/f/d/backspace`, and CSI word-arrow sequences.

---

## 2. The Good (Architecture & Engineering Foundations)

- **Zero-framework, 4-dependency pure-Go stack (`go.mod`):**
  Skipping Bubble Tea paid off: total control over frame pacing, raw byte passthrough (`Key.Raw`), hardware cursor placement, and zero-allocation blitting (`Screen.BlitVT`).
- **True zero-migration universal store (`internal/store/store.go`, `internal/domain/record.go`):**
  Three SQLite WAL tables (`records`, `relations`, `events`) store every entity (`task`, `pane`, `turn`, `pipeline`, `step`, `run`, `pr`, `slack_message`, `video`, `link`, `document`, `snippet`, `question`, `profile`, `schedule`, `pomodoro`, `harness`, `mode`, `binding`, `theme`, `setting`, `noun`) in one uniform shape. Even `id`, `kind`, `createdAt`, and `updatedAt` are inspectable via `Record.AllProperties()` and editable through `Store.Patch()` (which even cascades `kind`/`id` renames across `relations`).
- **Single-source-of-truth 5-surface catalog (`internal/catalog/`, `internal/cli/`, `internal/mcp/`):**
  Declaring an `ActionSpec` once in `builtins.go` automatically generates keybindings, Command Palette entries, `?` Help, CLI subcommands (`bright <noun> <verb>`), and JSON-RPC 2.0 MCP tools (`bright mcp serve`). `TestSurfaceParity` statically enforces 100% parity (84/84 actions).
- **Static architectural guardrails (`internal/archtest/architecture_test.go`):**
  `TestStrictEncapsulationBoundaries` uses Go's `go/ast` parser to assert **zero exported struct fields** on all 15 stateful types (`Store`, `Catalog`, `Resolver`, `Terminal`, `Multiplexer`, `App`, `uiState`, etc.). That discipline is rare and keeps package boundaries clean.
- **Thoughtful VT100 terminal compatibility (`internal/vt/terminal.go`):**
  Answering `DSR` (`CSI 6n` / `CSI ?6n`), `DA` (`CSI c` / `CSI >c`), `OSC 10`/`11` foreground/background queries, and Kitty keyboard protocol (`CSI ?u` -> `\x1b[?0u`) directly back to the PTY master fd prevents modern TUI agents (`claude`, `codex`, `agy`, `omp`) from hanging or timing out at startup.
- **Task-anchored context propagation (`internal/store/store.go:753-832`, `internal/signals/extractor.go`):**
  Dispatching an agent automatically formats the task and its entire recursive subtask tree (`FormatTaskTreePrompt`), and the background `signals.Extractor` scans output for PRs, URLs, doc paths, fenced code snippets, and questions, wiring them back to both `pane` and `task`.
- **Strong documentation discipline (`docs/*.md`):**
  The three design docs accurately explain intent, include real code excerpts, and candidly call out known gaps (like hardcoded switches in `handleNormalKey`).

---

## 3. The Bad (Verified Bugs & Broken Flows)

Every item below was verified directly in source code and/or via live CLI execution.

### 3.1 Severe Keybinding Collisions & Shadowing (`internal/app/app.go:670-866`)
Because `handleNormalKey` intercepts dozens of keys in hardcoded Go `switch` blocks **before** calling `a.keymap.Feed()`, multiple advertised minor-mode actions are completely unreachable from the keyboard:

| Surface / Context | Advertised Key & Action | What Actually Happens | Code Reference |
|---|---|---|---|
| `[4] Tasks` & Tasks Drawer | `a` -> `task.dispatch_agent` (shown in page header, Inspector & `?` Help) | Intercepted by outliner `startTaskEdit("a")` — enters inline title edit instead of dispatching an agent | `app.go:715-719`, `pages_agents_tasks.go:296` |
| `[2] Feed` -> Signals view (`Q`) | `a` answer question / approve PR, `D` PR diff, `x` dismiss | Swallowed by `composerBuf.HandleVimMotion()` (`i,a,A,C,D,x,w,b,e,0,^,$,h,l`) even when viewing Signals! | `app.go:773-783`, `pages_focus_feed.go:344` |
| `[2] Feed` -> Turns view | `U` -> `turn.toggle_read`, `S` -> `turn.summarize` | Intercepted by Feed filter chips (`feedUnreadOnly`, `feedStarredOnly`) | `app.go:730-745`, `builtins.go:315-333` |
| `[2] Feed` composer bar | Pill displays `k Task` | `k` moves cursor UP (`app.go:678`); `tab` actually cycles the task (`app.go:832`) | `pages_focus_feed.go:189`, `app.go:832` |
| All pages | `w`, `b` | Hardcoded to jump ±3 rows globally (`app.go:824-829`), shadowing any future/custom binding | `app.go:824-829` |

### 3.2 Config Page `h`/`l` Can Never Reach `Schedules` or `Pomodoros`
`pages_pipe_data_cfg.go:404` and `state.go:639` define **7 Config tabs** (`Modes`, `Bindings`, `Themes`, `Settings`, `Profiles`, `Schedules`, `Pomodoros`), and `tab` cycles `(cfgTabIdx + 1) % 7` (`app.go:838`).  
However, `h`/`left` uses `(cfgTabIdx + 4) % 5` (`app.go:793`) and `l`/`right` uses `(cfgTabIdx + 1) % 5` (`app.go:809`) — a leftover from when Config had 5 tabs.

### 3.3 Model Profiles Are Mostly Cosmetic
`submitFeedPrompt()` (`app.go:1645-1675`) looks up `prof := a.activeProfile()`, reads **only** `harness`, and discards `model`, `effort`, `permissionMode`, `extraArgs`, and `cwd`. Neither `pane.spawn` (`handlers.go:535-580`) nor `HarnessSpec.BuildCommand()` (`mux/harness.go:92-114`) accepts or forwards model, effort, or permission flags to `claude`, `codex`, `agy`, or `omp`. Switching between `Claude · Opus (high)` and `Claude · Sonnet (med)` launches the exact same command.

### 3.4 Demo 7-Step Pipeline Fails Deterministically When Executed
Running `./bright --demo pipeline run --id pipe-tdd-7step --json` fails every time at Step 5, and would fail again at Step 7:
1. **Step 4 -> Step 5 mismatch:** Step 4 runs `go test -count=1 ...` (without `-v`), which outputs `ok bright/internal/...` and never prints `PASS`. Step 5 is a `gate` checking `expect: "PASS"` against Step 4's output, so it **always fails** (`"gate failed: expected \"PASS\" in prior output"`).
2. **Step 7 loses `args`:** `pipeline.LoadSteps()` (`internal/pipeline/engine.go:303-312`) loads standalone `kind="step"` records but **never decodes `args`**, and `demo.go:142-154` never persisted `args` onto `step-tdd-s7-land`. Step 7 (`record.set`) therefore fails with `kind, id, and key are required`.
3. **Silent CLI exit 0 on failed pipeline:** `./bright --demo pipeline run --id pipe-tdd-7step` prints `run:run-e59f5006  run-e59f5006` and exits with status **0** even though the run status is `"failed"`.

### 3.5 `Store.Undo()` Ping-Pongs Infinitely & Drops Relations
In `internal/store/store.go:708-750`, `Undo()` reads the latest event and calls `s.Upsert()` or `s.Delete()`. Because those methods append a **new** `record.updated`/`record.created`/`record.deleted` event to `events`, pressing `u` a second time simply undoes the first undo (infinite 1-step oscillation). Additionally:
- `record.deleted` never snapshots or restores deleted `relations`.
- Undoing a rename (`id` or `kind` changed via `Patch`) calls `Upsert(before.Kind, before.ID)` without removing the renamed `after` row, leaving a duplicate.

### 3.6 Workspace-Filtered Agents Page Can Attach to the Wrong Live PTY
When filtering `[3] Agents` by task workspace (`W`), `a.ui.agentIdx` indexes into `visibleWorkspacePanes()`. However:
- `handleTerminalKey()` (`app.go:530`) indexes into `a.mux.List()` instead of `visibleWorkspacePanes()`, **routing live keystrokes to the wrong agent PTY**!
- `handleUIAction("pane.attach")` (`app.go:1129`) and `handleUIAction("turn.open_pane")` (`app.go:1164`) have the same `a.mux.List()` mismatch.

### 3.7 Zero Vertical Scrolling on 5 of 7 Pages
Only `[2] Feed` cards (`feedScroll`) and the Command Palette overlay scroll their viewport. `drawFocusPage`, `drawTasksPage`, `drawTasksDrawer`, `drawDataPage` (both noun sidebar and record table), `drawConfigPage`, and `drawPaneContextSidebar` all iterate from index `0` and `break` at `r.Y+r.H-1`. Once a list exceeds screen height, moving down with `j` or `G` moves the cursor off-screen where you cannot see the selected item.

### 3.8 Cross-Process Stale Cache (Breaks External CLI/MCP & `agent.event` Hooks)
`Store.epoch` (`internal/store/store.go:34`) is an in-process `atomic.Int64`. When an external process (like `bright mcp serve`, a CLI command, or an agent calling `bright agent event --pane ... --state done`) writes to `bright.db`, a running TUI process's `Store.Epoch()` never changes — so the TUI never refreshes until you mutate something inside the TUI itself. SQLite's `PRAGMA data_version` exists specifically to detect external commits cheaply.

### 3.9 Per-Frame SQLite Query on Pipelines Page
Despite `docs/state-focus-and-motions.md` stating steady-state frames execute zero SQLite queries, `drawPipelinesPage()` (`internal/app/pages_pipe_data_cfg.go:42`) calls `pipeline.LoadSteps(context.Background(), a.store, selPipe)` on **every render frame** — even though `a.ui.cache.steps` is already cached!

### 3.10 Destructive & External Side Effects Have Zero Confirmation
- `pr.approve` (`internal/dispatch/handlers.go:780-790`) executes `gh pr review <num> -R <repo> --approve` immediately on a single keypress (`a`) with no confirmation prompt — ironic given demo question `qst-agent-01` explicitly asks whether it should confirm first.
- `record.delete` and `pane.stop` declare `Destructive: true` in `ActionSpec`, yet nothing in `App`, `Dispatcher`, or `CLI` ever inspects `Destructive`.

---

## 4. The Ugly (Architectural Debt, Performance Traps & Fragilities)

### 4.1 God Files & Broken Layer Discipline
- `internal/app/app.go` is **1,705 lines** and `internal/dispatch/handlers.go` is **1,327 lines** — both well past clean maintainability thresholds (~500–800 lines).
- `app.go` bypasses `Dispatcher` and calls `a.store.Create` / `SetProperty` / `Delete` directly in outliner editing (`commitTaskEdit`, `handleTaskEditKey`, `insertTaskRelative`) and `onPaneStateChange`, violating the single-execution-gateway invariant.
- `handleNormalKey` contains ~200 lines of nested page-specific `if`/`switch` branching that directly conflicts with the pure-data `Catalog` + `Resolver` design (already acknowledged in `docs/bindings-and-input.md` §7).

### 4.2 Hidden SQLite Write & Query Amplification During Normal Use
Every store write bumps `Store.epoch`, which triggers `refreshCacheIfNeeded()` (`internal/app/state.go:171-265`):
- That single reload fires **23 separate SQLite `SELECT` queries** AND performs a full `a.keymap.Reload()` (re-sorting all bindings).
- **Amplifier 1 (Pomodoro):** While a Pomodoro runs, `scheduler.TickOnce` writes `remainingSec` to SQLite **every 1 second** -> 23 `SELECT`s + `keymap.Reload` every second + an unbounded `events` table growing by 3,600 rows/hour of undo history! (Which also wipes out real user undo history within 20 seconds since `Undo()` only scans the last 20 events!)
- **Amplifier 2 (Streaming Agents):** `mux.monitorLoop` fires `onPaneStateChange` every **400ms** whenever `term.Epoch()` changes -> `Upsert(pane)` + `List(turn)` + `Patch(turn)` -> **~25 SQLite queries + `keymap.Reload` 2.5 times per second per active pane**, plus flooding the `events` table with pane/turn update rows!

### 4.3 Fragile PTY State Detection & Signal Extraction Heuristics
- **`detectNeedsInput` (`internal/mux/mux.go:577-586`):** Scans raw PTY byte chunks (still containing ANSI escapes) for substrings like `continue?` or `do you want to`, AND `readLoop` **overwrites** `sess.needsInput = needs` on every subsequent read chunk (`mux.go:453`). A trailing newline or reset sequence immediately clears `needsInput` back to `false`, while normal agent prose or diffs containing `"continue?"` trigger false positives.
- **`signals.reAgentAsk` (`internal/signals/extractor.go:23`):** Scans the full `PlainText()` screen every 400ms for `"should i"`, `"which approach"`, etc. Viewing source code, PR diffs, or docs containing those phrases spawns phantom `question` records.
- **Cross-repo PR ID collision (`extractor.go:59`):** PR IDs are `fmt.Sprintf("pr-%s", numStr)` — PR #42 in `repo-a` overwrites PR #42 in `repo-b`.
- **In-memory `seen` set (`extractor.go:34`):** Lost on restart, causing re-scans and unnecessary writes on startup.
- **Collision-prone pane IDs (`mux.go:118`):** `fmt.Sprintf("pane-%d", time.Now().UnixNano()%100000)` has a tiny 100k space and non-monotonic ordering.
- **Uncoordinated `SendLine` (`mux.go:228-238`):** Spawns a detached `go func() { time.Sleep(60ms); Write('\r') }()`, which can race with user typing, rapid sends, or pane close.

### 4.4 Subtle Data & Platform Sharp Edges
- **Shallow `Record.Clone()` (`internal/domain/record.go:54-58`):** `maps.Copy` clones only the top-level map; nested slices/maps (`steps`, `stepLogs`, `todayHistory`, `choices`) remain aliased.
- **5 of 6 seeded settings are dead (`internal/store/seed.go:730-778`):** `ui.inspector`, `ui.fps_cap`, `mux.layout`, `mux.leader`, and `agent.default_harness` are stored and editable in Config, but **never read anywhere** in Go code (only `ui.theme` works).
- **macOS-only external helpers (`internal/dispatch/handlers.go:1244-1267`):** `open` and `pbcopy` are hardcoded with no Linux/WSL fallbacks (`xdg-open`, `wl-copy`/`xclip`).
- **Full-table scans in Go (`internal/store/store.go:374-415`):** `Store.List()` loads every row of a kind, unmarshals every JSON blob, and filters/sorts in Go. Fine for hundreds of records, will hurt once `events`/`turns`/`runs` hit thousands.

---

## 5. What's Making It Incomplete (Prototype -> Daily Driver Gaps)

1. **No background daemon / IPC socket:**
   `cmd/bright/main.go:72` only creates `mux.New(nil)` when launching the TUI (`len(rest) == 0`). Consequently, `bright pane spawn`, `bright pane send`, `bright pane snapshot`, and `bright mcp serve` **cannot interact with live PTYs**. A real multi-agent orchestrator needs a long-lived daemon (Unix socket + HTTP/MCP) so TUI restarts don't kill running agents and CLI/MCP/hooks talk to the same live multiplexer.
2. **Terminal emulator gaps for daily agent work (`internal/vt/terminal.go`, `internal/keymap/key.go`):**
   - `scrollback` stores up to 1,000 evicted lines, but **there is zero UI or API to scroll back and read them** (huge issue when an agent prints a long diff or stack trace).
   - No mouse support (click to focus pane/row, wheel scroll, text selection/copy).
   - No bracketed paste (`\x1b[200~` ... `\x1b[201~`) — pasting multi-line prompts into Feed or dialogs splits on `\n` and submits prematurely!
   - No Kitty CSI-u / `modifyOtherKeys` decoding (so `shift+enter` for newline vs `enter` to submit isn't possible).
   - `vt.Terminal.Resize` truncates without reflow, SGR colon subparams (`38:2::R:G:B`) aren't parsed, and overwriting the second half of a wide rune leaves an orphan leading cell.
   - `\r` and `\n` both map to `"enter"` (`keymap/key.go:64`), swallowing `ctrl+j`.
3. **Autonomous 7-step pipeline is still a mockup:**
   The live matrix UI looks great with seeded `run-tdd-1..5` rows, but `pipeline.Engine` still fire-and-forgets on `agent` steps, ignores `loopBackTo` (even though `step` schema defines it!), lacks `StepCheck` completion handshakes, lacks `contractSHA` lock verification, and lacks git worktree isolation.
4. **Property editing UX is raw:**
   Pressing `e` opens a single-line `key=value` text prompt (`app.go:902`) — even though `NounSchema` already defines rich `PropertyType` metadata (`PropEnum`, `PropBool`, `PropRef`, `PropText`, `PropColor`). There's no enum picker, inline bool toggle, ref picker, or multiline editor.
5. **Stubbed minor-mode actions:**
   `video.transcribe`, `video.extract_frames`, `slack.reply`, and `turn.summarize` only patch placeholder strings into SQLite rather than invoking real tools (`ffmpeg`, transcription, Slack API, or an agent).
6. **Half-wired `Today` workflow:**
   `task.mark_today` and `task.rollover_today` exist in the catalog and handlers, but neither `[1] Focus` nor `[4] Tasks` displays Today badges, filters by Today, or renders `todayHistory`.
7. **Promised extensibility isn't implemented yet:**
   `ui.page` (agent-authored declarative `ViewNode` pages), JSON/Markdown file watching, and external extension/MCP-federation loading are documented in `docs/design-principles-and-architecture.md` as designs only.
8. **Test coverage is happy-path thin:**
   Every package has 1–3 smoke tests (all passing!), which is a good start, but there are no tests for key-collision freedom, multi-step undo, viewport scrolling, workspace-filtered PTY routing, `pipe-tdd-7step` end-to-end execution, or concurrent store + mux stress.

---

## 6. What We Should Work On Next (Prioritized Roadmap)

### P0 — Fix High-Impact Bugs & Broken Promises (1–2 Days)
1. **Resolve every keybinding collision & move motions into Catalog:**
   Eliminate the hardcoded key `switch` in `handleNormalKey` (`app.go:670-866`) per `docs/bindings-and-input.md` §7. Specifically fix:
   - `[4] Tasks` / Drawer `a` vs inline edit (e.g., use `i`/`enter` for inline edit so `a` dispatches agents cleanly).
   - `[2] Feed` Signals view (`!feedSignalsView` guard on composer Vim motions so `a`/`D`/`x`/`o` work on Questions & PRs).
   - `[2] Feed` filter keys vs `minor.turn` (`U`/`S` collision) and fix the `k Task` -> `tab Task` label lie.
   - Config `h`/`l` modulo `% 5` -> `% 7`.
2. **Fix workspace-filtered PTY routing:**
   Use `visibleWorkspacePanes()` consistently in `handleTerminalKey`, `pane.attach`, and `turn.open_pane`.
3. **Wire Model Profiles end-to-end:**
   Pass `model`, `effort`, `permissionMode`, `extraArgs`, and `cwd` from `profile` -> `pane.spawn` -> `HarnessSpec.BuildCommand()` with per-harness flag mapping (`--model`, `--effort`, etc.).
4. **Add viewport scrolling to all list/table views:**
   Extract one reusable `listViewport` helper (10 lines) and apply it to `Focus`, `Tasks`, `Tasks Drawer`, `Data` (sidebar + table), `Config`, and `Pane Context Sidebar`.
5. **Fix `Store.Undo()`, Pomodoro write storm, and per-frame SQLite leak:**
   - Stop persisting Pomodoro `remainingSec` every second (store `startedAt` + `durationSec` and compute remaining time in memory, writing only on state transitions!).
   - Don't append `record.*` undo-eligible events for background telemetry (`onPaneStateChange`) or for `Undo()` itself (mark undo events `eventKind="record.undone"` and track an undo cursor, plus snapshot/restore deleted relations).
   - Read steps from `a.ui.cache.steps` in `drawPipelinesPage` instead of querying SQLite every frame.
   - Add a `confirm` overlay flow for `Destructive: true` actions and external side effects (`pr.approve`).
6. **Fix `pipe-tdd-7step` demo & CLI exit codes:**
   Add `-v` to Step 4 (or match `ok`), persist/load `step.Args` in `LoadSteps()`, and return a non-zero exit code from CLI when a pipeline run fails.

### P1 — Architectural Clean-Up & Performance Hygiene (2–3 Days)
7. **Split god files (`app.go`, `handlers.go`) by domain:**
   - Split `app.go` into `runtime.go` (event loop), `input.go` (key routing), `outliner.go`, `composer.go`, `actions_ui.go`.
   - Split `handlers.go` into domain files (`handlers_record.go`, `handlers_task.go`, `handlers_pane.go`, `handlers_domain.go`, `handlers_schedule.go`).
   - Route outliner mutations through `Dispatcher` so UI never writes straight to `Store`.
8. **Granular cache invalidation + cross-process sync:**
   - Check `PRAGMA data_version` on a lightweight poll (or file/IPC notification) so external CLI/MCP/`agent.event` writes repaint a running TUI immediately.
   - Replace the 23-query blanket reload with kind-scoped invalidation (`dirtyKinds map[string]bool`) and only call `keymap.Reload()` when `kind == "binding"` changes.
9. **Wire the 5 dead settings + harden heuristics:**
   - Read `ui.inspector`, `ui.fps_cap`, `mux.layout`, `mux.leader`, and `agent.default_harness` from `Store`.
   - Run `detectNeedsInput` on ANSI-stripped screen lines (with sticky latch until user writes) rather than raw byte chunks; scope `signals.Extractor` PR IDs by `repo+number` and persist dedupe keys; add cross-platform clipboard/open helpers; deep-clone `Record.Props`.

### P2 — Daily-Driver Multiplexer & UX Upgrades (3–5 Days)
10. **Daemon + Unix Socket IPC (`bright daemon`):**
    Move `Multiplexer`, `Pipeline.Engine`, `Scheduler`, and `Store` into a lightweight background daemon so:
    - Closing/restarting the TUI never kills live Claude/Codex/Agy/OMP sessions.
    - `bright pane spawn|send|snapshot` and `bright mcp serve` operate on real live PTYs.
11. **Essential terminal ergonomics:**
    - Pane scrollback / copy mode (`ctrl+a [` to browse the 1,000-line `vt.scrollback` ring).
    - Bracketed paste (`\x1b[200~`...`\x1b[201~`) + multiline prompt composer + `shift+enter`.
    - Mouse click-to-focus & scroll wheel (SGR 1006).
12. **Schema-driven property editors & `Today` view:**
    Use `NounSchema.Properties` (`enum`, `bool`, `ref`, `color`, `text`) inside the Inspector / `e` editor instead of raw `key=value`, and surface `Today` tasks & rollover history on `[1] Focus` and `[4] Tasks`.

### P3 — Differentiators (Next Wave)
13. **Autonomous 7-step pipeline engine:** Implement `pipeline.submit_check`, `contractSHA` lock enforcement, `loopBackTo` retries, and `git worktree` isolation.
14. **Declarative `ui.page` (`ViewNode` JSON) renderer:** Let agents create live custom pages via MCP (`ui.create_page`) sharing the exact same `Screen` primitives.
15. **Live JSON/Markdown file watcher + external MCP/shell extension loader:** Unlock zero-recompile custom nouns + executable actions.

---

## Closing Thought

The bones of `bright` are **exceptionally good** — building a 0-alloc Mode-2026 framebuffer, real VT100 emulator with capability replies, zero-migration universal SQLite graph, and 84-action 5-surface catalog in 15K lines with only 4 dependencies is genuinely impressive engineering.

The highest-leverage move right now isn't adding more nouns or pages — it's **P0 + P1**: fixing the keybinding collisions, wiring profiles/settings/scrolling/undo, stopping the 23-query cache storm, and breaking up `app.go`. Once those rough edges are gone, adding the background daemon + pane scrollback will turn `bright` from a very cool demo into something you can actually live in all day.

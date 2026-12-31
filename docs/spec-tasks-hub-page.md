# Specification: Matomeru-Style Tasks Hub Page (`[4] Tasks`)

- **Task:** `task-06f1cb45` — SETUP tasks page like in `~/proj/matomeru/`
- **Subtask:** `task-edf532c6` — it should be a hub/central location to see lane info, pane info, artifact info, have back-and-forth communication with agents… even by sending prompts to their pane
- **Isolated Worktree:** `wt-d9116b8334`
  - **Path:** `/Users/unixsuperhero/proj/bright/gemini-neon-task-06f1cb45`
  - **Branch:** `tdd/task-06f1cb45-tasks-hub-page` (branched from `main` @ `a711a05`)
- **Reference Implementation:** `~/proj/matomeru/` (`views/work_section.go`, `views/lane_strip.go`, `views/work_extras.go`, `app/work_views.go`, `app/task_lane_strip.go`, `app/task_threads.go`, `app/panes_composer.go`)
- **Architectural Laws (Zero Exceptions):**
  1. **Strict Encapsulation (`TestStrictEncapsulationBoundaries`):** Zero exported fields on stateful structs, zero anonymous struct embedding on stateful structs, zero same-package cross-receiver private field accesses (`go/types` gate).
  2. **5-Surface Catalog Parity (`TestSurfaceParity`):** Every new action declared once in `internal/catalog/builtins.go` projects automatically to Keybindings, Command Palette, Contextual Help/Inspector, CLI (`bright <noun> <verb>`), and MCP (`tools/list`).
  3. **Zero Binding Clashes & Hygiene (`TestNoBindingClashes`, `TestPageSwitchBindingHygiene`):** Zero key collisions across every `(page, kind)` pair; `[` and `]` remain exclusively bound to page switching; zero backslash-prefixed keys.
  4. **Human Labels & Zero Raw Syntax (`TestReferenceParamsDeclareTheirTarget`, `TestNoRawSyntaxPromptsInApp`):** Every ref parameter declares `Type: "ref"` with `TargetKind` (or `TargetKindFrom`); zero `openInputDialog` titles/hints asking for JSON, `key=value`, `format:`, or raw `ID`s.
  5. **Single System, One Renderer Per Surface, Opt-Out Settings:** One shared `drawTasksPage` renderer controlled by declarative `setting` records (`ui.tasks_hub_split`, `ui.tasks_lane_strip`), projecting real `domain.Record` values so existing Emacs minor modes (`minor.task`, `minor.pane`, `minor.turn`, `minor.document`, `minor.pr`, `minor.snippet`, `minor.link`, `minor.question`, `minor.lane`) and the right-hand Inspector work automatically with zero special-case modal wrappers.
  6. **Zero-Lag UI Loop:** Zero SQLite queries or blocking PTY I/O inside `drawTasksPage`; all hub data reads strictly from the epoch-cached `dataCache` snapshot and in-memory `mux.Backend` snapshots.

---

## 1. Disjoint `ownedGlobs` & Execution Ownership

Every implementation stream and Step 2 contract test suite owns a strictly disjoint file set (`StreamA ∩ StreamB = ∅`, `StreamA ∩ StreamC = ∅`, `StreamB ∩ StreamC = ∅`, and `(StreamA ∪ StreamB ∪ StreamC) ∩ LockedTests = ∅`).

| Owner / Stream | Responsibility | `ownedGlobs` (Strictly Disjoint) | Preservation & Hygiene Constraints |
|---|---|---|---|
| **Stream A — Catalog, Schema & Settings** | Register 6 new catalog actions + first-class `lane` noun + `minor.lane` mode + 2 opt-out settings (`ui.tasks_hub_split`, `ui.tasks_lane_strip`) | `internal/catalog/builtins.go`<br>`internal/store/seed.go` | Preserve all existing actions, nouns, modes, and settings. `lane` noun MUST declare `LabelProp: "title"` in `Properties` (`PropString`) and `Columns`. All ref params MUST declare `Type: "ref"` + `TargetKind`. |
| **Stream B — Atomic Backend Dispatch** | Implement `task.send_prompt` (live pane send vs auto-pick vs spawn anchored to task without stealing page focus) + headless `UIEffect` handlers for the 5 `task.hub_*` actions | `internal/dispatch/handlers.go` | Zero regressions on `task.dispatch_agent`, `pane.send`, `pane.spawn`, `turn.reply`. `task.send_prompt` MUST never fabricate prompt text and MUST keep `UIEffect == ""` so the TUI stays on `[4] Tasks`. |
| **Stream C — Tasks Hub Presenter, Renderer & Keystroke Wiring** | Build unified split Tasks Hub (`pages_tasks_hub.go`), remove old `drawTasksPage` from `pages_agents_tasks.go`, wire `uiState`/`dataCache`, Vim motions, focus switching, and docked prompt composer | `internal/app/pages_tasks_hub.go` *(new)*<br>`internal/app/pages_agents_tasks.go`<br>`internal/app/state.go`<br>`internal/app/motions.go`<br>`internal/app/app.go` | Keep `pages_tasks_hub.go` `< 750` lines (zero god files). Zero exported fields added to `uiState`/`dataCache`. Passive snapshot structs in `pages_tasks_hub.go` MUST have zero receiver methods so `CheckCrossReceiverAccess` reports 0 violations. Preserve 100% of existing outliner behavior when `taskHubFocus == false` and `taskView == "all"`. |
| **Step 2 Contract Tests** (`lockedFiles[]`) | Compile-safe Red TDD behavioral, keystroke, dispatch, and parity tests covering `AC-1`..`AC-12` | `internal/app/tasks_hub_contract_test.go` *(new)*<br>`internal/dispatch/task_send_prompt_test.go` *(new)* | **Compile-Safety Rule:** Every Step 2 test MUST compile cleanly against `HEAD` (`a711a05`) BEFORE Step 3 runs! Drive tests strictly through existing public/package APIs (`store.Open`, `store.SeedDefaults`, `store.SeedDemo`, `catalog.NewDefault`, `dispatch.New(...).Execute`, `mcp.NewServer`, `keymap.NewResolver`, `app.New`, `App.SetSize`, `App.HandleKeyForTest`, `App.RenderFrame`) — NEVER reference new unexported fields or helpers that do not exist on `HEAD`. Step 3 MUST NOT edit any file in `lockedFiles[]`. |

---

## 2. Data Model, Schema & Opt-Out Settings (`Stream A`)

### 2.1 First-Class `lane` Noun (`internal/store/seed.go`)

Add `lane` to `defaultNouns()` (zero DB migrations) so agents and users can track Matomeru-style lanes alongside Mabuchii's existing pipeline `run` and `worktree` records:

```go
{
	Kind:        "lane",
	LabelProp:   "title",
	Plural:      "Lanes",
	Icon:        "∥",
	Color:       "cyan",
	Description: "Tracked agent workstreams/lanes linked to tasks, panes, worktrees, and PRs.",
	MinorMode:   "minor.lane",
	ParentProp:  "parentId",
	Columns:     []string{"title", "laneStatus", "taskId", "paneId", "branch"},
	Properties: []domain.PropertySpec{
		{Name: "title", Type: domain.PropString},
		{Name: "laneStatus", Type: domain.PropEnum, Options: []string{"planned", "running", "review", "done", "merged", "parked", "cancelled"}, Default: "planned"},
		{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
		{Name: "parentId", Type: domain.PropRef, TargetKind: "lane"},
		{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
		{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
		{Name: "branch", Type: domain.PropString},
		{Name: "summary", Type: domain.PropText},
	},
}
```

And register `minor.lane` in `defaultMinorModes()`:
```go
"minor.lane": {
	"title":       "Lane Mode",
	"targetKind":  "lane",
	"enabled":     true,
	"priority":    65,
	"description": "Contextual actions for tracked workstream lanes linked to tasks, panes, and worktrees.",
},
```

### 2.2 Declarative Opt-Out Settings (`internal/store/seed.go`)

Every layout change MUST provide an opt-out setting in `defaultSettings()`:

| Setting ID | `value` (Default) | `valueType` | `category` | Behavior When `false` |
|---|---|---|---|---|
| `ui.tasks_hub_split` | `true` | `"bool"` | `"layout"` | Renders full-width Tasks Outliner inside the exact same `drawTasksPage` renderer (hides the right-hand Hub panel; pressing `l`/`ctrl+w l` stays on outliner). |
| `ui.tasks_lane_strip` | `true` | `"bool"` | `"layout"` | Suppresses the second-line Matomeru-style lane progress strip beneath task rows while keeping compact inline counts. |

---

## 3. 5-Surface Catalog Actions & Clash-Free Bindings (`Stream A` & `Stream B`)

Declare all 6 actions in `internal/catalog/builtins.go`:

| Action ID | Noun / Verb | Mode | `DefaultKey` | `When` | `ShortLabel` | Params (Typed) |
|---|---|---|---|---|---|---|
| `task.send_prompt` | `task` / `send_prompt` | `minor.task` | *(none — invoked via Hub composer `m`, Palette, CLI, MCP)* | `focusedKind==task` | `send prompt` | `id` (`ref` -> `task`, **required**), `text` (`string`, **required**), `paneId` (`ref` -> `pane`), `harness` (`ref` -> `harness`), `spawnNew` (`bool`, default `false`) |
| `task.hub_compose` | `task` / `hub_compose` | `normal` | `m` | `page==tasks` | `message agent` | *(none)* |
| `task.hub_pick_target` | `task` / `hub_pick_target` | `normal` | `W` | `page==tasks` | `target pane` | `paneId` (`ref` -> `pane`) |
| `task.hub_cycle_view` | `task` / `hub_cycle_view` | `normal` | `alt+v` | `page==tasks` | `work view` | `view` (`string`, enum `["all","active","needs_you","done"]`) |
| `task.hub_cycle_tab` | `task` / `hub_cycle_tab` | `normal` | `alt+t` | `page==tasks` | `hub tab` | `tab` (`string`, enum `["overview","lanes","panes","artifacts","thread"]`) |
| `task.hub_toggle_split` | `task` / `hub_toggle_split` | `normal` | `g H` | `page==tasks` | `toggle hub` | *(none)* |

### 3.1 Static Clash Proof (Verified Against `TestNoBindingClashes` & `TestPageSwitchBindingHygiene`)

- `m` is previously bound ONLY to `feed.pick_profile` with `When: "page==feed && focusedKind==turn"` -> **0 clashes** on `page==tasks` across all 14 kinds.
- `W` is previously bound ONLY to `pane.switch_workspace` with `When: "page==agents"` -> **0 clashes** on `page==tasks` across all 14 kinds.
- `alt+v`, `alt+t`, and `g H` are unused globally -> **0 clashes** anywhere.
- `[` and `]` are untouched; zero `\`-prefixed bindings exist.

### 3.2 Atomic Backend Semantics for `task.send_prompt` (`internal/dispatch/handlers.go`)

```
task.send_prompt(id, text, paneId?, harness?, spawnNew?)
```

1. **Input Validation (Strict Boundary):**
   - Look up `taskRec` via `d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})`. If missing, return `ErrNotFound`.
   - Trim `text`: if `strings.TrimSpace(text) == ""`, return `errors.New("prompt text is required")` (never send empty/fabricated filler).
2. **Target Resolution:**
   - Compute `treeIDs` = set of all task IDs in `d.store.TaskTree(ctx, id)` (parent + all descendant subtasks).
   - **Branch 1 — Explicit `paneId` provided and `!spawnNew`:**
     - If `d.mux != nil`:
       - Verify `pInfo, ok := d.mux.Get(paneId)` and `pInfo.Alive`. If not found or not alive, return `fmt.Errorf("pane %q is not running", paneId)`.
       - Call `d.mux.SendLine(paneId, text, true)`. Return error if write fails.
     - Else (headless CLI/test without mux):
       - Verify pane record exists via `d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneId})`. If missing, return `fmt.Errorf("pane %q not found", paneId)`.
     - Resolve `harness` from `pInfo.Harness` / `paneRec.StringProp("harness")` / `taskRec.StringProp("harness")` / `d.store.DefaultHarness(ctx)`.
     - Persist a `turn` record (`role: "user"`, `status: "working"`, `harness`, `prompt: text`, `paneId: paneId`, `taskId: id`, `unread: false`), relate `turn -[about]-> task` if not already auto-related, promote task `status` from `"todo"` -> `"in_progress"`, and return `Result{ActionID: actionID, Message: fmt.Sprintf("Sent prompt to %s for %s", paneTitle, taskRec.Title()), Data: map[string]any{"taskId": id, "paneId": paneId, "turnId": turnRec.ID, "spawned": false}, UIEffect: ""}`.
   - **Branch 2 — No explicit `paneId` and `!spawnNew`:**
     - If `d.mux != nil`: search `d.mux.List()` for alive panes where `treeIDs[p.TaskID]` is true (preferring direct `p.TaskID == id` first, then most recent `LastOutput`/`StartedAt`).
     - If a live pane is found -> route through **Branch 1** with that `paneId`!
     - Otherwise -> fall through to **Branch 3**.
   - **Branch 3 — Spawn New Agent Pane Anchored to Task (`spawnNew == true` OR no live pane attached):**
     - Resolve `harness` = non-empty of `args["harness"]`, `taskRec.StringProp("harness")`, `d.store.DefaultHarness(ctx)`.
     - Call `d.Execute(ctx, "pane.spawn", {"harness": harness, "title": fmt.Sprintf("%s · %s", taskRec.Title(), harness), "cwd": taskRec.StringProp("cwd"), "taskId": id, "prompt": text})`.
       *(Note: `pane.spawn` already launches the PTY, persists the `pane` record with `taskId`, creates `pane -[works_on]-> task`, and creates the initial `turn` record with `taskId` + `paneId` + `prompt`!)*
     - Promote task `status` from `"todo"` -> `"in_progress"`.
     - Return `Result{ActionID: actionID, Message: fmt.Sprintf("Spawned %s pane and sent prompt for %s", harness, taskRec.Title()), Data: map[string]any{"taskId": id, "paneId": spawnedPaneID, "spawned": true}, UIEffect: ""}` (keeping the TUI anchored on `[4] Tasks` Hub!).
3. **Headless Fallbacks for `task.hub_*` Actions:**
   - `task.hub_compose`, `task.hub_pick_target`, `task.hub_cycle_view`, `task.hub_cycle_tab`, `task.hub_toggle_split` return `Result{ActionID: actionID, Message: ..., UIEffect: actionID, Meta: args}` in `dispatchBuiltin` (matching `pane.pick_layout` and `pane.pick`) so headless CLI/MCP calls succeed cleanly and interactive TUI handles them via `App.handleUIAction`.

---

## 4. Tasks Hub Layout, Matomeru Components & Interaction Model (`Stream C`)

### 4.1 Screen Geometry & Responsive Breakpoints (`internal/app/pages_tasks_hub.go`)

`drawTasksPage(r render.Rect, pal render.Palette)` is the **single renderer** for `[4] Tasks`:

```
┌─ Row r.Y (Top Work View Strip, full width) ──────────────────────────────────────────────────────────┐
│ Tasks  [All (10)]  Active (6)  Needs You (2)  Done (2)  · alt+v view · m message · g H hub          │
├─ Left Pane: Tasks Outliner (42%, min 36) ──────┬─ Right Pane: Central Task Hub (58%, r.W >= 88) ─────┤
│ ▌◆ Ship Mabuchii v1 Multiplexer  p0  ▸1 ⟳1 ▤3 💬2│ ◆ Ship Mabuchii v1 Multiplexer  [in_progress] [p0]    │
│    ▪▪▪▫▫  (Matomeru lane strip when enabled)   │   1/3 subtasks · 1 lane · 1 pane · 3 arts · 2 msgs  │
│   ✓ Wire Mode-2026 renderer         p0   done  │ [Overview]  Lanes(1)  Panes(1)  Artifacts(3)  Thd(2)│
│   ● Verify 4 agent harnesses        p0  in_pr  │ ─────────────────────────────────────────────────── │
│                                                │ ∥ LANES & RUNS (1)                                  │
│                                                │   ▪▪▪▫▫  7-Step TDD · S3 Hill-Climb · wt/branch     │
│                                                │ ▸ AGENT PANES (1)                                   │
│                                                │   ▸ zsh · workspace  [running]  last line preview…  │
│                                                │ ▤ ARTIFACTS & QUESTIONS (3)                         │
│                                                │   ? Open Q · ▤ spec.md · ⎇ PR #142                  │
│                                                │ 💬 AGENT THREAD (2)                                 │
│                                                │   [You] Wire framebuffer…                           │
│                                                │   [Agent · claude] Step 1..4 benchmark 0.03ms       │
│                                                │ ┌─ NORMAL · m compose · W target ─────────────────┐ │
│                                                │ │ > Type prompt to send to agent…                 │ │
│                                                │ │ Target: [▸ zsh · workspace]  enter send         │ │
│                                                │ └─────────────────────────────────────────────────┘ │
└────────────────────────────────────────────────┴─────────────────────────────────────────────────────┘
```

- **Split Threshold:** `a.taskHubSplitActive()` returns `a.settingBool("ui.tasks_hub_split", true) && sw >= 88` (where `sw` is `mainRect.W`, i.e., `r.W >= 88`).
  - When `true`: `leftW = max(36, (r.W*42)/100)`, `rightW = r.W - leftW`.
  - When `false` (`ui.tasks_hub_split == false` OR `r.W < 88`): renders only the full-width Left Outliner (`leftW = r.W`, `rightW = 0`) and forces `a.ui.taskHubFocus = false` during draw/navigation so focus is never stranded in a hidden pane.
- **Unmistakable Exclusive Focus Indicator:**
  - When `!a.ui.tasksDrawerFocus && !a.ui.taskHubFocus`: left outliner selected task row draws `▌` in `pal.Focus` on `pal.FocusBg`; right Hub pane draws passive `pal.Border` divider and dim section headers.
  - When `!a.ui.tasksDrawerFocus && a.ui.taskHubFocus && !a.ui.taskHubComposing`: vertical divider draws `▌` in `pal.Focus`; highlighted Hub row draws `▌` in `pal.Focus` on `pal.FocusBg`; left selected task row renders in subtle `pal.SurfaceHi` ("active anchor" without stealing the exclusive `pal.Focus` highlight!).
  - When `a.ui.taskHubComposing && a.ui.majorMode == "insert"`: docked prompt composer border & `INSERT · FOCUSED` badge use `pal.Focus`, and terminal cursor is placed at the exact Readline cursor position inside the composer.

### 4.1a Layout setting: lanes list and drawer (`ui.tasks_layout`, default `lanes`)

`ui.tasks_layout` chooses the layout of `[4] Tasks`. `split` is the page described in 4.1 and in the rest of this section, unchanged. `lanes` is the default. Design: `docs/designs/tasks-lanes-drawer-design.html`.

- **List:** the list has the whole page. Every task is one line, focused or not; titles are cut with `…`, and a row wraps only while its title is being edited. Columns have the same edges on every row and a header row: `TASK` (fold mark, status glyph, title), `PROJECT`, `SUBTASKS` (one segment per direct subtask: done, in progress, review, blocked, then todo as a thin line; `+N` for those that do not fit), `DONE` (`3/16`, green when all are done). Below 92 columns `SUBTASKS` goes, below 64 `PROJECT`, below 36 `DONE`. Indent is two cells per level, and one blank line follows an expanded top-level branch. No lane strip, command strip, priority or tags under or in a row.
- **Project:** the left edge of each row has the colour of its project (`Snapshot.ProjectMark`). The name shows on top-level rows and on subtasks in another project than their parent; a top-level task without a project has a solid `NO PROJECT` badge.
- **Drawer:** the hub is a drawer over the right part of the list (`100 - ui.tasks_drawer_width_pct` percent, `-`/`+` resize). It starts closed and its state is kept for the session. The list under it does not move. Its head is the title on one line, status and priority chips and the project (with `(from its parent)` when inherited), then the whole body; the tabs, lists, pagers, Panes filter and composer are the hub of 4.5 and 4.6. A body longer than the room scrolls: `j`/`k` in the drawer scroll it before they reach the rows of the open tab.
- **Keys:** `enter` on a task opens the drawer and focuses it (`i` and `A` edit; `enter` while editing is unchanged). `l`, right and `ctrl+w l` do the same. `esc` in the drawer closes it; `ctrl+w h` goes back to the list and leaves it open, and then the drawer shows the task under the cursor. `esc` in the list closes an open drawer. `g H` opens and closes it.
- **Dots** of the focused task are a row under the list while the drawer is closed, and in the drawer while it is open. The Active Panes dock is the same in both layouts.

### 4.2 Work View Filter Strip (Left Outliner — Matomeru `alt+v`)

`taskHubVisibleTasks()` filters `a.ui.cache.tasks` (preserving hierarchical parent-child tree order from `orderTaskTree`):

| View ID | Tab Label | Filter Predicate |
|---|---|---|
| `"all"` *(default)* | `All` | Every non-archived task in `a.ui.cache.tasks` (exact 1:1 match with existing `a.ui.cache.tasks`!). |
| `"active"` | `Active` | Tasks with `status == "in_progress"`; `done` tasks for `ui.tasks_active_done_minutes` (default 30, 0 = none) after the later of their `completedAt` and the moment focus last left them; and the focused task for as long as it keeps focus, whatever its status. `todo`, `blocked` and `review` are not shown. `ui.tasks_active_in_progress_only=false` restores `status != "done"`. |
| `"needs_you"` | `Needs You` | Tasks that have: `status == "blocked"` OR `status == "review"` OR at least 1 open `question` linked to the task/subtasks/panes OR at least 1 live pane with `Status == "needs_input"` OR at least 1 unread `turn` linked to the task/subtasks. |
| `"done"` | `Done` | Tasks with `status == "done"`. |

- Tab counts `(N)` are always computed live from `a.ui.cache.tasks` and shown next to each tab label.
- Cycling or switching views (`alt+v` or `task.hub_cycle_view`) clamps `a.ui.taskIdx` and resets `a.ui.taskHubIdx = 0`.

### 4.3 Matomeru-Style Per-Task Lane Strip (`ui.tasks_lane_strip`, default `true`)

For any task that has linked `lane` or `run` records (directly on `taskId` or via `tracks` relation):
- Renders a compact second line indented directly beneath the task title:
  - Each root lane/run starts with root glyph `▪` colored by its overall status (`done`/`merged`/`passed` -> `pal.Emerald`, `running`/`working`/`active`/`waiting` -> `pal.Amber`, `review`/`gate_api` -> `pal.Cyan`, `failed`/`blocked`/`cancelled` -> `pal.Rose`, `planned`/`queued`/`pending` -> `pal.Muted`).
  - Followed immediately by 1 cell (`▪` for non-pending, `▫` for pending) per child lane or per pipeline step in `stepLogs[]`, colored by that child/step status.
  - Separated by two spaces (`"  "`) when a task has multiple lanes/runs, followed by a muted compact label (e.g. `S3 Hill-Climb · 2/7` or active branch name).
- `computeVariableScrollWindow` accounts for height `2` (or `3` with top-level spacer) whenever a task row renders a lane strip so scrolling NEVER clips or drifts!

### 4.4 Hub Subtree Data Aggregation (Zero Orphans, Zero Per-Frame DB Queries)

Given the focused task `tk`, `buildTaskHubSnapshot(tk)` computes `subtreeIDs` (the task `tk.ID` plus all recursive descendant task IDs in `a.ui.cache.tasks`) and collects strictly from `a.ui.cache` + `a.mux.List()`:

1. **Lanes & Runs (`Lanes []taskLaneEntry`):**
   - Every `lane` record in `a.ui.cache.lanes` whose `taskId` is in `subtreeIDs` (nesting child lanes via `parentId`).
   - Every `run` record in `a.ui.cache.runs` whose `taskId` is in `subtreeIDs`, enriched with:
     - Parsed `stepLogs` (`pipeline.ParseStepLogs(run)`), active step name, active stage `paneId` (from the running/latest step log), and matching `worktree` record from `a.ui.cache.worktrees` (matching `runId == run.ID` or `taskId == run.StringProp("taskId")`) for branch/path display.
2. **Agent Panes (`Panes []taskPaneEntry`):**
   - Every live pane from `a.mux.List()` where `subtreeIDs[p.TaskID]` OR `p.ID` is referenced by one of the task's lanes/runs.
   - Deduplicated merge with any historical persisted `pane` records (via `paneToRecord` for live panes) so exited panes linked to the task remain visible with `[exited]` status.
   - For each live pane, attaches up to 4 recent non-empty lines from `a.mux.RecentLines(p.ID, 4)` (pure in-memory VT100 read, zero I/O).
3. **Artifacts & Questions (`Artifacts []domain.Record`):**
   - Collects all `question`, `document`, `pr`, `snippet`, `link`, `video` records from `a.ui.cache` whose `taskId` is in `subtreeIDs` OR whose `paneId` belongs to one of `Panes` OR whose `runId` belongs to one of `Lanes`. Deduplicated by `rec.Ref()`.
4. **Back-and-Forth Agent Thread (`Thread []domain.Record`):**
   - Collects all `turn` records from `a.ui.cache.turns` whose `taskId` is in `subtreeIDs` OR whose `paneId` belongs to one of `Panes`, ordered chronologically (oldest first, newest at bottom near the docked prompt composer — matching a real chat/thread UX!).
   - Also includes answered/open `question` records for this task in the Thread tab summary or clearly cross-linked so nothing in the agent back-and-forth is missed.

### 4.5 Hub Tabs & Record-First Minor Mode Projection

The Right Hub Pane supports 5 tabs (`taskHubTab`):

| Tab ID | Label | Rows Projected into Navigable List (`taskHubRows`) |
|---|---|---|
| `"overview"` *(default)* | `Overview` | Compact sections: up to 3 `LANES & RUNS`, up to 3 `AGENT PANES` (with 1-line live tail), up to 4 `ARTIFACTS & QUESTIONS`, and the latest 4 `AGENT THREAD` turns. |
| `"lanes"` | `Lanes` | All `Lanes` & `Runs` with full step-by-step stage breakdown, worktree branch/path, and linked pane badge. |
| `"panes"` | `Panes` | All `Panes` with live multi-line VT100 preview (4 lines), harness/model, cwd, and status badge. |
| `"artifacts"` | `Artifacts` | All `Artifacts & Questions` with noun icon, kind, title, status, and path/URL/preview. |
| `"thread"` | `Thread` | Complete chronological `Thread` turns with `[You]` prompt, `[Agent]` response preview (full text when expanded with `enter`/`space`), status badge, unread dot `●`, and linked pane label. |

- **Automatic Minor-Mode & Inspector Integration:**
  - When `a.ui.taskHubFocus == true` and the active tab has `len(rows) > 0`: `focusedRecord()` returns `rows[clampIdx(a.ui.taskHubIdx, len(rows))].record`!
  - Therefore, moving `j`/`k` inside the Hub pane immediately switches active Emacs minor modes (`minor.pane`, `minor.turn`, `minor.document`, `minor.pr`, `minor.snippet`, `minor.link`, `minor.question`, `minor.lane`) and updates the Inspector Top Actions + Properties automatically!
  - Pressing `enter` on a Hub row (`activateTaskHubRow()`):
    - `pane` -> if live, attaches live PTY (`pane.attach`, focusing that pane on `[3] Agents`); if exited, opens pane Show page (`openRecordShow`).
    - `run` -> if active stage has a live pane, jumps to it (`pipeline.open_pane`); else opens Run Show page (`openRecordShow`).
    - `lane` -> if `paneId` points to a live pane, jumps/attaches to it; else opens Lane Show page (`openRecordShow`).
    - `question` -> opens `[8] Questions` focused on that question group (`openQuestionsPageFor`).
    - `turn` -> toggles inline expanded view (`a.ui.feedExpanded[rec.ID] = !a.ui.feedExpanded[rec.ID]`) to read the full back-and-forth output right inside the Hub!
    - Any other artifact (`document`, `pr`, `snippet`, `link`, `video`) -> opens its Record Show page (`openRecordShow`).

#### Hub style (`ui.tasks_hub_style`)

The setting chooses how the one hub renderer draws: `modern` (default) or `classic` (the look described in the rest of this section). In `modern`:

- The open tab has a heavy underline. `g h` and `o`, `l`, `p`, `a` or `t` opens a tab directly, and `alt+t` still goes to the next one.
- The titles, statuses and details of a list each start in one column.
- Overview starts with `NEEDS YOU`: open questions, blocked, failed or review lanes and runs, panes that need input, and unread turns. They are not listed again below it.
- An artifact takes two lines, and a turn is a short preview. `space` shows all of it (in `classic` too), and `enter` still opens an artifact.
- The composer is one line until it has the focus or a draft. The line above it shows the keys for the focused row, read from the bindings.

### 4.6 Docked Task Hub Prompt Composer & Back-and-Forth Agent Communication

- **Always visible at the bottom of the Right Hub Pane** (3–6 rows tall depending on wrapped input lines, auto-growing up to 4 text lines).
- **Target Resolution Rule (`taskHubResolvedTarget(taskID)`):**
  1. If `a.ui.taskHubTargetByTask[taskID] == "__new__"`: displays `New <harness> pane` (`spawnNew = true`).
  2. Else if `a.ui.taskHubTargetByTask[taskID]` names a still-live pane ID in `a.mux`: displays `▸ <pane.Title>` (sends directly to that pane).
  3. Else if any live pane is linked to `taskID` (or its subtasks): auto-selects the most recent live pane and displays `▸ <pane.Title> (auto)`.
  4. Else: displays `New <harness> pane (auto)` (spawns a new live pane linked to the task on submit).
- **Keyboard Flow:**
  - `m` (from either Left Outliner OR Right Hub Pane on `[4] Tasks`): calls `startTaskHubCompose()`:
    - Ensures a task is selected (no-op with status message if task list is empty).
    - Restores `a.ui.taskHubDrafts[task.ID]` into `a.ui.taskHubBuf`.
    - Sets `a.ui.taskHubComposing = true`, `a.ui.majorMode = "insert"`, and if split is active sets `a.ui.taskHubFocus = true`.
  - Inside Composer `INSERT` mode (`handleTaskHubComposeKey`):
    - Full GNU Readline editing via existing `ui.readline` (`ctrl+a/e/w/u/k/b/f`, `alt+b/f`, `ctrl+_`, `backspace`, `delete`, `ctrl+p`/`ctrl+n` history).
    - `alt+enter` / `shift+enter` / `ctrl+j` (or `enter` while `a.ui.pasting == true`): inserts `\n` without submitting.
    - `enter` (when `!a.ui.pasting`) OR `ctrl+s`: calls `submitTaskHubPrompt()`:
      - If trimmed text is empty: sets status `"Type a prompt before sending (esc to cancel)"` (error=false) and stays safely without dispatching.
      - Otherwise: invokes `a.dispatcher.Execute(ctx, "task.send_prompt", args)` with `id`, `text`, optional `paneId`, and `spawnNew`.
      - On success: appends prompt to `taskHubHistory`, clears `taskHubBuf` and `taskHubDrafts[task.ID]`, exits INSERT mode (`taskHubComposing = false`, `majorMode = "normal"`), switches `taskHubTab` to `"thread"` (if not already `"overview"` or `"thread"`), refreshes cache immediately so the newly sent prompt appears in the Thread on the very next frame, and shows green confirmation in bottom status bar!
      - On error (e.g., target pane exited mid-compose): keeps the user's text intact in `taskHubBuf` (NEVER loses typed text!), sets `statusIsErr = true` with the error message, and exits INSERT mode cleanly so the user can press `W` to pick another target or `m` to retry.
    - `esc`: saves `a.ui.taskHubBuf.String()` into `a.ui.taskHubDrafts[task.ID]`, sets `a.ui.taskHubComposing = false`, `a.ui.majorMode = "normal"`, and clamps buffer cursor (`ClampNormal()`).
  - `W` (`task.hub_pick_target` on `page==tasks`): opens `openTaskHubTargetPicker()` with:
    - Live panes linked to this task (badged `TASK` + live status)
    - `New <harness> pane (spawn fresh session)` (`id: "__new__"`)
    - Other live panes in the workspace (badged live status + their current task)

---

## 5. All UI States (`empty`, `loading`, `populated`, `error`, `esc`)

| State | Left Tasks Outliner | Right Central Task Hub (All 5 Tabs) | Docked Prompt Composer & Pickers |
|---|---|---|---|
| **`empty`** | **1) Zero tasks in DB:** displays `"No tasks yet. Press o or n to create your first task."` in `pal.Muted` italic; `Facts.Empty == true`, `AtTop == true`, `AtBottom == true`; `j`/`k`/`l`/`m`/`enter` never panic.<br>**2) Active Work View (`Active` / `Needs You` / `Done`) or `/` search matches 0 tasks:** displays `"No tasks in <View> view — press alt+v to switch view or esc to clear filter."` | **1) No task selected:** renders muted empty state `"Select or create a task to inspect its lanes, panes, artifacts, and agent thread."`<br>**2) Task exists with 0 lanes / 0 panes / 0 artifacts / 0 turns:** each empty section / tab renders an explicit actionable empty hint (e.g., `"No lanes or runs yet — press p to run a pipeline"`, `"No panes attached — press a to dispatch or m to prompt"`, `"No artifacts captured yet"`, `"No agent messages yet — press m to start a conversation"`). `focusedRecord()` falls back cleanly to the selected `task` record; `j`/`k`/`enter` never panic. | Target pill displays `New <harness> pane (auto)`. Pressing `enter`/`ctrl+s` with empty/whitespace buffer does NOT send an empty turn and displays `"Type a prompt before sending (esc to cancel)"`. |
| **`loading`** | On initial frame or store epoch bump (`refreshCacheIfNeeded()`), `tasks`, `lanes`, `runs`, `worktrees`, `turns`, `documents`, `prs`, `snippets`, `links`, `videos`, and `questions` hydrate synchronously from SQLite into `dataCache` once per epoch (`epoch` equality check prevents repeat queries). | Right Hub snapshot builds purely in memory from `dataCache` + `a.mux.List()` + `a.mux.RecentLines()` on frame 0 — zero flicker, zero blocking I/O. Freshly spawned panes before first PTY output display `[running]` badge and `"(awaiting agent output…)"` placeholder. | Opening composer (`m`) synchronously restores any per-task draft from `taskHubDrafts[task.ID]` and positions Readline cursor at end of draft on frame 0. |
| **`populated`** | Renders Work View strip with live counts, hierarchical indented task tree, status glyphs, priority, tags, inline hub counters (`▸N`, `⟳N`, `▤N`, `💬N`, `?N`), and Matomeru lane progress strip (`▪▪▪▫▫`) when `ui.tasks_lane_strip=true`. Full outliner editing (`i`/`A`/`enter`/`o`/`O`/`tab`/`backtab`/`>`/`<`/`c`/`s`/`S`/`P`/`a`/`p`/`d`/`e`/`#`) preserved identically. | Renders Hero Task Header, 5 Hub Tabs (`Overview`, `Lanes`, `Panes`, `Artifacts`, `Thread`), scrollable navigable items with `▌` focus bar, live VT100 preview snippets on Panes, stage progress chips on Lanes/Runs, clickable Artifacts/Questions, and chronological `[You]`/`[Agent]` Thread turns. Moving `j`/`k` activates each row's real Emacs minor mode & Inspector live. | Renders auto-growing 1–4 line prompt box, `NORMAL` / `INSERT · FOCUSED` badge, live target pane pill, draft char count, Readline editing, `ctrl+p`/`ctrl+n` history, bracketed paste safety, and immediate Thread + Pane update on `enter`/`ctrl+s`. |
| **`error`** | Failed task mutations (e.g., store error, missing task) surface in bottom status bar with `statusIsErr = true` (`pal.Rose`) without crashing or corrupting `taskIdx`. | Missing/deleted record ref on `enter` or `g o` degrades safely with `statusIsErr = true`. Exited/stopped pane attached to a task shows `[exited]` badge in `pal.Muted`/`pal.Rose` instead of crashing `Snapshot`/`RecentLines`. | `task.send_prompt` with blank text returns `"prompt text is required"`. Sending to a dead/missing explicit `paneId` returns `"pane %q is not running"` / `"pane %q not found"`, displays `statusIsErr = true`, and **preserves the user's draft text** in `taskHubBuf` so zero work is lost. |
| **`esc`** | **1) In inline task title edit (`taskEditing == true`):** commits title verbatim (never deletes blank task) and exits to Normal mode.<br>**2) In `/` search filter:** clears filter and exits search mode.<br>**3) With pending Vim count / chord / `ctrl+w` prefix:** cancels prefix only.<br>**4) With active `/` filter (Normal mode):** clears active filter. | **1) In Hub Normal mode with pending count/chord:** cancels prefix and stays in Hub.<br>**2) In Hub Normal mode with no prefix and no search filter:** returns focus cleanly from Right Hub Pane back to Left Tasks Outliner (`taskHubFocus = false`). | **1) In Composer `INSERT` mode (`taskHubComposing == true`):** saves unsent text into `taskHubDrafts[task.ID]`, sets `taskHubComposing = false` and `majorMode = "normal"`, clamps cursor, keeps Hub open.<br>**2) In `W` Target Pane Picker (`overlayPicker`):** 1st `esc` exits picker filter `INSERT -> NORMAL`; 2nd `esc` closes picker without changing target.<br>**3) Modal/Insert Isolation:** `[` and `]` inside Composer `INSERT` mode insert literal `[` / `]` characters and NEVER switch workspace pages. |

---

## 6. End-to-End Wiring Map

```mermaid
flowchart LR
    subgraph DATA["Data & Catalog Layer"]
        SEED["store/seed.go\n(lane noun, minor.lane,\nui.tasks_hub_split,\nui.tasks_lane_strip)"]
        CAT["catalog/builtins.go\n(task.send_prompt,\ntask.hub_compose/pick_target/\ncycle_view/cycle_tab/toggle_split)"]
    end

    subgraph EXEC["Unified Execution Layer"]
        DISP["dispatch/handlers.go\n(task.send_prompt ->\npane.send | pane.spawn +\nturn record + task status)"]
        CLI["cli / mcp\n(5-surface auto-projection)"]
    end

    subgraph UI["Zero-Lag TUI Layer (internal/app)"]
        STATE["state.go\n(dataCache: lanes, worktrees;\nuiState: taskView, taskHubFocus,\ntaskHubTab, taskHubIdx,\ntaskHubComposing, taskHubBuf)"]
        MOT["motions.go\n(motionTarget, moveColumn,\ninputBuffer, afterInput,\napplyReadline)"]
        APP["app.go\n(handleKey, handleNormalKey,\nhandleUIAction, ctrl+w, tab, enter)"]
        HUB["pages_tasks_hub.go\n(single drawTasksPage renderer,\nlane strip, 5 hub tabs,\ndocked composer, target picker)"]
    end

    SEED --> STATE
    CAT --> DISP
    CAT --> CLI
    DISP --> CLI
    STATE --> HUB
    MOT --> HUB
    APP --> HUB
    HUB -->|"task.send_prompt\nvia Dispatcher"| DISP
    HUB -->|"live PTY preview\n(in-memory RecentLines)"| MUX["mux.Backend"]
    DISP -->|"SendLine / Spawn"| MUX
```

| Layer | File | Exact Symbols & Responsibilities |
|---|---|---|
| Schema & Settings | `internal/store/seed.go` | Adds `lane` noun to `defaultNouns()`, `minor.lane` to `defaultMinorModes()`, `ui.tasks_hub_split` (`true`) & `ui.tasks_lane_strip` (`true`) to `defaultSettings()`. |
| Action Catalog | `internal/catalog/builtins.go` | Declares `task.send_prompt`, `task.hub_compose` (`m`), `task.hub_pick_target` (`W`), `task.hub_cycle_view` (`alt+v`), `task.hub_cycle_tab` (`alt+t`), `task.hub_toggle_split` (`g H`). |
| Backend Dispatch | `internal/dispatch/handlers.go` | Executes `task.send_prompt` (live pane write, subtree live pane auto-pick, or task-anchored `pane.spawn` with empty `UIEffect`) + `UIEffect` handlers for `task.hub_*`. |
| UI State & Cache | `internal/app/state.go` | Loads `lanes` & `worktrees` into `dataCache`; adds private hub fields to `uiState`; updates `taskFocusActive()` and `focusedRecord()` for `pageTasks`. |
| Motions & Readline | `internal/app/motions.go` | Routes `j`/`k`/`G`/`gg`/`ctrl+d`/`ctrl+u` to Left Outliner or Right Hub Pane; routes `h`/`l` across Left <-> Right split; wires `taskHubBuf` to GNU Readline & draft sync. |
| Event Loop & Actions | `internal/app/app.go` | Routes Composer `INSERT` keys, Hub `esc`/`tab`/`backtab`/`enter`/`ctrl+w`, and `handleUIAction` cases for all 5 `task.hub_*` actions. |
| Tasks Hub Renderer | `internal/app/pages_tasks_hub.go` | Single `drawTasksPage` renderer: Work View Strip, Outliner with Matomeru Lane Strips, Split Task Hub (Header + 5 Tabs + Scrollable Body), Docked Prompt Composer, Target Picker. |
| Cleanup | `internal/app/pages_agents_tasks.go` | Removes superseded `drawTasksPage` (single renderer per surface; keeps `drawAgentsPage` untouched). |

---

## 7. Observable Acceptance Criteria

Every criterion below is deterministic and directly tested by Step 2 locked contract tests (`lockedFiles[]`) and the existing regression suite:

1. **AC-1 (5-Surface Catalog Parity, Typed Ref Params & Zero Binding Clashes):**
   - `catalog.NewDefault()` exposes `task.send_prompt`, `task.hub_compose`, `task.hub_pick_target`, `task.hub_cycle_view`, `task.hub_cycle_tab`, and `task.hub_toggle_split` across CLI (`FindByNounVerb`), MCP (`mcp.NewServer.Tools()`), and Keymap (`keymap.NewResolver`).
   - `TestSurfaceParity`, `TestNoBindingClashes`, `TestPageSwitchBindingHygiene`, `TestReferenceParamsDeclareTheirTarget`, and `TestNoRawSyntaxPromptsInApp` all PASS.
2. **AC-2 (`lane` Noun Schema & Opt-Out Settings Seeded):**
   - `store.SeedDefaults` seeds the `lane` noun (`LabelProp == "title"`, `MinorMode == "minor.lane"`), `minor.lane` mode, and settings `ui.tasks_hub_split` (`true`) and `ui.tasks_lane_strip` (`true`) as first-class inspectable records.
3. **AC-3 (`task.send_prompt` Atomic Dispatch — Existing Pane, Auto-Pick, Spawn & Validation):**
   - Calling `Dispatcher.Execute(ctx, "task.send_prompt", {"id": taskID, "text": ""})` fails with an error and creates 0 turns.
   - Calling with a non-existent task ID fails with `ErrNotFound`.
   - Calling with an explicit live `paneId` writes the prompt to that live pane, creates a linked `turn` record (`taskId == taskID`, `paneId == paneId`, `prompt == text`), promotes task `todo` -> `in_progress`, and returns empty `UIEffect`.
   - Calling without `paneId` when a live pane is attached to the task (or its subtask) automatically routes to that live pane without spawning a duplicate.
   - Calling with no live pane attached (or `spawnNew: true`) spawns a new pane anchored to `taskId`, links `works_on`, creates the `turn` record, and returns empty `UIEffect`.
   - Calling with an explicit dead/unknown `paneId` returns a descriptive error and creates 0 turns.
4. **AC-4 (Split Tasks Hub Renders All 4 Dimensions on `[4] Tasks`):**
   - At `140×42`, navigating to `[4] Tasks` (`g 4`) with a task linked to a `lane` or `run` (with `stepLogs`), a `pane`, an artifact (`document`/`pr`/`question`), and a `turn` renders:
     - Top Work View Strip (`All`, `Active`, `Needs You`, `Done`),
     - Left Tasks Outliner with Matomeru lane progress strip (`▪`) beneath the task,
     - Right Task Hub showing the Hero Task Header, Hub Tab Strip (`Overview`, `Lanes`, `Panes`, `Artifacts`, `Thread`), Lane/Run info, Pane info, Artifact info, Thread message, and Docked Prompt Composer.
5. **AC-5 (Work View Filtering — `alt+v` & `task.hub_cycle_view`):**
   - Pressing `alt+v` cycles `All` -> `Active` -> `Needs You` -> `Done` -> `All`, visibly updating the filtered task rows (e.g., `Done` shows only completed tasks; `Needs You` surfaces blocked/review tasks or tasks with open questions / unread turns; `Active` shows in-progress tasks, tasks done in the last 30 minutes and the focused task).
6. **AC-6 (Left Outliner <-> Right Hub Focus, Tab Cycling & Minor-Mode Projection):**
   - Pressing `l` (or `ctrl+w l`) from Left Outliner moves focus into Right Hub Pane; pressing `h` (or `ctrl+w h` or `esc`) returns focus to Left Outliner.
   - Inside Right Hub Pane, `tab` / `backtab` and `alt+t` cycle `Overview` <-> `Lanes` <-> `Panes` <-> `Artifacts` <-> `Thread`.
   - Focusing a `pane`, `document`/`pr`/`question`, or `turn` row inside the Hub projects that real record into the Inspector and activates its corresponding Emacs minor mode (`minor.pane`, `minor.document`, `minor.pr`, `minor.question`, `minor.turn`).
7. **AC-7 (Docked Prompt Composer — Back-and-Forth Communication & Draft Preservation):**
   - Pressing `m` on `[4] Tasks` enters Composer `INSERT` mode (`INSERT · FOCUSED` rendered on screen).
   - Typing text with Readline edits (`ctrl+a`, `ctrl+e`, `ctrl+w`), pressing `alt+enter` inserts newline without sending, and pressing `enter` sends the prompt via `task.send_prompt`:
     - Appends a new `turn` record linked to the task (and pane),
     - Immediately renders the sent message inside the Hub's Thread,
     - Keeps the user on `[4] Tasks` (does NOT jump away to `[3] Agents`!),
     - Returns cleanly to `NORMAL` mode and clears the draft.
   - Pressing `m`, typing text, and pressing `esc` exits `INSERT` mode WITHOUT sending and preserves the draft when pressing `m` again; switching to a different task and back restores each task's own draft independently.
   - Pressing `[` or `]` inside Composer `INSERT` mode inserts literal `[` / `]` characters and NEVER switches pages.
8. **AC-8 (Target Pane Switcher — `W` / `task.hub_pick_target`):**
   - Pressing `W` on `[4] Tasks` opens the fuzzy Target Pane picker listing live panes linked to the task + `"New ... pane"`; selecting a pane updates the composer's Target pill and routes the next `m` prompt to that exact pane; pressing `esc` twice cancels without changing target.
9. **AC-9 (Opt-Out Settings & Narrow-Terminal Fallback):**
   - Setting `ui.tasks_hub_split` to `false` (or toggling via `g H`) collapses `[4] Tasks` to the full-width Outliner inside the single `drawTasksPage` renderer; toggling again restores the split Hub.
   - Setting `ui.tasks_lane_strip` to `false` hides the second-line lane progress strip while keeping the outliner & hub functional.
   - Resizing terminal below 88 columns (`SetSize(80, 30)`) gracefully degrades to single-pane outliner with zero panics, zero clipping crashes, and safe focus fallback.
10. **AC-10 (All 5 UI States Verified):**
    - `empty` (0 tasks, 0 matches in view, task with 0 lanes/panes/artifacts/turns), `loading` (frame 0 hydration), `populated` (full demo/fixture data), `error` (empty prompt, dead pane preserving draft), and `esc` (composer exit, picker cancel, hub-to-outliner return, search clear) all behave exactly as specified in Section 5 with zero panics.
11. **AC-11 (Zero Regressions on Existing Outliner & App Suite):**
    - All existing outliner tests (`o`/`O`/`enter`/`backspace` merge, `tab`/`backtab`, `>`/`<`, `i`/`A`, `S`/`P`/`d`/`u`) and `TestAppAllSevenPagesOverlaysAndZeroLagPerf` pass 100% unchanged.
12. **AC-12 (Strict Encapsulation & Full Race-Free Test Suite):**
    - `go vet ./...` passes with 0 warnings.
    - `go test -race -count=1 ./...` passes 100%, including `TestStrictEncapsulationBoundaries` with **0** violations across all packages.

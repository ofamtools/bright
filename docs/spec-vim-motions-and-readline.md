# Specification: Data-Driven Vim Motions, Counted Motions (`3j`/`4G`) & Readline Bindings

- **Task:** `task-93c18844` — Data-driven Vim motions, counted motions (`3j`/`4G`) & Readline bindings
- **Subtasks:**
  - `task-07b0e253` — Register `ui.motion` and `ui.readline` verbs with data-driven binding records
  - `task-e24ec93a` — Add Vim numeric count prefix support (`3j`, `2k`, `4G`) across lists, pickers & grids
  - `task-cb74c1c0` — Verify `TestNoBindingClashes` and `[` / `]` exclusivity across all modes
- **Reference:** `clout-gpt-6/internal/core/zkeys.json`, `clout-gpt-6/motions.go`, `clout-gpt-6/readline.go`
- **Architectural Laws:** Strict encapsulation (`TestStrictEncapsulationBoundaries`), 5-surface catalog parity (`TestSurfaceParity`), single data-driven binding pipeline (zero hardcoded motion/readline key switches), zero hidden properties, `[` / `]` page-switch exclusivity (`TestPageSwitchBindingHygiene`), zero binding clashes (`TestNoBindingClashes`).

---

## 1. Disjoint `ownedGlobs` & Execution Ownership

Each subtask owns a strictly disjoint set of files (`S1 ∩ S2 = ∅`, `S1 ∩ S3 = ∅`, `S2 ∩ S3 = ∅`).
In the 7-step TDD pipeline, **Step 2 (Red TDD Contract)** authors and locks the files in `task-cb74c1c0` (`lockedFiles[]`); **Step 3 (Hill-Climb Impl)** implements `task-07b0e253` and `task-e24ec93a` strictly inside their `ownedGlobs` without editing any locked test file.

| Subtask | Role | `ownedGlobs` (Strictly Disjoint) | Notes |
|---|---|---|---|
| `task-07b0e253` | Catalog verbs, default binding records, keymap loader, store seeding, Readline op executor | `internal/catalog/catalog.go`<br>`internal/catalog/builtins.go`<br>`internal/catalog/bindings.go` *(new)*<br>`internal/keymap/keymap.go`<br>`internal/keymap/key.go`<br>`internal/store/seed.go`<br>`internal/textedit/buffer.go` | Preserve existing local edits in `key.go` (`ctrl+_`, `ctrl+j`, `alt+enter`, `shift+enter`, `paste_start`/`paste_end`) and `buffer.go` (`undoStack`, `Undo()`, `InsertText()`). |
| `task-e24ec93a` | Count prefix engine, 2D grid/list/picker motion engine, mode routing, headless dispatch | `internal/app/motions.go` *(new)*<br>`internal/app/app.go`<br>`internal/app/overlays.go`<br>`internal/app/state.go`<br>`internal/dispatch/handlers.go` | Preserve existing local edits in `state.go` (`composerHistory`, `pasting`, `overlayDrafts`). Do not add exported fields to `App` or `uiState`. |
| `task-cb74c1c0` | Contract tests, clash matrix & `[`/`]` exclusivity verification (`lockedFiles[]` in Step 2) | `internal/archtest/architecture_test.go`<br>`internal/keymap/keymap_test.go`<br>`internal/catalog/catalog_test.go`<br>`internal/textedit/buffer_test.go`<br>`internal/app/motions_test.go` *(new)* | Existing `internal/app/app_test.go` remains untouched and must stay 100% green. |

---

## 2. Data Contracts & Schema Specifications

### 2.1 New Catalog ActionSpecs (`internal/catalog/builtins.go`)

Register two atomic verbs in `BuiltinActions()` so both automatically gain 5-surface parity (Keymap, Command Palette, `?` Help, CLI `bright ui motion` / `bright ui readline`, and MCP `tools/list` + `tools/call`):

1. **`ui.motion`**
   - `ID: "ui.motion"`, `Noun: "ui"`, `Verb: "motion"`, `Tier: "atomic"`, `Mode: "normal"`
   - `DefaultKey: ""` (bound via `DefaultBinding` records, not a single key)
   - `Title: "Move selection"`, `ShortLabel: "move"`
   - `Params`:
     - `unit` (`string`, required, enum: `["item", "column", "first", "last", "start", "end", "half", "screen", "viewport_top", "viewport_mid", "viewport_bottom"]`)
     - `delta` (`int`, default: `1`, values: `-1` or `1`)
     - `count` (`int`, default: `1`, range: `1..999999`)
     - `hasCount` (`bool`, default: `false` — distinguishes explicit `1G`/`4G`/`4gg` from bare `G`/`gg`)

2. **`ui.readline`**
   - `ID: "ui.readline"`, `Noun: "ui"`, `Verb: "readline"`, `Tier: "atomic"`, `Mode: "insert"`
   - `DefaultKey: ""` (bound via `DefaultBinding` records)
   - `Title: "Readline text edit"`, `ShortLabel: "readline"`
   - `Params`:
     - `operation` (`string`, required, enum: `["start", "end", "left", "right", "word-left", "word-right", "backspace", "delete", "kill-word", "kill-next", "kill-start", "kill-end", "yank", "transpose", "undo", "previous", "next"]`)

### 2.2 `DefaultBinding` Type & Registry (`internal/catalog/catalog.go`, `internal/catalog/bindings.go`)

Add pure-data value struct `DefaultBinding` to `internal/catalog/catalog.go`:

```go
type DefaultBinding struct {
	ID       string         `json:"id"`
	Key      string         `json:"key"`
	Mode     string         `json:"mode"` // normal, picker, insert, search, minor.<kind>, global
	Action   string         `json:"action"`
	Label    string         `json:"label"`
	When     string         `json:"when,omitempty"`
	Args     map[string]any `json:"args,omitempty"`
	Priority int            `json:"priority,omitempty"`
}
```

Add unexported `bindings []DefaultBinding` field to `Catalog` (preserving zero exported fields for `TestStrictEncapsulationBoundaries`), populated by `NewDefault()` from `BuiltinBindings()`, with methods:
- `(c *Catalog) RegisterBinding(b DefaultBinding) error`
- `(c *Catalog) DefaultBindings() []DefaultBinding`

### 2.3 Complete Built-In Binding Records (`internal/catalog/bindings.go`)

Every entry below is defined once in `BuiltinBindings()`, loaded by `keymap.Resolver.Reload`, and seeded as an editable `kind="binding"` record by `store.SeedDefaults` with `builtin: true`, `enabled: true`.

#### A. Normal-Mode Vim Motions (`mode: "normal"`, `priority: 5`)

Priority `5` ensures normal actions (`10`) and minor-mode actions (`60`) stay first in footer hints while `ui.motion` resolves identically and remains overridable by any user record (`100`). `TestNoBindingClashes` enforces zero key clashes regardless of priority.

| ID | Key | Action | Args | Label |
|---|---|---|---|---|
| `bind.motion.normal.down` | `j` | `ui.motion` | `{"unit":"item","delta":1}` | `down` |
| `bind.motion.normal.down_arrow` | `down` | `ui.motion` | `{"unit":"item","delta":1}` | `down` |
| `bind.motion.normal.up` | `k` | `ui.motion` | `{"unit":"item","delta":-1}` | `up` |
| `bind.motion.normal.up_arrow` | `up` | `ui.motion` | `{"unit":"item","delta":-1}` | `up` |
| `bind.motion.normal.first` | `g g` | `ui.motion` | `{"unit":"first","delta":1}` | `top` |
| `bind.motion.normal.last` | `G` | `ui.motion` | `{"unit":"last","delta":1}` | `bottom` |
| `bind.motion.normal.half_down` | `ctrl+d` | `ui.motion` | `{"unit":"half","delta":1}` | `half down` |
| `bind.motion.normal.pgdn` | `pgdn` | `ui.motion` | `{"unit":"half","delta":1}` | `half down` |
| `bind.motion.normal.half_up` | `ctrl+u` | `ui.motion` | `{"unit":"half","delta":-1}` | `half up` |
| `bind.motion.normal.pgup` | `pgup` | `ui.motion` | `{"unit":"half","delta":-1}` | `half up` |
| `bind.motion.normal.screen_down` | `ctrl+f` | `ui.motion` | `{"unit":"screen","delta":1}` | `page down` |
| `bind.motion.normal.screen_up` | `ctrl+b` | `ui.motion` | `{"unit":"screen","delta":-1}` | `page up` |
| `bind.motion.normal.start` | `0` | `ui.motion` | `{"unit":"start","delta":1}` | `start` |
| `bind.motion.normal.start_caret` | `^` | `ui.motion` | `{"unit":"start","delta":1}` | `start` |
| `bind.motion.normal.end` | `$` | `ui.motion` | `{"unit":"end","delta":1}` | `end` |
| `bind.motion.normal.left` | `h` | `ui.motion` | `{"unit":"column","delta":-1}` | `left` |
| `bind.motion.normal.left_arrow` | `left` | `ui.motion` | `{"unit":"column","delta":-1}` | `left` |
| `bind.motion.normal.right` | `l` | `ui.motion` | `{"unit":"column","delta":1}` | `right` |
| `bind.motion.normal.right_arrow` | `right` | `ui.motion` | `{"unit":"column","delta":1}` | `right` |
| `bind.motion.normal.vtop` | `H` | `ui.motion` | `{"unit":"viewport_top","delta":1}` | `view top` |
| `bind.motion.normal.vmid` | `M` | `ui.motion` | `{"unit":"viewport_mid","delta":1}` | `view mid` |
| `bind.motion.normal.vbot` | `L` | `ui.motion` | `{"unit":"viewport_bottom","delta":1}` | `view bottom` |

#### B. Direct Page-Jump Chords (`mode: "normal"`, `priority: 10`)

Replaces hardcoded `g 1..7` and `alt+1..7` loops in `handleNormalKey`:
- `bind.page.g1`..`bind.page.g7`: keys `g 1`..`g 7` -> `ui.page.goto`, `args: {"page": "1"}`..`{"page": "7"}`
- `bind.page.alt1`..`bind.page.alt7`: keys `alt+1`..`alt+7` -> `ui.page.goto`, `args: {"page": "1"}`..`{"page": "7"}`

*(Clash check: `g` prefix second keys are `g`, `1..7`, `N`, `L`, `p`, `t` — all strictly distinct.)*

#### C. Picker / Modal Normal-Mode Vim Motions (`mode: "picker"`, `priority: 10`)

Active whenever an overlay is open and NOT in insert mode (`Facts.MajorMode == "picker"`). Modal mode isolates bindings completely: `normal` and `minor.*` bindings (including `[` and `]`) never bleed into `picker` mode.

| ID | Key | Action | Args | Label |
|---|---|---|---|---|
| `bind.motion.picker.down` | `j` | `ui.motion` | `{"unit":"item","delta":1}` | `down` |
| `bind.motion.picker.down_arrow` | `down` | `ui.motion` | `{"unit":"item","delta":1}` | `down` |
| `bind.motion.picker.up` | `k` | `ui.motion` | `{"unit":"item","delta":-1}` | `up` |
| `bind.motion.picker.up_arrow` | `up` | `ui.motion` | `{"unit":"item","delta":-1}` | `up` |
| `bind.motion.picker.first` | `g g` | `ui.motion` | `{"unit":"first","delta":1}` | `top` |
| `bind.motion.picker.last` | `G` | `ui.motion` | `{"unit":"last","delta":1}` | `bottom` |
| `bind.motion.picker.half_down` | `ctrl+d` | `ui.motion` | `{"unit":"half","delta":1}` | `half down` |
| `bind.motion.picker.pgdn` | `pgdn` | `ui.motion` | `{"unit":"half","delta":1}` | `half down` |
| `bind.motion.picker.half_up` | `ctrl+u` | `ui.motion` | `{"unit":"half","delta":-1}` | `half up` |
| `bind.motion.picker.pgup` | `pgup` | `ui.motion` | `{"unit":"half","delta":-1}` | `half up` |
| `bind.motion.picker.screen_down` | `ctrl+f` | `ui.motion` | `{"unit":"screen","delta":1}` | `page down` |
| `bind.motion.picker.screen_up` | `ctrl+b` | `ui.motion` | `{"unit":"screen","delta":-1}` | `page up` |
| `bind.motion.picker.start` | `0` | `ui.motion` | `{"unit":"start","delta":1}` | `start` |
| `bind.motion.picker.start_caret` | `^` | `ui.motion` | `{"unit":"start","delta":1}` | `start` |
| `bind.motion.picker.end` | `$` | `ui.motion` | `{"unit":"end","delta":1}` | `end` |
| `bind.motion.picker.vtop` | `H` | `ui.motion` | `{"unit":"viewport_top","delta":1}` | `view top` |
| `bind.motion.picker.vmid` | `M` | `ui.motion` | `{"unit":"viewport_mid","delta":1}` | `view mid` |
| `bind.motion.picker.vbot` | `L` | `ui.motion` | `{"unit":"viewport_bottom","delta":1}` | `view bottom` |

#### D. Insert-Mode GNU Readline Bindings (`mode: "insert"`, `priority: 10`)

Active across all 5 insert surfaces (Feed composer INSERT, Task outliner INSERT, `/` Search bar, Overlay Input INSERT, Overlay Palette/Actions/Picker filter INSERT).

| ID | Key | Action | Args | Label |
|---|---|---|---|---|
| `bind.rl.start` | `ctrl+a` | `ui.readline` | `{"operation":"start"}` | `line start` |
| `bind.rl.home` | `home` | `ui.readline` | `{"operation":"start"}` | `line start` |
| `bind.rl.end` | `ctrl+e` | `ui.readline` | `{"operation":"end"}` | `line end` |
| `bind.rl.end_key` | `end` | `ui.readline` | `{"operation":"end"}` | `line end` |
| `bind.rl.left` | `ctrl+b` | `ui.readline` | `{"operation":"left"}` | `char left` |
| `bind.rl.left_arrow` | `left` | `ui.readline` | `{"operation":"left"}` | `char left` |
| `bind.rl.right` | `ctrl+f` | `ui.readline` | `{"operation":"right"}` | `char right` |
| `bind.rl.right_arrow` | `right` | `ui.readline` | `{"operation":"right"}` | `char right` |
| `bind.rl.word_left` | `alt+b` | `ui.readline` | `{"operation":"word-left"}` | `word left` |
| `bind.rl.word_left_alt` | `alt+left` | `ui.readline` | `{"operation":"word-left"}` | `word left` |
| `bind.rl.word_left_ctrl` | `ctrl+left` | `ui.readline` | `{"operation":"word-left"}` | `word left` |
| `bind.rl.word_right` | `alt+f` | `ui.readline` | `{"operation":"word-right"}` | `word right` |
| `bind.rl.word_right_alt` | `alt+right` | `ui.readline` | `{"operation":"word-right"}` | `word right` |
| `bind.rl.word_right_ctrl` | `ctrl+right` | `ui.readline` | `{"operation":"word-right"}` | `word right` |
| `bind.rl.backspace` | `backspace` | `ui.readline` | `{"operation":"backspace"}` | `backspace` |
| `bind.rl.backspace_ctrl` | `ctrl+h` | `ui.readline` | `{"operation":"backspace"}` | `backspace` |
| `bind.rl.delete` | `delete` | `ui.readline` | `{"operation":"delete"}` | `delete` |
| `bind.rl.delete_ctrl` | `ctrl+d` | `ui.readline` | `{"operation":"delete"}` | `delete` |
| `bind.rl.kill_word` | `ctrl+w` | `ui.readline` | `{"operation":"kill-word"}` | `kill word` |
| `bind.rl.kill_word_alt` | `alt+backspace` | `ui.readline` | `{"operation":"kill-word"}` | `kill word` |
| `bind.rl.kill_word_ctrl` | `ctrl+backspace` | `ui.readline` | `{"operation":"kill-word"}` | `kill word` |
| `bind.rl.kill_next` | `alt+d` | `ui.readline` | `{"operation":"kill-next"}` | `kill next` |
| `bind.rl.kill_next_ctrl` | `ctrl+delete` | `ui.readline` | `{"operation":"kill-next"}` | `kill next` |
| `bind.rl.kill_next_alt` | `alt+delete` | `ui.readline` | `{"operation":"kill-next"}` | `kill next` |
| `bind.rl.kill_start` | `ctrl+u` | `ui.readline` | `{"operation":"kill-start"}` | `kill start` |
| `bind.rl.kill_end` | `ctrl+k` | `ui.readline` | `{"operation":"kill-end"}` | `kill end` |
| `bind.rl.yank` | `ctrl+y` | `ui.readline` | `{"operation":"yank"}` | `yank` |
| `bind.rl.transpose` | `ctrl+t` | `ui.readline` | `{"operation":"transpose"}` | `transpose` |
| `bind.rl.undo` | `ctrl+_` | `ui.readline` | `{"operation":"undo"}` | `undo` |
| `bind.rl.prev` | `ctrl+p` | `ui.readline` | `{"operation":"previous"}` | `previous` |
| `bind.rl.prev_arrow` | `up` | `ui.readline` | `{"operation":"previous"}` | `previous` |
| `bind.rl.next` | `ctrl+n` | `ui.readline` | `{"operation":"next"}` | `next` |
| `bind.rl.next_arrow` | `down` | `ui.readline` | `{"operation":"next"}` | `next` |

*(CSI decoder addition in `internal/keymap/key.go`: decode `"3;5~"` -> `"ctrl+delete"` and `"3;3~"` -> `"alt+delete"`.)*

### 2.4 `keymap.Resolver.Reload` Merge, Args & Priority Rules (`internal/keymap/keymap.go`)

1. Add `ID string` to `keymap.Binding`.
2. Load sources in order:
   - **ActionSpec defaults (`cat.All()`):** `ID = "spec." + spec.ID`, priority `60` if `minor.*`, else `10`.
   - **Catalog default bindings (`cat.DefaultBindings()`):** `ID = b.ID`, priority `b.Priority` (or `60` if `minor.*`, `10` otherwise), cloning `b.Args`.
   - **SQLite `binding` records (`customRecords`):**
     - If `rec.Props["enabled"]` is explicitly `false`, remove any built-in binding with matching `rec.ID` and skip adding.
     - Decode `Args` from `rec.Props["args"]` supporting both `map[string]any` and JSON string (malformed JSON safely degrades to `nil` map without panicking).
     - Priority rule:
       - If `rec.IntProp("priority") > 0`: use `rec.IntProp("priority")`.
       - Else if `rec.BoolProp("builtin")`: preserve default priority (`60` if `minor.*`, `5` if `action == "ui.motion"` in `normal`, else `10`).
       - Else (user-created override): `100`.
     - **ID replacement:** if a store record has `rec.ID` matching an entry already loaded from `DefaultBindings()`, replace that entry in place so rebinding a built-in record in SQLite moves the binding cleanly without leaving the old key active.
3. Sort descending by `Priority`, then ascending by `Key`, then ascending by `ID` (deterministic).
4. **Mode matching (`modeMatches`):**
   - `mode == "" || mode == "global"` -> always matches (except in `terminal` PTY passthrough which bypasses `Resolver`).
   - `mode == facts.MajorMode` -> matches (`"normal"`, `"picker"`, `"insert"`, `"search"`).
   - `strings.HasPrefix(mode, "minor.")` -> matches ONLY when `facts.MajorMode == "normal" && facts.HasMinorMode(mode)`.

### 2.5 `binding` Noun Schema & Seeding (`internal/store/seed.go`)

1. Add `enabled` (`PropBool`, default `true`), `priority` (`PropInt`, default `0`), and `builtin` (`PropBool`, default `false`) to the `binding` `NounSchema.Properties`.
2. In `SeedDefaults`, iterate `catalog.BuiltinBindings()` and call `ensure(ctx, s, "binding", b.ID, props)` with `key`, `mode`, `action`, `when`, `label`, `args`, `priority`, `enabled: true`, `builtin: true`. Existing user edits are never overwritten (`ensure` skips existing IDs).

---

## 3. Count Prefix State Machine & 2D Motion Math

### 3.1 Numeric Count Prefix Precedence (`internal/app/motions.go`, `app.go`, `overlays.go`)

Applies identically in main `normal` mode and modal `picker` mode (`overlay != overlayNone && !overlayInsert`):

1. **`esc` first:**
   - If `vimCount > 0 || keymap.Pending() != "" || winPrefixPending`: reset `vimCount = 0`, `winPrefixPending = false`, `keymap.Reset()`, and return (in modal `picker` mode, keeps the modal open!).
   - Otherwise, in modal `picker` mode, close the modal (`overlay = overlayNone`).
2. **Active chord prefix (`keymap.Pending() != ""`) takes precedence over starting a new count:**
   - Digits `0`–`9` are NOT absorbed into `vimCount`; they are passed to `keymap.Feed(k.Name, facts)` so `g 1..7` and `F 0` resolve cleanly.
   - Any pre-chord `vimCount` (e.g., `4` before `g g`) is **preserved** while `res.Pending == true`.
3. **Extending active count (`keymap.Pending() == "" && vimCount > 0`):**
   - Single ASCII digit `'0'..'9'`: `vimCount = min(999999, vimCount*10 + digit)`; return.
4. **Starting new count (`keymap.Pending() == "" && vimCount == 0`):**
   - Single ASCII digit `'1'..'9'`: `vimCount = digit`; return.
   - Standalone `'0'`: NOT absorbed as count; falls through to `keymap.Feed("0", facts)` -> `ui.motion(unit="start")`.
5. **Resolution & dispatch:**
   - Feed `k.Name` into `keymap.Feed(k.Name, facts)`.
   - If `res.Pending`: preserve `vimCount` and return.
   - Capture `rawCount := a.ui.vimCount`; reset `a.ui.vimCount = 0`.
   - If `res.Matched`: clone `res.Binding.Args`; if `res.Binding.Action == "ui.motion"`, inject `count = max(1, rawCount)` and `hasCount = rawCount > 0`; invoke `executeBoundAction(res.Binding.Action, args)`.
   - If `!res.Matched`: `vimCount` is already reset to `0`.

### 3.2 Deterministic Motion Math Across Lists, Pickers & Grids (`internal/app/motions.go`)

Resolve the active target into `(posPtr *int, n int, visibleRows int, cols int, kind motionKind)`:

| Active Surface | `n` (Length) | `cols` | `visibleRows` | Horizontal (`column`) Behavior |
|---|---|---|---|---|
| `overlayPicker` (`!overlayInsert`) | `len(filteredPickerItems())` | `1` | `max(1, boxH-6)` | No-op |
| `overlayPalette` / `overlayActions` (`!overlayInsert`) | `len(overlayActionsList(facts))` | `1` | `max(1, boxH-6)` | No-op |
| `overlayHelp` | `len(keymap.ActiveBindings(facts))` | `1` | `max(1, boxH-5)` | No-op |
| `overlayInput` (`!overlayInsert`) | `dialog.buf.Len()` | `1` | `1` | Horizontal `dialog.buf.HandleVimMotion` with `count` |
| Tasks Drawer (`tasksDrawerOpen && tasksDrawerFocus`) | `len(cache.tasks)` | `1` | `max(1, bodyH-4)` | `delta > 0` shifts focus to Main; `delta < 0` no-op |
| `[1] Focus` | `len(focusItems())` | `1` | `max(1, bodyH-8)` | No-op |
| `[2] Feed` (turns) | `len(filteredTurns())` | `1` | `max(1, (bodyH-10)/5)` | If `composerBuf.Len() > 0`: horizontal `composerBuf` cursor by `count`; else `start`/`end` move list cursor |
| `[2] Feed` (`feedSignalsView`) | `len(feedSignalRecords())` | `1` | `max(1, bodyH-12)` | No-op (composer motions never hijack Signals view!) |
| `[3] Agents` (Context Sidebar focused) | `len(artifactsForPaneOrTask(...))` | `1` | `max(1, bodyH-10)` | No-op |
| `[3] Agents` (`grid`, `!agentZoom`) | `len(visibleWorkspacePanes())` | `2` | `max(1, (bodyH-3)/10)` | Row-clamped 2D column move: `[rowStart, min(n-1, rowStart+cols-1)]` |
| `[3] Agents` (`columns`, `!agentZoom`) | `len(visibleWorkspacePanes())` | `min(n, 4)` | `1` | Horizontal column step within `[rowStart, min(n-1, rowStart+cols-1)]`; `j`/`k` step linearly `±count` |
| `[3] Agents` (`stack` or `focus` or `agentZoom`) | `len(visibleWorkspacePanes())` | `1` | `1` | Linear `±count` |
| `[4] Tasks` | `len(cache.tasks)` | `1` | `max(1, bodyH-4)` | No-op |
| `[5] Pipelines` (`pipeFocusSteps`) | `len(stepsForSelectedPipeline())` | `1` | `max(1, bodyH-12)` | Cycles `pipeIdx` by `delta*count` mod `len(pipelines)` |
| `[5] Pipelines` (runs / pipelines) | `len(runs)` or `len(pipelines)` | `1` | `max(1, bodyH-12)` | Cycles `pipeIdx` by `delta*count` mod `len(pipelines)` (resets `pipeRunIdx=0, pipeStepIdx=0`) |
| `[6] Data` (`dataSidebar`) | `len(dataKinds())` | `1` | `max(1, bodyH-4)` | `delta > 0` sets `dataSidebar = false` (moving `dataKindIdx` resets `dataRowIdx = 0`) |
| `[6] Data` (table) | `len(cache.dataRows)` | `1` | `max(1, bodyH-7)` | `delta < 0` sets `dataSidebar = true` |
| `[7] Config` | `len(configTabRows())` | `1` | `max(1, bodyH-5)` | Cycles `cfgTabIdx = ((cfgTabIdx + delta*count) % 7 + 7) % 7` (fixes `% 5` bug!), resets `cfgRowIdx = 0` |

**Exact Index Formulas (when `n > 0`, `step = delta * count`, `pos = clamp(*posPtr, 0, n-1)`):**
- `unit == "item"`:
  - If `cols > 1 && muxLayout == "grid"`: `row := clamp(pos/cols + step, 0, (n-1)/cols)`; `next = min(n-1, row*cols + pos%cols)`
  - Else: `next = clamp(pos + step, 0, n-1)`
- `unit == "column"`:
  - In 2D grid/columns (`cols > 1`): `rowStart := pos - pos%cols`; `rowEnd := min(n-1, rowStart+cols-1)`; `next = clamp(pos + step, rowStart, rowEnd)`
  - In page horizontal controllers (Config tabs, Data sidebar/table, Pipelines tabs, Tasks drawer, Feed composer): apply table above.
- `unit == "first"` (`gg` / `<N>gg`):
  - If `hasCount`: `next = clamp(count-1, 0, n-1)` (1-based: `1gg -> 0`, `4gg -> 3`)
  - Else: `next = 0`
- `unit == "last"` (`G` / `<N>G`):
  - If `hasCount`: `next = clamp(count-1, 0, n-1)` (1-based: `1G -> 0`, `4G -> 3`)
  - Else: `next = n - 1`
- `unit == "start"` (`0` / `^`):
  - If `cols > 1`: `next = pos - pos%cols`
  - Else if Feed composer active (`!feedSignalsView && composerBuf.Len() > 0`): `composerBuf.HandleVimMotion("0" or "^", 1)`
  - Else: `next = 0`
- `unit == "end"` (`$`):
  - If `cols > 1`: `next = min(n-1, pos - pos%cols + cols - 1)`
  - Else if Feed composer active (`!feedSignalsView && composerBuf.Len() > 0`): `composerBuf.HandleVimMotion("$", 1)`
  - Else: `next = n - 1`
- `unit == "half"` (`ctrl+d`/`ctrl+u`/`pgdn`/`pgup`):
  - `jump := max(1, visibleRows/2)`; `next = clamp(pos + step*jump*cols, 0, n-1)`
- `unit == "screen"` (`ctrl+f`/`ctrl+b`):
  - `jump := max(1, visibleRows)`; `next = clamp(pos + step*jump*cols, 0, n-1)`
- `unit == "viewport_top"` (`H`): `next = 0`
- `unit == "viewport_mid"` (`M`): `next = n / 2`
- `unit == "viewport_bottom"` (`L`): `next = n - 1`
- Always clamp final `*posPtr = clamp(next, 0, n-1)`.

---

## 4. End-to-End Wiring Map

```mermaid
flowchart LR
    RAW["os.Stdin -> keymap.DecodeKeys"] --> HK["App.handleKey"]
    HK -->|"majorMode==terminal"| TERM["handleTerminalKey (PTY + ctrl+a leader)"]
    HK -->|"overlay != none && !overlayInsert"| PICK["Count + keymap.Feed(MajorMode='picker')"]
    HK -->|"insert / search / taskEdit / overlayInsert"| INS["keymap.Feed(MajorMode='insert')"]
    HK -->|"normal"| NORM["Count + keymap.Feed(MajorMode='normal')"]

    PICK -->|"Matched"| EXEC["executeBoundAction -> Dispatcher.Execute"]
    INS -->|"Matched: ui.readline"| EXEC
    INS -->|"Unmatched printable Rune"| RUNE["activeBuf.InsertRune(k.Rune)"]
    NORM -->|"Matched"| EXEC

    EXEC -->|"ui.motion"| MOT["App.executeMotion (internal/app/motions.go)"]
    EXEC -->|"ui.readline"| RL["App.executeReadline -> textedit.Buffer.ApplyReadline"]
    EXEC -->|"headless CLI / MCP"| HL["Dispatcher.handleUIHeadless (validated Result)"]

    CAT["catalog.BuiltinActions + BuiltinBindings"] --> SEED["store.SeedDefaults (SQLite kind='binding')"]
    CAT --> KM["keymap.Resolver.Reload"]
    SEED -->|"Store.Epoch() -> refreshCacheIfNeeded"| KM
    KM -->|"ActiveBindings(Facts)"| UI["Bottom Bar · Inspector · ? Help · Config"]
```

| Layer | File | Wiring Responsibility |
|---|---|---|
| Schema & Defaults | `internal/catalog/builtins.go`, `bindings.go` | Declares `ui.motion`, `ui.readline`, and all built-in `DefaultBinding` records |
| Persistence | `internal/store/seed.go` | Seeds built-in bindings into `records(kind='binding')`; user mutations bump `Store.Epoch()` |
| Resolution | `internal/keymap/keymap.go`, `key.go` | Decodes keys (incl. `ctrl+delete`/`alt+delete`), merges catalog + SQLite `Args`/priority/enabled, resolves chords & `when` guards |
| Facts Projection | `internal/app/state.go` | Projects truthful `MajorMode` (`normal`/`picker`/`insert`/`terminal`), `AtTop`, `AtBottom`, `Empty`, `OverlayKind`, `MinorModes` |
| Execution Gateway | `internal/dispatch/dispatcher.go`, `handlers.go` | Routes `ui.motion` / `ui.readline` through `uiHook` in TUI and validates args in `handleUIHeadless` for CLI/MCP |
| Motion & Readline Runtime | `internal/app/motions.go`, `app.go`, `overlays.go`, `internal/textedit/buffer.go` | Count prefix accumulation, 2D grid/list/picker `executeMotion`, active-buffer `executeReadline` -> `Buffer.ApplyReadline(op)` |
| Architecture & Contract Gates | `internal/archtest/architecture_test.go`, `*_test.go` | Enforces zero clashes across all modes, `[`/`]` exclusivity, encapsulation, 5-surface parity, and behavioral contracts |

---

## 5. All UI States (`empty`, `loading`, `populated`, `error`, `esc`)

| State | Expected Behavior & Visual Contract |
|---|---|
| **`empty`** | `n == 0` (empty list, 0 filtered picker items, 0 workspace panes) or empty `textedit.Buffer`: `Facts.Empty == true`, `Facts.AtTop == true`, `Facts.AtBottom == true`. Every `ui.motion` (`3j`, `4G`, `gg`, `G`, `ctrl+d/u/f/b`, `0`, `$`, `h`, `l`, `H`, `M`, `L`) keeps cursor at `0`, resets `vimCount = 0`, never panics, and never sets an error status. Every `ui.readline` op on empty buffer is a safe no-op (except `yank` if kill ring non-empty, `undo` if `CanUndo()`, and `backspace` in outliner `taskEditing` when `taskIdx > 0` which merges upward). Empty picker renders `"No matching items."` and ignores `enter`. |
| **`loading`** | Before first frame (`cache.epoch == -1`) or during async store/pane writes: `handleKey` invokes `refreshCacheIfNeeded()` synchronously before key resolution so `keymap.Resolver` and `cache` are always hydrated. If `Resolver` is constructed without a store (`NewResolver(cat, nil)`), `cat.DefaultBindings()` provides the exact same binding set. Steady-state motion keypresses execute zero SQLite queries and stay within `<5ms` average frame time at `200×56`. |
| **`populated`** | Lists (`1..N`), Pickers/Palettes/Help, 2D Agents Grid (`cols=2`), Columns (`cols=min(n,4)`), 7 Config Tabs, Data Sidebar/Table, Pipelines Runs/Steps, and non-empty text buffers all respond to counted `ui.motion` and data-driven `ui.readline`. While digits accumulate, footer (and overlay footer) renders `COUNT: <N>` badge; while chord is pending, renders `CHORD: <seq> …` badge. Live SQLite `binding` edits take effect on the very next frame via `Store.Epoch()`. |
| **`error`** | Invalid/missing `unit` on `ui.motion` or invalid/missing `operation` on `ui.readline` returns an explicit Go error (`"invalid motion unit …"` / `"invalid readline operation …"`), sets `statusIsErr = true` in TUI, fails non-zero in CLI, and sets `isError: true` in MCP, without mutating cursor or buffer. `count > 999999` saturates at `999999`; `count <= 0` defaults to `1`. Malformed `binding.args` JSON in SQLite degrades safely to empty args map without crashing `Reload()`. |
| **`esc`** | **1) Normal mode:** cancels `vimCount`, `winPrefixPending`, and `keymap.Pending()` without moving cursor.<br>**2) Overlay INSERT (`overlayInsert == true`):** Step 1 transitions `INSERT -> NORMAL` (`overlayInsert = false`, `ClampNormal()`, resets count/chord) — keeps modal open.<br>**3) Overlay NORMAL (`picker` mode):** if `vimCount > 0 || keymap.Pending() != ""`, cancels count/chord and keeps modal open; otherwise closes modal (saving input draft if `overlayInput`).<br>**4) Feed INSERT:** transitions to `normal`, clamps cursor, saves draft.<br>**5) Outliner Task INSERT:** commits title verbatim (never deletes blank task!), transitions to `normal`.<br>**6) Search bar:** clears `searchBuf` and exits `searchEditing`.<br>**7) Live PTY (`terminal`):** raw `0x1b` forwards to PTY; `ctrl+a esc` detaches to `normal` and resets count/chord. |

---

## 6. Observable Acceptance Criteria

Every criterion below is deterministic and directly verifiable by automated tests in `task-cb74c1c0`:

1. **AC-1 (Catalog & 5-Surface Parity):** `catalog.NewDefault()` contains `ui.motion` and `ui.readline` with exact required `Params` and `Enum` lists; `TestSurfaceParity` passes (`len(mcpSrv.Tools()) == len(cat.All())`, CLI `bright ui motion` and `bright ui readline` resolve and validate args).
2. **AC-2 (Data-Driven Binding Records & SQLite Seeding):** `catalog.BuiltinBindings()` registers all Vim motions (`j`, `k`, `down`, `up`, `g g`, `G`, `ctrl+d`, `ctrl+u`, `pgdn`, `pgup`, `ctrl+f`, `ctrl+b`, `0`, `^`, `$`, `h`, `l`, `left`, `right`, `H`, `M`, `L`) for `normal`, picker motions for `picker`, `g 1..7` / `alt+1..7`, and all Readline chords for `insert`. `store.SeedDefaults` persists every built-in binding as a `kind="binding"` record with non-empty `args`, `enabled=true`, `builtin=true`.
3. **AC-3 (Live Remapping via SQLite `binding` Record):** Creating or editing a `kind="binding"` record in SQLite (e.g., binding `ctrl+j` or `alt+x` in `insert` to `ui.readline {"operation":"end"}`, or rebinding `bind.motion.normal.down` key from `j` to `J` or `enabled=false`) immediately changes runtime key resolution on the next frame after `Store.Epoch()` advances — proving motions and Readline are genuinely data-driven, not hardcoded switches.
4. **AC-4 (Counted Motions on Lists):** On Focus, Feed, Tasks, Tasks Drawer, Pipelines, Data, and Config lists:
   - `3j` advances cursor by 3; `2k` moves cursor up by 2.
   - `4G` jumps to 1-based row 4 (`idx == 3`); bare `G` jumps to `n - 1`.
   - `2gg` jumps to 1-based row 2 (`idx == 1`); bare `gg` jumps to `0`.
   - `10j` (multi-digit with trailing `0`) advances by 10 (clamped to `n - 1`), while bare `0` jumps to index `0`.
   - `2ctrl+d`, `2ctrl+u`, `2ctrl+f`, `2ctrl+b` scale page jumps by `2`.
5. **AC-5 (Counted Motions on Pickers & Modals):** Inside `overlayPicker`, `overlayPalette`, `overlayActions`, and `overlayHelp` (after 1st `Esc` enters modal `picker` mode):
   - `3j`, `2k`, `4G`, `2gg`, `gg`, `G`, `ctrl+d`, `ctrl+u`, `ctrl+f`, `ctrl+b`, `0`, `$`, `H`, `M`, `L` all work identically through `keymap.Resolver(MajorMode="picker")`.
   - Pressing `3` then `esc` cancels `vimCount` (`vimCount == 0`) while keeping the modal open; a subsequent `esc` closes the modal.
   - `[` and `]` inside modal `picker` mode NEVER switch the background page.
6. **AC-6 (2D Grid & Multi-Tab Motions):**
   - On `[3] Agents` in `grid` layout with 6 panes (`cols == 2`): from pane `0`, `l` -> `1`, `h` -> `0`, `j` -> `2`, `2j` -> `4`, `$` -> `1`, `0` -> `0`, `4G` -> `3`, `G` -> `5`, `gg` -> `0`. From pane `5`, `2k` -> `1`, `0` -> `4`.
   - On `[7] Config`: `h` / `l` and `2l` cycle across all **7** tabs (reaching `Schedules` at index `5` and `Pomodoros` at index `6`).
7. **AC-7 (Data-Driven Readline Across All Input Surfaces):** All 17 `ui.readline` operations (`start`, `end`, `left`, `right`, `word-left`, `word-right`, `backspace`, `delete`, `kill-word`, `kill-next`, `kill-start`, `kill-end`, `yank`, `transpose`, `undo`, `previous`, `next`) execute via `keymap.Resolver(MajorMode="insert")` -> `ui.readline` across Feed composer, `/` Search, Task outliner inline edit, Overlay Input, and Overlay Picker/Palette filter — preserving outliner empty-backspace merge, Esc blank-task preservation, and Feed `0 w C` normal-mode editing.
8. **AC-8 (Zero Clashes & `[`/`]` Exclusivity Across All Modes):**
   - `TestNoBindingClashes` passes across ALL modes (`normal` × 7 pages × 14+ kinds + empty focus, `picker` × 5 overlay kinds, `insert`, `global`), verifies zero exact-vs-chord-prefix collisions, and passes on both catalog-only and seeded-store resolvers.
   - `TestPageSwitchBindingHygiene` passes, asserting `[` is bound exclusively to `ui.page.prev`, `]` is bound exclusively to `ui.page.next`, neither is bound in `picker`/`insert`/`minor.*`, and zero bindings start with `\`.
9. **AC-9 (Hygiene & Performance Gates):**
   - `go vet ./...` clean.
   - `TestStrictEncapsulationBoundaries` passes (zero exported fields on all 15 stateful structs).
   - `TestAppAllSevenPagesOverlaysAndZeroLagPerf`, `TestAppVimMotionsAndReadlineInsert`, `TestTasksDrawerFocusAndOutlinerEditing`, and `go test -race -count=1 ./...` all pass.

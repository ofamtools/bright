# Bright — State Management, Focus Transitions & Motion Mechanics

How `bright` manages persistent + UI state, recomputes context and minor modes whenever focus moves from item to item, handles focus switching between the Tasks Drawer and Main Content, and implements effortless Vim outliner editing + GNU Readline.

---

## 1. Two-Tier State Model: Source of Truth vs. View State

`bright` strictly separates **durable domain state** from **ephemeral UI/navigation state**:

```mermaid
flowchart TD
    DB["Store (SQLite WAL + atomic epoch)"] -->|"Store.Subscribe -> markDirty()"| CACHE["dataCache (reloaded only when epoch or search changes)"]
    MUX["Multiplexer (live PTY goroutines + VT100 epoch)"] -->|"onDirty -> 60Hz tick"| RENDER["renderAndFlush (single syscall Mode-2026 diff)"]
    CACHE --> RENDER
    UI["uiState (cursors, mode, drawer focus, buffers)"] -->|"focusedRecord() -> currentFacts()"| KM["keymap.Resolver (major + minor modes)"]
    KM --> RENDER
    UI --> RENDER
```

### 1.1 Epoch-Gated Snapshot Cache (`internal/app/state.go`)
The UI loop never runs ad-hoc SQL queries inside individual draw functions. Instead, `refreshCacheIfNeeded()` checks one atomic `int64` epoch before each frame:

```go
func (a *App) refreshCacheIfNeeded() {
	ep := a.store.Epoch()
	dataKind := a.selectedDataKind()
	searchQ := a.ui.searchBuf.String()
	if a.ui.cache.epoch == ep && a.ui.cache.dataKind == dataKind && a.ui.cache.dataSearch == searchQ {
		return // 0 SQL queries on steady-state frames!
	}
	// Reloads slices, task tree ordering, active theme palette, and custom bindings once per write.
	...
}
```

**Why this matters:**
- Moving cursors (`j`/`k`), typing in Readline, or streaming 60fps PTY output executes **zero SQLite queries**!
- Editing a `theme` or `binding` record increments `Store.Epoch()`, fires `Store.Subscribe`, and reloads theme tokens + keymap bindings on the very next frame automatically.

---

## 2. How State Reacts When Focus Moves Item-to-Item

Moving focus (`j`/`k`, `h`/`l`, `ctrl+w w`, or switching pages) updates **only** the cursor index (`focusIdx`, `feedIdx`, `taskIdx`, `dataRowIdx`, `pipeRunIdx`, `agentIdx`, or `tasksDrawerFocus`). Everything else is **derived purely** on every frame and every keypress through a 3-step chain:

### Step 1: Resolve `focusedRecord()` (`internal/app/state.go`)
```go
func (a *App) focusedRecord() (domain.Record, bool) {
	// Focused Tasks Drawer takes priority over whichever main page is behind it.
	if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
		if len(a.ui.cache.tasks) == 0 {
			return domain.Record{}, false
		}
		return a.ui.cache.tasks[clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))], true
	}
	switch a.ui.page {
	case pageFocus:     return items[clampIdx(a.ui.focusIdx, len(items))].record, true
	case pageFeed:      return turns[clampIdx(a.ui.feedIdx, len(turns))], true
	case pageAgents:    return paneToRecord(panes[clampIdx(a.ui.agentIdx, len(panes))]), true
	case pageTasks:     return a.ui.cache.tasks[clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))], true
	case pagePipelines: return a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))], true
	case pageData:      return a.ui.cache.dataRows[clampIdx(a.ui.dataRowIdx, len(a.ui.cache.dataRows))], true
	case pageConfig:    return rows[clampIdx(a.ui.cfgRowIdx, len(rows))], true
	}
}
```

### Step 2: Project `domain.Facts` & Activate Emacs Minor Modes
```go
func (a *App) currentFacts() domain.Facts {
	rec, hasFocus := a.focusedRecord()
	var minors []string
	if hasFocus {
		for _, m := range a.ui.cache.modes {
			if m.BoolProp("enabled") && m.StringProp("targetKind") == rec.Kind {
				minors = append(minors, m.ID)
			}
		}
	}
	return domain.Facts{
		Page:        string(a.ui.page),
		MajorMode:   a.ui.majorMode,
		MinorModes:  minors,
		FocusedKind: rec.Kind,
		FocusedID:   rec.ID,
		HasFocus:    hasFocus,
		OverlayOpen: a.ui.overlay != overlayNone,
		LiveAttach:  a.ui.majorMode == "terminal",
	}
}
```

### Step 3: Four Surfaces Recompute Automatically in Lockstep
Because `focusedRecord()` and `currentFacts()` are pure projections (no stale event listeners to get out of sync!), pressing `j` once on `[1] Focus` from a `pr` onto a `slack_message` immediately updates all four surfaces in the same frame:
1. **Top bar:** switches `λ minor.pr` -> `λ minor.slack_message`
2. **Right Inspector:** swaps `TOP ACTIONS` (`r PR review`, `D PR diff`, `a approve PR`) -> (`r reply Slack`, `t -> task`, `x resolve`) and refreshes `PROPERTIES`
3. **Bottom hint bar:** displays the active minor mode's single-key hints
4. **Live keymap:** pressing `r` now dispatches `slack.reply` instead of `pr.review`

---

## 3. Tasks Drawer Focus & Effortless Outliner Editing

### Opening & Switching Focus (`T`, `ctrl+w w`, `backtab`)
- **`T`:** Opens the Tasks Drawer and **immediately sets `tasksDrawerFocus = true`** (unmistakable magenta border & `TASKS · FOCUSED` header). Pressing `T` again commits any active inline edit, closes the drawer, and returns focus to the main page.
- **`ctrl+w w` (or `ctrl+w h` / `ctrl+w l` or `shift+tab`):** Toggles focus cleanly back and forth between the Tasks Drawer and the Main Content Area (pressing `l` while focused in the drawer also shifts focus right to the main area!).

### Outliner Task Editing Mechanics (`internal/app/app.go`)
Works identically in both the focused **Tasks Drawer** and the **`[4] Tasks`** page, backed by a deterministic sibling `order` property so newly inserted tasks never jump out of place:

| Mode | Key | Behavior |
|---|---|---|
| Normal | `i` / `a` / `A` / `enter` | Enters inline **INSERT** mode on the focused task (`i` at start, `a`/`A`/`enter` at end) with full GNU Readline editing |
| Normal | `o` | Creates a new blank task **below** the current task (same `parentId` & `level`), reindexes sibling `order`, enters **INSERT** mode |
| Normal | `O` | Creates a new blank task in the **exact same spot** (pushing current task down), enters **INSERT** mode on the new blank task |
| Insert | `enter` | Commits current task title and immediately inserts a **new blank task below**, staying in **INSERT** mode |
| Insert | `backspace` (on blank task) | Deletes the blank task, jumps to the **end of the previous task**, and stays in **INSERT** mode |
| Insert | `esc` | Saves current title verbatim and exits to **NORMAL** mode — **NEVER deletes or clears the task, even if blank!** |
| Normal | `d` | Explicitly deletes the focused task (including blank tasks) |

```go
// internal/app/app.go — Escape preserves blank tasks; Backspace on blank merges upward
func (a *App) handleTaskEditKey(k keymap.Key) {
	switch k.Name {
	case "esc":
		a.commitTaskEdit() // saves verbatim, never deletes blank tasks
		return
	case "enter":
		a.commitTaskEdit()
		a.insertTaskRelative(false) // new blank task immediately below in INSERT mode
		return
	case "backspace", "ctrl+h":
		if a.ui.taskEditBuf.Len() == 0 {
			// Delete blank task & jump cursor to end of previous task in INSERT mode
			...
		}
		a.ui.taskEditBuf.HandleReadline(k)
	default:
		a.ui.taskEditBuf.HandleReadline(k)
	}
}
```

---

## 4. How Motions & Counts Work (`internal/app/app.go` + `internal/textedit/buffer.go`)

1. **Count accumulation:** Typing digits `1`–`9` (and `0` after a non-zero digit) in `normal` mode builds `a.ui.vimCount` (shown in the footer as `COUNT: 5`). Any motion consumes it via `takeVimCount(default)` and resets it to `0`; `esc` cancels it.
2. **Vertical list motions (every page + focused Tasks Drawer):**
   - `<count>j` / `<count>k` -> `moveCursor(±count)`
   - `gg` / `<count>gg` -> top or 1-based index `count-1`
   - `G` / `<count>G` -> bottom or 1-based index `count-1`
   - `H` / `M` / `L` -> `0` / `len/2` / `len-1`
   - `ctrl+d` / `ctrl+u` -> `±10 * count`; `ctrl+f` / `ctrl+b` -> `±20 * count`
3. **Horizontal & word motions (`textedit.Buffer.HandleVimMotion`):**
   - `h`, `l`, `w`, `b`, `e`, `0`, `^`, `$`, `x`, `D`, `C`, `i`, `a`, `A` operate on `[]rune` with accurate UTF-8 boundaries and normal-mode cursor clamping (`ClampNormal`).
4. **GNU Readline in every insert/input mode (`textedit.Buffer.HandleReadline`):**
   - `ctrl+a`/`e`, `ctrl+b`/`f`, `alt+b`/`f`, `ctrl+left`/`right`, `ctrl+w`/`alt+backspace`, `alt+d`, `ctrl+u`, `ctrl+k`, `ctrl+y` (shared kill ring), `ctrl+h`, `ctrl+d`, `ctrl+t`.

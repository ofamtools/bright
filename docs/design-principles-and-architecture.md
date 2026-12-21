# Bright — Design Principles, DB Schema & Extensibility Guide

A code-grounded reference covering `bright`'s architecture, design principles, SQLite schema, how everything fits together, and concrete engineering assessments for file handling, agent-built UIs, external extensions, and the 7-step deterministic pipeline.

---

## 1. Core Design Principles (With Real Code)

### 1.1 Strict Encapsulation & Method-Only Boundaries
Every stateful subsystem (`Store`, `Catalog`, `Resolver`, `Terminal`, `Multiplexer`, `Engine`, `Dispatcher`, `Screen`, `Buffer`, `Runner`, `Server`, `App`, `uiState`) has **zero exported fields**. External callers can only interact via methods — never direct field mutation.

Enforced statically on every `go test` run by `TestStrictEncapsulationBoundaries` (`internal/archtest/architecture_test.go`):

```go
ast.Inspect(f, func(n ast.Node) bool {
	ts, ok := n.(*ast.TypeSpec)
	if !ok {
		return true
	}
	st, ok := ts.Type.(*ast.StructType)
	if !ok {
		return true
	}
	for _, field := range st.Fields.List {
		for _, ident := range field.Names {
			if ident.IsExported() {
				t.Errorf("ENCAPSULATION VIOLATION: %s.%s exposes exported field %q",
					rel, ts.Name.Name, ident.Name)
			}
		}
	}
	return true
})
```

### 1.2 Data-First & Zero-Migration Uniformity
There is only **one** entity shape (`domain.Record`) across the entire app — whether it is a `task`, `pane`, `turn`, `pipeline`, `run`, `pr`, `slack_message`, `video`, `link`, `noun`, `mode`, `binding`, `theme`, `setting`, `harness`, or a brand-new user-created type.

Every property (`id`, `kind`, `createdAt`, `updatedAt`, declared schema fields, and arbitrary ad-hoc properties) lives in one universal namespace (`Record.AllProperties()`) with zero hidden fields:

```go
// internal/domain/record.go
func (r Record) AllProperties() []PropertyEntry {
	out := []PropertyEntry{
		{Name: "id", Value: r.ID},
		{Name: "kind", Value: r.Kind},
		{Name: "createdAt", Value: r.CreatedAt.UTC().Format(time.RFC3339)},
		{Name: "updatedAt", Value: r.UpdatedAt.UTC().Format(time.RFC3339)},
	}
	// + all sorted props from r.Props — nothing hidden or omitted
	...
}
```

### 1.3 Single Source of Truth (5-Surface Catalog Parity)
Every action is declared once as pure data (`catalog.ActionSpec` in `internal/catalog/builtins.go`). That single registry drives all five surfaces:
1. **Keybindings** (`internal/keymap`)
2. **Command Palette** (`:` / `;`)
3. **Contextual Help & Inspector** (`?`)
4. **CLI Subcommands** (`bright <noun> <verb>`)
5. **MCP JSON-RPC 2.0 Tools** (`bright mcp serve`)

```go
// internal/mcp/server.go — MCP tools are projected directly from catalog.All()
func (s *Server) Tools() []ToolDefinition {
	specs := s.catalog.All()
	out := make([]ToolDefinition, 0, len(specs))
	for _, spec := range specs {
		// Builds JSON Schema from spec.Params automatically
		...
	}
	return out
}
```

Verified automatically by `TestSurfaceParity` (`internal/archtest/architecture_test.go`).

### 1.4 Unidirectional Separation of Abstraction Levels

```mermaid
flowchart LR
    DOMAIN["domain (immutable values)"] --> STORE["store (SQLite WAL)"]
    DOMAIN --> CAT["catalog (ActionSpec data)"]
    DOMAIN --> KEY["keymap (Vim + minor modes)"]
    VT["vt (VT100 cell grid)"] --> MUX["mux (PTY multiplexer)"]
    VT --> RENDER["render (Mode-2026 framebuffer)"]
    STORE --> PIPE["pipeline (deterministic + AI)"]
    MUX --> PIPE
    STORE --> DISP["dispatch (single Execute gateway)"]
    CAT --> DISP
    MUX --> DISP
    PIPE --> DISP
    DISP --> CLI["cli"]
    DISP --> MCP["mcp (JSON-RPC 2.0)"]
    DISP --> APP["app (zero-lag TUI)"]
    RENDER --> APP
    KEY --> APP
```

### 1.5 Zero-Allocation, Off-Thread Rendering (Why It Doesn't Lag)
- `internal/render/screen.go` keeps two flat `[]vt.Cell` slices (`front` and `back`) and one pooled `bytes.Buffer`.
- Each frame diffs `back` vs `front`, writes only changed cells wrapped in DEC Mode 2026 Synchronized Output (`\x1b[?2026h` ... `\x1b[?2026l`), and flushes in **one `write(2)` syscall**.
- Benchmark on Apple M1 Max (`220×60` full screen): **`29,637 ns/op` (`0.03 ms`), `0 B/op`, `0 allocs/op`**.
- PTY readers run in per-pane goroutines reading 32KB chunks and coalescing redraws to a 60Hz tick; keypresses flush immediately in `< 1 ms`.

---

## 2. Database Schema (`internal/store/store.go`)

`bright` uses **three** SQLite tables in WAL mode (`journal_mode=WAL`, `synchronous=NORMAL`, `busy_timeout=5000`, `MaxOpenConns(1)`). Because every noun's fields live in `props_json` and noun schemas themselves are `kind='noun'` rows, **no schema migration is ever needed** to add new nouns or properties.

```sql
CREATE TABLE IF NOT EXISTS records (
	kind       TEXT NOT NULL,
	id         TEXT NOT NULL,
	props_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	epoch      INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (kind, id)
);
CREATE INDEX IF NOT EXISTS idx_records_kind_updated ON records(kind, updated_at DESC);

CREATE TABLE IF NOT EXISTS relations (
	from_kind  TEXT NOT NULL,
	from_id    TEXT NOT NULL,
	edge       TEXT NOT NULL,
	to_kind    TEXT NOT NULL,
	to_id      TEXT NOT NULL,
	meta_json  TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	PRIMARY KEY (from_kind, from_id, edge, to_kind, to_id)
);
CREATE INDEX IF NOT EXISTS idx_relations_to ON relations(to_kind, to_id, edge);

CREATE TABLE IF NOT EXISTS events (
	seq          INTEGER PRIMARY KEY AUTOINCREMENT,
	ts           TEXT NOT NULL,
	kind         TEXT NOT NULL,
	ref_kind     TEXT NOT NULL,
	ref_id       TEXT NOT NULL,
	payload_json TEXT NOT NULL DEFAULT '{}'
);
```

### How Relationships, Undo & Reactivity Work
- **Single-valued refs:** stored as properties (`parentId`, `taskId`, `paneId`, `pipelineId`).
- **Many-valued graph edges:** stored in `relations` (`task:task-01 -[tracks]-> pr:pr-142`, `run:run-tdd-3 -[executes]-> pipeline:pipe-tdd-7step`).
- **Event ledger & Undo:** every `Create`, `Patch`, `Delete`, `Relate`, `Unrelate` appends a JSON snapshot (`before`/`after`) to `events` inside the same SQLite transaction; `Store.Undo()` replays the inverse atomically.
- **Epoch reactivity:** every write atomically increments `Store.epoch` and notifies subscribers (`Store.Subscribe`) so UI caches and themes refresh off-thread immediately.

---

## 3. Feasibility & Architecture for Key Next Capabilities

### 3.1 File Handling (Reading & Watching JSON / Markdown Files) — **Easy (1–2 hours)**
Because `bright` already treats everything as `domain.Record` + `NounSchema`:
- **Read/import JSON or Markdown:** Add a small `internal/files` adapter + two catalog actions (`file.open`, `file.import_json`, `file.import_md`) that parse YAML frontmatter + Markdown body or JSON arrays into `document` / custom noun records, storing `sourcePath` and `mtime` as ordinary properties.
- **Live two-way sync / watching:** Run an off-thread file watcher (`fsnotify` or lightweight mtime poller) that calls `store.Upsert` on external file changes, which automatically increments `Store.Epoch()` and repaints the TUI with zero UI-loop blocking.
- **Markdown viewer:** Add a `minor.document` mode + scrollable Markdown renderer primitive inside `internal/render` (reusing `wrapText` and theme tokens).

### 3.2 Agent-Authored Custom UI Pages (`ui.page` / `ViewNode` JSON) — **Easy-to-Moderate (~Half a Day)**
- Right now the 7 pages are Go render functions (`drawFocusPage`, `drawFeedPage`, etc.) drawing straight onto `render.Screen`.
- To let agents create and customize their own live UIs via MCP/CLI:
  1. Register `page` as a first-class noun (`kind="page"`) whose `layout` property holds a pure-JSON `ViewNode` tree (`vstack`, `hstack`, `card`, `table`, `badge`, `markdown`, `vt_pane`, `query` bound to any noun kind!).
  2. Build **one** generic `drawViewNode(r render.Rect, node ViewNode, pal render.Palette)` interpreter (~250 lines) that renders any `page` record directly onto `render.Screen`.
  3. Expose `ui.create_page` and `ui.update_page` in `catalog/builtins.go` — instantly making them available to Claude, Codex, Antigravity, and OMP via MCP (`bright mcp serve`). Any `page` record edited in SQLite repaints live on the next frame!

### 3.3 External Extensions (Custom Nouns, Data & Executable Actions) — **Moderate (~1 Day)**
You nailed the exact distinction: **bindings are pure config**, whereas **actions need executable behavior**. In `bright`, external extensions cleanly plug in at three tiers:

| Extension Layer | How It Works | Needs Recompile? |
|---|---|---|
| **1. Nouns, Modes, Bindings, Themes** | Pure JSON/SQLite records (`noun`, `mode`, `binding`, `theme`) loaded on startup or via `~/.config/bright/extensions/*.json` | **No** |
| **2. Declarative / Shell / Composed Actions** | An `ActionSpec` with `Composes: [...]` (chains existing catalog actions) OR `ExecCommand: "gh pr diff {{id}}"` (template-interpolated command executed off-thread, JSON stdout parsed back into `Result`) | **No** |
| **3. External Process / MCP Extensions** | An extension manifest points to any local binary or MCP server (`stdio` JSON-RPC 2.0). On startup, `bright` calls `tools/list` on the extension, registers every tool straight into `catalog.Catalog` with a `remoteAdapter` handler, and forwards `Dispatcher.Execute` calls to `tools/call`! | **No** |

Because `Catalog` already accepts dynamic `Register(ActionSpec)` calls at runtime, an external extension written in **Go, Python, Rust, TypeScript, or Bash** can provide brand-new nouns (`linear_issue`, `figma_frame`, `k8s_pod`), custom Emacs minor modes, AND executable actions with full 5-surface parity (Keybindings + Palette + Help + CLI + MCP).

### 3.4 What Adding a New Action Looks Like Today (In Go)
1. **Declare metadata once** in `internal/catalog/builtins.go` (`ActionSpec` with `ID`, `Noun`, `Verb`, `Mode`, `DefaultKey`, `When`, `Params`).
2. **Implement behavior once** in `internal/dispatch/handlers.go` (or compose existing actions via `Composes` / `d.Execute(...)`).
3. **Done:** Keybindings, Palette (`:`), Inspector Top Actions, Footer hints, `?` Help, CLI (`bright <noun> <verb>`), and MCP (`tools/list` + `tools/call`) all wire themselves automatically.

---

## 4. What Sending Something to the Pipeline Does Today vs. Full 7-Step Flow

### What Happens Today (`internal/pipeline/engine.go`)
When you run a pipeline (`r` on `[5] Pipelines`, `p` on `[4] Tasks`, `./bright pipeline run --id <id>`, or MCP `pipeline.run`), `pipeline.Engine.Run` executes the pipeline's `steps[]` array sequentially off the UI thread and persists a live `run` record with `stepLogs[]` after every step:
- **`shell` step:** runs `sh -c <command>` in the pipeline's `cwd`, captures stdout/stderr + exit code deterministically.
- **`gate` step:** checks whether the prior step's output matches `expect`; halts the pipeline immediately on failure.
- **`record` step:** invokes any catalog action through `Dispatcher.Execute` (e.g., updates task status, logs a Feed turn, relates records).
- **`agent` step:** interpolates `{{lastOutput}}`, `{{taskId}}`, `{{pipelineTitle}}` into `step.Prompt`, spawns a real managed PTY pane (`claude`/`codex`/`antigravity`/`omp`) via `Multiplexer.Spawn`, links the pane to the task, and records it in the store.

### What's Needed to Make the Full 7-Step MTM TDD Pipeline Run Autonomously End-to-End (~1–2 Days)
`bright` already ships the **7-step schema, step prompts, deterministic runner, multi-task live matrix UI (`[5] Pipelines` in `--demo`), and real agent PTY spawning**. To make all 7 steps execute autonomously with full loop-backs like `mtm-next`, only 4 focused additions are needed in `internal/pipeline/engine.go`:
1. **Step completion handshake (`pipeline.submit_check`):** An MCP tool agents call with structured `StepCheck` JSON (`complete | incomplete | need_input`) so the engine waits for an `agent` step to finish before advancing (right now `agent` steps fire-and-advance after spawning the PTY).
2. **Contract lock verification (`VerifyContractLock`):** Record `contractSHA` after Step 2 (`Red TDD Contract`) and fail Step 4 (`Affected Tests & UX Gate`) if `git diff` touched any file in `lockedFiles[]`.
3. **Loop-back transitions (`loopBackTo`):** When Step 4 (`Gate`), Step 5 (`1-by-1 QA`), or Step 6 (`Arch Review`) returns `failed`/`revise`, automatically route back to Step 3 (`Hill-Climb Impl`) with the exact failure output (capped at 3 identical failures -> `need_input`).
4. **Worktree isolation & conflict matrix (`git worktree add` + `touchedFiles[]` intersection):** Give each task run its own git worktree and verify zero overlapping modified files before Step 7 (`Conflict-Safe Merge`).

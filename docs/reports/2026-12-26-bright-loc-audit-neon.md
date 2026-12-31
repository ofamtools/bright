# Mabuchii LOC Explosion, Consolidation & Library Extraction Audit (Neon)

> [!NOTE]
> **Original Prompt (`task-1dbc5f23`):**
>
> do a review of bright to see why the size of the codebase has exploded and what concepts and data can be extracted and what subsystems can be formed and what subsystems or packages can be extracted into separate reusable libraries to enable composition and return the size of bright's codebase back to a managable size (<40,000-60,000 LOC) without sacrificing functionality or behavior. have astra 6.3, opus 5.6, and neon all act as orchestrators to do their own necessary research and provide their own independant reports that include explanatons of intermediate steps, which design principles they would apply, why, before/after and pros/cons. have them use the following skills: `/data-and-contracts` `/data-first-design` `/consolidation-audit` `/principle-foundational-thinking`

- **Target:** Mabuchii `v0.3.135` (`/Users/unixsuperhero/proj/bright/loc-audit`)
- **Task / Lane:** `task-1dbc5f23` · `lane-8a075ca3` (Independent Orchestrator Audit — Gemini Neon)
- **Method:** Read-only whole-codebase audit across all 1,006 non-test Go files (**268,564 LOC**) and 527 test files (**102,865 LOC**), strictly applying `/data-and-contracts`, `/data-first-design`, `/consolidation-audit` (6 Lenses + 4-Criterion Consolidation Gate), `/principle-foundational-thinking`, and Mabuchii's Constitutional Laws.

---

## 1. Executive Verdict & Target LOC Budget

### Verdict

Mabuchii exploded **19.2× in 6 days** — from **13,969** non-test Go LOC (`v0.1.0`, Dec 20) to **268,564** non-test Go LOC (`v0.3.135`, Dec 26) — **not** because Mabuchii's feature set intrinsically requires 270k LOC of Go, but because **four compounding structural failures** turned every new screen, noun, harness, and satellite tool into copy-pasted imperative Go:

1. **The declarative `ViewNode` migration stopped halfway:** `internal/view/node.go:79-80` literally returns `"split" / "tabs" is not built yet`, leaving 50+ `internal/page/*` subpackages (**74,859 LOC, 27.9%**) hand-drawing cell coordinates (`1,108` raw `DrawText` calls) and duplicating split panes, trees, scroll loops, and detail drawers.
2. **Throwaway model bakeoff prototypes ship inside the core binary:** `internal/proto/*` (**33,357 LOC, 12.4%**) + its `app` host (**1,269 LOC**) embeds 4 models' in-memory UI bakeoffs with zero store/daemon coupling.
3. **Static data and CRUD boilerplate live as imperative Go:** **10,386 LOC** of `store/seed*.go` and `catalog/*_actions.go` hardcode static records/actions as Go struct literals (including **362 LOC of triple-pasted identical schemas** in `store/seed.go`), while **0 of 420** `ActionSpec` entries use `Composes`, forcing **24,050 LOC** of hand-coded `internal/dispatch` handlers.
4. **Seven reusable products grew inside `internal/`:** A full Markdown/Mermaid/headless-Chrome web server (`mdweb`, 8.3k LOC), dual git engines (`gittrack`+`gitwork`, 8.2k LOC), a zero-loss VT/PTY daemon (`vt`+`mux`+`daemon`, 9.2k LOC), dual system monitors (`sysmon`+`sysstats`, 3.1k LOC), a generic record-graph+catalog engine, a generic workflow engine (`pipeline`+`queue`+`scheduler`), and reusable TUI widgets/shell all live inside Mabuchii's monolith.

### Bottom-Line Target Budget (Zero Lost Functionality)

- **Mabuchii Core Repo Target:** **~48,100 non-test Go LOC** (**-82.1%** vs. 268,564; realistic envelope **44,000–54,000 LOC**, squarely inside the `<40k–60k` budget) + ~6,500–8,000 lines of embedded declarative JSON (`nouns`, `settings`, `modes`, `themes`, `harnesses`, `actions`, `bindings`, `views`, `rules`).
- **Extracted Reusable Libraries (`8` `o-*` Go modules):** **~58,608 non-test Go LOC** usable across Mabuchii, Matomeru, and future o-family tools.
- **External Prototype Tool (`mabuchii-prototypes`):** **33,357 LOC** decoupled from the default Mabuchii binary (zero loss of preview capability).
- **Net Real Go Code Eliminated (even counting all 8 extracted libraries):** **268,564 → 106,708 combined runtime Go LOC (-60.3%)**, driven by **~117,000 LOC** of true deduplication/declarative collapse, **~11,500 LOC** moved to `//go:embed` JSON data, and **33,357 LOC** of prototypes decoupled.

### Historical Growth Curve (`v0.1.0` → `v0.3.135`, Verified via `git ls-tree`)

| Tag | Date | Non-Test Files | Non-Test Go LOC | `page/*` Files | `proto/*` Files | Inflection Point |
|---|---|---:|---:|---:|---:|---|
| `v0.1.0` | 2026-12-20 | 31 | 13,969 | 0 | 0 | Initial core + TUI |
| `v0.3.0` | 2026-12-21 | 53 | 26,290 | 0 | 0 | Early daemon/mux/dispatch |
| `v0.3.19` | 2026-12-22 | 180 | 69,195 | 0 | 95 | **+30k LOC overnight** (`internal/proto` bakeoff merged) |
| `v0.3.39` | 2026-12-23 | 255 | 83,306 | 54 | 95 | `internal/page/*` split starts without `ViewNode` |
| `v0.3.58` | 2026-12-24 | 323 | 116,130 | 90 | 95 | Imperative page packages multiply |
| `v0.3.77` | 2026-12-25 | 445 | 154,672 | 108 | 110 | `mdweb`, `gitwork`, `pipeline` growth |
| `v0.3.116` | 2026-12-26 | 799 | 222,730 | 217 | 110 | Parallel agent waves add pages & `*_host.go` adapters |
| `v0.3.135` | 2026-12-26 | **1,006** | **268,564** | **246** | **110** | **19.2× `v0.1.0`** (+102,865 test LOC = 371,429 total) |

<!-- loc-chart:start -->
> **Graphs (5 views):** [Chart 1 · Historical Growth Curve (v0.1.0 → v0.3.135)](#chart-1-historical-growth-curve-v0-1-0-v0-3-135) — *Proportional Wall-Clock Time + Trend Fits · Growth Velocity (LOC Added per Hour) · Semi-Log Scale (Exponentiality Check) · Evenly-Spaced Version Tags (LOC) · File Count Explosion (Total, page/*, proto/*)*
<!-- loc-chart:end -->


### Exact Layer-by-Layer LOC Accounting (Current → Mabuchii Target + Libraries + Eliminated)

Every non-test Go file in `v0.3.135` is accounted for; columns satisfy `Current = Mabuchii Target + Extracted Libs + Eliminated/Data` exactly:

| Layer / Package Group | Current LOC | Mabuchii Target | Extracted Libs | Target Library | Eliminated / Data |
|---|---:|---:|---:|---|---:|
| `internal/page/*` (51 pkgs) | 74,859 | 9,900 | 5,800 | `o-tui/widgets` | +59,159 |
| `internal/proto/*` (bakeoffs) | 33,357 | 0 | 0 | `mabuchii-prototypes`* | +33,357 |
| `internal/app` (112 files) | 31,935 | 5,800 | 7,200 | `o-tui/shell` + `termui` | +18,935 |
| `internal/dispatch` (76 files) | 24,050 | 8,400 | 1,600 | `o-graph/dispatch` | +14,050 |
| `internal/domain` (85 files) | 18,175 | 6,600 | 1,200 | `o-graph/model` | +10,375 |
| `internal/store` (78 files) | 14,191 | 1,200 | 2,100 | `o-graph/sqlite` | +10,891 |
| `internal/pipeline` + `queue` + `scheduler` | 12,635 | 2,600 | 5,400 | `o-flow` + `o-git` | +4,635 |
| `internal/gittrack` + `gitwork` + `watch` + `ghcli` | 9,565 | 2,400 | 5,780 | `o-git` + `o-ghcli` | +1,385 |
| `internal/vt` + `mux` + `daemon` | 9,226 | 1,350 | 6,800 | `o-mux` | +1,076 |
| `internal/mdweb` + `internal/web` | 8,932 | 650 | 8,298 | `o-mdweb` | -16 |
| `internal/view` + `render` + `keymap` + `textedit` | 8,706 | 0 | 9,400 | `o-tui` (core + `view` v2) | -694 |
| `internal/signals` + `transcript` + `turntext` + `agenthook` + `topics` + `checker` | 7,096 | 3,600 | 1,650 | `o-agentio` | +1,846 |
| `internal/setup` + `buildinfo` + `coordination` | 4,629 | 2,750 | 460 | `o-textpatch` | +1,419 |
| `internal/catalog` (38 files) | 4,560 | 150 | 420 | `o-graph/catalog` | +3,990 |
| `internal/sysmon` + `internal/sysstats` | 3,068 | 100 | 2,500 | `o-sysmon` | +468 |
| `cmd/bright` + `internal/cli` + `internal/mcp` | 2,813 | 1,700 | 0 | Stays in Mabuchii | +1,113 |
| `internal/archtest` + `internal/shelltest` | 767 | 900 | 0 | Expanded gates in Mabuchii | -133 |
| **TOTAL (Non-Test Go LOC)** | **268,564** | **48,100** | **58,608** | **8 `o-*` libraries** | **+161,856** |

<!-- loc-chart:start -->
> **Graphs (3 views):** [Chart 2 · Layer-by-Layer LOC Accounting](#chart-2-layer-by-layer-loc-accounting) — *Full Layer Stack (Mabuchii + Libs + Eliminated) · Remaining Mabuchii Target LOC by Layer (48.1k) · Extracted Libs vs. Eliminated / Data by Layer*
<!-- loc-chart:end -->


*\*`mabuchii-prototypes` moves all 33,357 LOC out of Mabuchii's main module and binary into a standalone companion repo/tool (`mabuchii-proto`), keeping preview functionality intact.*

---

## 2. Why Mabuchii Exploded (Quantitative Root-Cause Diagnosis)

Seven verified structural root causes account for **>85% of the codebase bloat**:

### Root Cause 1 — Halted `ViewNode` Engine Forced 50+ Imperative Page Packages (74,859 LOC, 27.9%)
- `docs/designs/page-packages-design.md:205-208` migrated screens out of `internal/app` into `internal/page/*` *before* building collection-level `ViewNode` primitives.
- `internal/view/node.go:79-80` explicitly stubs out layout holders: `case n.show == "split" || n.show == "tabs": return ..., "%q is not built yet"`. Consequently, **only 1 of 50 pages (`show`) uses `view.For`**.
- **Measured duplication across all 50 `internal/page/*` subpackages:**
  - **1,108** raw `DrawText`/`DrawTruncated` calls across **48/50** packages; **348** manual `AddHit` mouse-rect calls across **35/50**; **932** local `case "<cmd>":` dispatch arms across **41/50**; **825** hardcoded `page.Key` entries across **34/50** (**16 pages set `KeysFirst: true`**, bypassing `internal/keymap`!).
  - **7 verbatim copies** of the exact `case w >= 150` responsive split switch (`asks/asks.go:109`, `bypane/draw.go:42`, `checkouts/trees.go:153`, `coordination/draw.go:46`, `nouns/draw.go:42`, `topics/draw.go:44`, `whatsnew/draw.go:43`).
  - **Verified verbatim tree duplication (`tasks` 11,564 LOC vs `checklists` 3,374 LOC):** Commit `ed53899` copied `tasks/{fold,outline_scroll,tree_layout}.go` into `checklists/` (+2,451 lines, **0.83 text similarity**, explicit comment *"mirroring internal/page/tasks/fold.go"* at `checklists/fold.go:53`); 8 minutes later commit `57afdf2` had to patch the same bugs in *both* packages.
  - **Four separate turn/conversation renderers** over the same `turn` records (`talk` 889L, `feed/turns.go` 502L, `agents/noise_free.go` 918L, `tasks/hub_threads.go` 783L = **3,092 LOC**).
  - **Superseded pages & multi-prototype renderers left alive in production:** `questions` (1,845 LOC beside `asks` 1,489), legacy `pipelines` (~926 LOC beside `runs` 3,726), and **5 live-switchable prototypes inside production `internal/page/files`** (`files.go:22-26`, 2,803 LOC — violating "One Renderer Per Surface").
  - **Dialog RPC hack:** `internal/page/form/form.go:75-92` smuggles dialog mutations through synthetic records (`Kind: "__form_set__"`, `"__form_err__"`, `"__dropdown_push__"`) because `page.Intent` lacks typed dialog commands.

### Root Cause 2 — 33,357 LOC of In-Memory Design Bakeoffs Compiled Into the Main Binary (12.4%)
- `internal/proto/{opus,neon,fable,astra}` (**33,357 LOC**, 110 files) + 3 `internal/app` host files (`prototype_shelf.go` 661, `draw_prototypes.go` 478, `pages_prototypes.go` 130 = **1,269 LOC**) ship four parallel mock-world mini-frameworks inside `mabu`.
- Inside `internal/proto`, the 4 model authors re-invented **4,533 LOC** of duplicate clipped-canvas/wrap/fuzzy helpers (`opus/kit_canvas.go`, `neon/draw.go`, `fable/kit.go`, `astra/sets.go`) plus a 221-LOC `filePickerShowcase` (`prototype_shelf.go:445-661`) duplicating live `internal/page/files`.
- `internal/archtest/proto_boundary_test.go:13-43` already guarantees **zero** store/daemon/domain/I/O coupling — only 3 files in `internal/app` import `internal/proto`.

### Root Cause 3 — Static Data Encoded as 10,386 LOC of Go Struct Literals + Triple-Pasted Schemas
- **43.7% of `internal/store` (6,203 / 14,191 LOC)** is static seed data and ad-hoc migrations across `seed.go` (3,304 LOC) + **33 separate `seed_*.go` files** (2,468 LOC) + `demo.go` (292 LOC).
- **Verified copy-paste bug:** In `internal/store/seed.go`, the exact 8-noun schema block (`prompt`, `verb`, `rule`, `filter_mode`, `attachment`, `scope`, `repo`, `worktree` — 181 LOC) is **pasted three identical times** at `seed.go:762-942`, `seed.go:982-1162`, and `seed.go:1201-1381` (**362 wasted LOC**, masked because `ensure()` skips existing IDs).
- **91.7% of `internal/catalog` (4,183 / 4,560 LOC)** is static Go literals (`builtins.go` 2,377 + 31 `*_actions.go` 1,559 + `bindings.go` / `project_colors.go`).
- **Bypassed existing loaders (Lens 6):** `store/builtin_records.go:14-52` (`//go:embed builtin_records/*.json`) is used by only **1 file** (`trusted_folders.json`), and `catalog/views.go` (`//go:embed views/*.json`) already works for 19 views — yet 10k+ LOC of Go literals bypass both.

### Root Cause 4 — Universal Record Graph Undercut by Imperative CRUD Dispatch & Side-Channel Tables (60,976 LOC)
- Mabuchii's 3-table universal graph (`records`, `relations`, `events`) and `ActionSpec` catalog are fundamentally clean, yet:
  - **0 of 420 `ActionSpec` definitions use `Composes`**, forcing **331 imperative action cases** across `internal/dispatch` (24,050 LOC, 76 files), of which **108 cases (~33%)** are repetitive per-noun CRUD, enum-cycling, property-opening, and edge-sync boilerplate.
  - Because `Store` lacks declarative lifecycle hooks, handlers inconsistently call `applyInheritedProjects` and `patchWithRules` — `handlers_elements.go:116,161,173,209` and `handlers_workspace.go:208` bypass the rule engine via raw `store.Patch`, while `task.cycle_status` (`handlers_tasks.go:91`) hardcodes `{"todo","in_progress","review","done"}` instead of reading `noun:task`.
  - **10 side-channel SQLite tables** (`store.go:177` — `ai_calls`, `summary_calls`, `topic_sorts`, `topic_calls`, `history_runs`, `source_reads`, `source_details`, `message_okays`, `message_checks`, `record_signals`) bypass `records`, `Undo`, `Mirror`, and `Show` inspection (7 of them are ordinary telemetry/state violating Constitutional Law #1).
  - **`internal/domain` (18,175 LOC, 85 files)** became a 29-importer grab bag: only **20.8% (3,772 LOC)** is generic graph/query domain; **79.2%** mixes `os/exec` I/O (`provider_usage.go` **1,403 LOC**, exceeding the 1,000-LOC cap), UI chrome (`page_order.go` 763, `status_indicators.go` 563), 4 overlapping lane models with drifted status sets, and **3,459 LOC across 5 summary files** with 5 parallel input structs (`summary_report.go:31,406-449`).

### Root Cause 5 — `internal/app` Monolith Gluing 39 Pages With Giant Switches & Host Pollers (31,935 LOC)
- `internal/app` (112 files) holds **7,549 LOC across 43 host/adapter files** (24 per-page `*_host.go` pollers), **7,534 LOC** of action/picker/modal intercepts duplicating `forms.go` and `dispatch`, and **5,450 LOC** of reusable terminal/mux/clipboard/companion-spawn infrastructure (`copy_mode.go` 986, `clipboard.go` 941, `pane_archive.go` 811, `term_viewports.go` 602).
- **Giant hardcoded switches:** `app_dispatch.go:20` (**89 cases**, incl. 22 redundant `ui.page.*` actions), `app_actions.go:70` (**57 cases**), `page_host.go:374` (**40 `Effect` cases**), `page_host.go:859` (**34 noun-kind `cachedRecords` cases** backed by 33 separate `dataCache` struct fields at `state.go:84-142` that panic on new nouns!), `scope.go:415` (**25 page cases** — the 7th parallel page registry, drifting from `page_host.go`'s 39 pages and `catalog`'s 27 enum entries).
- **Business logic trapped in `app` (unavailable to CLI/MCP):** `pane_archive.go:453-811` (358 LOC of companion shell/editor CWD resolution), `clipboard.go:445-941` (attachment hashing/storage), and `app_actions.go:292-369` (78 LOC of `record.paste` task/today cloning).

### Root Cause 6 — 6-Way AI Harness Fragmentation & Multi-Subsystem Monoliths (`pipeline`, `signals`, `daemon`)
- **AI Harness config (`claude`, `codex`, `antigravity`, `omp`, `gemini`) is fragmented across 6 packages** (`mux/harness.go`, `mux/keyboard.go`, `agenthook/send.go`, `signals/hook_*.go`, `transcript/formats.go`+`steps.go`, `setup/{hooks,setup,trust_lists}.go`) — causing live drift (`gemini` missing from `mux` & `transcript/formats`; `omp` missing from `setup` & `transcript/steps`; 3 drifted tool-name edit/shell switches).
- **`internal/pipeline` (10,903 LOC, 41 files)** fuses **7 subsystems** including **2,527 LOC of misplaced git worktree/commit/cleanup plumbing** (`commit_files.go`, `step_commit.go`, `cleanup.go`, `worktree.go`), a **715-LOC POSIX shell lexer** (`shell_text.go`+`shell_code.go`), and **377 LOC of UI composer data** (`composer.go`), plus 3 legacy step-loading formats (`steps.go:42-83`) and 2 parallel template syntaxes (`expand.go:16-39`).
- **`internal/signals` (4,435 LOC)** welds artifact regex scraping (**2,124 LOC**, duplicating `domain.ResolveProjects` across 300 LOC in `prompt_artifacts.go:200-520`) onto a turn-lifecycle FSM (**2,311 LOC**) that competes with `turntext` (488L) and `daemon/turn_text.go` (59L) as **3 unsynchronized writers** to `turn` records.
- **Byte-for-byte duplicate codec:** `daemon/protocol.go:114-148` duplicates `vt/state.go:44-80` (`EncodeCells`/`DecodeCells`) even though `daemon` imports `vt`.

### Root Cause 7 — Satellite Products Grown Inside `internal/` + `archtest` Blind Spots
- **Three full products live inside `internal/`:**
  - `internal/mdweb` (**8,298 Go LOC + 2,869 JS/CSS**, **0 Mabuchii imports**) bundles a custom span-patching Markdown parser (998L), doc/index HTTP+SSE server (3,109L), and a **2,699-LOC multi-strategy reverse proxy + headless Chrome CDP hydrator** (`proxy_headless.go` 698L + 16-listener loopback pool).
  - `internal/gittrack` (5,528L) + `internal/gitwork` (2,700L) implement **4 separate git subprocess runners**, **3 `git status` parsers**, and **2 `worktree list` parsers** (`gittrack` omits `-z`, breaking on escaped paths; lacks `gitwork`'s `Setsid` process-group kill).
  - `internal/sysmon` (2,221L) + `internal/sysstats` (847L) run **3 concurrent `ps -A` parsers** with conflicting "is Mabuchii process" rules and hardcode `const AlwaysKept = "/Volumes/yaba"` (`sysmon/look.go:72`).
- **`internal/archtest` unintended side effects & blind spots:**
  - Per-file `<1,000` LOC cap without package caps drove **"Hydra Splitting"**: **25 files cluster at 800–999 LOC** (`page_host.go` 999, `mdweb/parser.go` 998, `copy_mode.go` 986) while packages grew to 31.9k (`app`), 24.1k (`dispatch`), and 11.6k (`page/tasks`).
  - `CheckPrivateAccess` forced **498 pure 1-line getter methods** (`1,173` total 1-line return methods) on internal DTOs instead of cohesive domain interfaces.
  - **5 non-test production files import `"testing"`** (`web/server.go:182`, `watch/github/github.go:98`, `app/sysstats_bar.go:186`, `dispatch/handlers.go:266`, `dispatch/summary_service.go:164`), leaking `-test.*` flags into the shipped binary.
  - `TestNoBindingClashes` (`architecture_test.go:132-133`) hardcodes only 9 pages & 16 kinds, blind to ~40 newer pages.

---

## 3. Design Principles Applied & Why

| Principle / Skill | Core Mandate | How It Drives Mabuchii's Specific Boundaries |
|---|---|---|
| **`/data-and-contracts`** | Map driving data shapes, invocation surfaces, and modification seams; turn rigid `switch`/code seams into explicit data contracts. | Replaced 7 parallel page registries with one `PageDescriptor` table; replaced 6-way harness switches with one `HarnessManifest` schema; replaced 28-clause `Dispatcher.execute()` UI `if`-chain with `ActionSpec.Surface`; replaced 10,386 LOC of Go seed/catalog literals with `//go:embed` JSON loaded through one validated pipeline. |
| **`/data-first-design`** | *Model the thing* (not procedural services); *one instance, many answers*; *preserve information as a unit*; *separate application mechanics from business specifics*; *expose atomic capabilities for unrestricted composition*. | Collapsed 5 procedural `Build*SummaryReport` pipelines (`3,459 LOC`) into one `SummarySubject` value object answering `Outline()`, `Markdown()`, `PromptContext()`, `Links()`. Unified 4 drifted lane structs into one `LaneForest`. Separated generic TUI/graph/workflow mechanics (`o-tui`, `o-graph`, `o-flow`) from Mabuchii business definitions (tasks, lanes, reviews, harnesses). Rejected mechanical 1-line getters in `archtest` in favor of meaningful domain queries. |
| **`/consolidation-audit`** | Classify duplication across **6 Lenses** (Parallel Data, Divergent Contracts, Drifted Mechanics, Fragmented Config, Duplicated Glue, Partial/Bypassed Abstractions) and enforce the **4-Criterion Consolidation Gate** (Shared Invariant, Declarative Variation Axis, Net Simplification, Convergence Over Invention). | Drove **convergence onto existing bypassed primitives** (`store/builtin_records.go`, `catalog/views.go`, `internal/view`, `internal/page/form`, `vt.EncodeCells`, `domain.ResolveProjects`, `backgroundRead[T]`) rather than inventing standard `#N+1`. Explicitly rejected false abstractions (see **Do Not Merge** table below). |
| **`/principle-foundational-thinking`** | *Get the core data structures right first so downstream code becomes obvious*; isolate concurrent shared state; scaffold/subtract before adding. | Made `ViewNode` v2 (`split`, `tabs`, `list`, `table`, `stops`, `embed`, `property`), `map[string][]Record` cache, single-writer `turns` coordinator, and `o-graph` lifecycle hooks the **first** foundational phases — because getting those shapes right deletes ~80k LOC downstream without clever code. |
| **Constitutional Laws & Single-System Model** | Complete Transparency (zero hidden concepts/tables); Enabling Principle (no arbitrary allowlists/restrictions); Instances Are Data, Code Is Only the System; One `Property` Presenter; One Reusable `Modal`; One Renderer Per Surface. | Eliminated 7 telemetry side-channel SQL tables in favor of inspectable `records`; removed `isContextAttachableKind` allowlist (`handlers_projects.go:267`); deleted superseded pages (`questions`, legacy `pipelines`) and collapsed `files` 5→1 renderer; unified `value`/`form`/`result`/`config`/`whatsnew` onto one `(Property, value)` presenter; unified 5 legacy overlays + 7 paired modals into one reusable `ModalFrame`. |

### Explicit Consolidation Gate Rejections (**Do Not Merge**)

Passing every candidate through the 4-criterion gate prevents premature abstractions that increase cognitive load:

| Candidate Pair | Gate Criterion Failed | Why They Must Stay Separate |
|---|---|---|
| **`vt` (1.8k) + `mux` (3.6k)** | Gate #3 (Blast Radius) | `vt` is imported by **59 packages** (52 UI pages) purely for `Cell`/`Snapshot` value types with zero OS deps; merging `mux` would drag `creack/pty` and `x/sys/unix` into every UI package. Keep separate subpackages (`o-mux/vt` vs `o-mux/pty`). |
| **`agenthook` (118L) + `signals` (4.4k)** | Gate #1 (Hard SLA Invariant) | `agenthook` is invoked synchronously by external agent hooks and must finish in <10ms with **zero SQLite/store imports**. Keep as a standalone zero-DB CLI shim in `o-agentio/hookclient`. |
| **`scheduler` + `queue` + `pipeline`** | Gate #1 (Lifecycle Invariant) | Wall-clock cron/Pomodoro trigger vs. batching release-train gate vs. multi-step executor. Keep as 3 cooperating packages inside `o-flow`; fix `scheduler`'s 1s `store.List` storm and enrich `pipeline.Follower` so `queue` stops duplicating `runBook`. |
| **`branches` 2D Commit Graph (1.8k) + `OutlineTree`** | Gate #1 & #2 (Data Axis) | 2D topological DAG lane routing and dot-rail drawing have zero shared invariant with 1D hierarchical trees (`tasks`/`checklists`). Keep the DAG engine custom; share only its split/filelist/commitlist chrome. |
| **`agents` Live PTY Tiling / `sandbox` Key Debugger / `replay` Sequencer / `composer`** | Gate #1 & #2 | Live PTY sizing, raw key-protocol tracing, timed playback, and tokenized prompt composition have genuinely distinct invariants. Keep their cores custom while sharing `SplitPane`/`PaneDock`/`TurnFeed` (and move `replay/storage.go` out of `internal/page/`). |
| **`watch`/`watch/github` + `o-git`** | Gate #1 | External REST/GraphQL API polling with rate-limit backoff vs. local git repository operations. Keep separate. |
| **`topics` (417L) + `checker` (302L)** | Gate #1 & #2 | Conversational topic taxonomy vs. adversarial safety gating. Share only a tiny CLI-envelope + secret-redaction helper (`-50 LOC`). |
| **`record_signals` & `message_okays`/`message_checks` into `records`** | Gate #1 (Security & Churn Boundary) | `record_signals` is a high-churn WAL pub/sub ring; `message_okays`/`message_checks` enforce tamper-resistance so agents cannot self-approve messages via `record.set`. Keep isolated from agent-writable `records`. |
| **`pipeline/shell_text.go` (715L) collapsed into regex escaping** | Gate #1 (Security Invariant) | Full POSIX shell quoting/heredoc/arithmetic injection guard cannot be replaced by regexes. Extract intact into `o-flow/shguard` (zero Mabuchii deps). |
| **`cmd/bright` bootstrap (`hook`, `daemon serve`, `release`) into `internal/cli`** | Gate #1 | Must run sub-millisecond or offline without opening SQLite. Keep thin bootstrap in `cmd/bright`; move only `web.go` (548L) to `internal/web` and `turns.go` to catalog. |

---

## 4. Concepts & Data to Extract (Imperative Code → Declarative Data / Contracts)

### 4.1 Seeded Records, Catalog Actions & Bindings (`-9,517 Go LOC`)
- **Before (`internal/store/seed.go:503-3304` + 33 `seed_*.go` = 5,772 LOC; `internal/catalog/builtins.go` + 31 `*_actions.go` = 3,936 LOC):** Verbose Go struct literals (with 362 LOC of triple-pasted schemas in `seed.go`), diverging from `store/builtins.go:63-66`.
- **After (`//go:embed` JSON using existing `store/builtin_records.go` + `catalog/views.go` pattern):**
  ```json
  // internal/catalog/data/actions/elements.json
  {
    "id": "slack.promote_task",
    "noun": "slack", "verb": "promote_task", "surface": "backend",
    "params": [{ "name": "id", "kind": "ref", "targetKind": "slack", "required": true }],
    "composes": [
      { "action": "task.create", "args": { "title": "$record.title", "body": "$record.text" }, "as": "t" },
      { "action": "relation.add", "args": { "from": "$record.ref", "edge": "promoted_to", "to": "$t.ref" } }
    ]
  }
  ```
- **Pros:** Deletes ~9.5k Go LOC immediately; makes every built-in noun, setting, mode, theme, action, and binding inspectable and identical in format to user/MCP records (Constitutional Law #3); activates `ActionSpec.Composes` (currently 0/420!).
- **Cons:** Moves compile-time typo detection to `archtest` JSON schema validation (`DisallowUnknownFields()` already exists in `builtin_records.go:38`, plus strict param/ref validation tests).

### 4.2 Declarative Page Layouts (`ViewNode` v2, `-40,000+ Go LOC`)
- **Before (`internal/page/nouns/` — 4 files, 2,183 LOC):** 17-field `Page` struct, 20 `KeysFirst` keys, 100-line `case w >= 150` split layout, `placePageBadges`, and 533 lines of `DrawText`/`FillRect`/`AddHit` boilerplate — repeated across `bypane` (2,216), `whatsnew` (1,895), `result` (1,708), `prompts` (1,583), `asks` (1,489), `helpers` (992), `topics` (922), `system` (634), `config` (563), `coordination` (556), `schedules` (256), `data` (2,106).
- **After (`internal/catalog/views/nouns.page.json` ≈ 55 lines JSON + ~150 LOC Go):**
  ```json
  {
    "id": "nouns.page", "shape": "page",
    "layout": {
      "show": "split", "style": { "leftMin": 24, "leftMax": 44, "collapseBelow": 60 },
      "left": {
        "name": "nouns", "show": "list", "search": true, "each": { "of": "schemas" },
        "row": [
          { "show": "glyph" },
          { "show": "text", "value": "kind", "style": { "bold": true, "width": -1 } },
          { "show": "count", "value": "@count", "style": { "align": "right", "width": 5 } }
        ]
      },
      "right": {
        "show": "stops", "bind": "$left.focused",
        "parts": [
          { "name": "props", "show": "section", "text": "PROPERTIES",
            "each": { "of": "properties", "only": ["icon","color","opensOn","mode","tailor"] },
            "row": { "show": "property", "editable": true } },
          { "name": "pages", "show": "section", "text": "PAGES",
            "each": { "of": "nounPages" }, "row": { "show": "badges" } },
          { "name": "actions", "show": "section", "text": "ACTIONS & BINDINGS",
            "each": { "of": "nounActions" }, "filterChips": ["all","normal","minor"],
            "row": { "use": "action.row" } }
        ]
      }
    }
  }
  ```
- **Pros:** Collapses 25+ master-detail/board pages by 80–95%; fixes focus/scroll/hit-zone/star-gutter/Esc-key drift in one place; makes every built-in page user-customizable via `ui.page` (Constitutional Law #3).
- **Cons:** Designing `ViewNode` v2's reactive bindings (`$left.focused`, filter chips, stop navigation, action triggers) requires disciplined schema design up front so it never degenerates into a Turing-complete JSON programming language (keep custom interactive widgets like `OutlineTree`, `BranchesGraph`, `AgentsTiles` in Go).

### 4.3 Unified Declarative Harness Manifest (`-900 to -1,300 Go LOC`)
- **Before:** 6 separate Go packages hardcode `claude`/`codex`/`antigravity`/`omp`/`gemini` (`mux/harness.go`, `mux/keyboard.go`, `agenthook/send.go`, `signals/hook_*.go`, `transcript/formats.go`+`steps.go`, `setup/{hooks,setup,trust_lists}.go`) with drifted tool lists and 3 different edit/shell tool-name switches.
- **After (`harnesses.json` / `kind:"harness"` records):** Single manifest per harness declaring `{id, aliases, binary, launch{interactiveArgs, batchArgs, modelArgs, initialPromptFlag}, keyboard{kittyMain, modify}, hooks{configPath, format, events, eventMap, detachedEnv}, transcript{glob, sessionRule, format, subagentDir}, trust{configPath, format, keyPath}, skillDirs, instructionFiles, toolCategories{edit, shell, ask}}`.
- **Pros:** Adding a new AI CLI (e.g., `opencode` or `gemini` parity) becomes 1 JSON block instead of editing 6 Go packages; eliminates all 3 tool-name drift bugs and `summary.go:101` hardcoded argv switches.
- **Cons:** Non-trivial JSONL transcript parsers (`claude`, `codex`, `antigravity`, `omp`) still need pluggable Go parser adapters keyed by `transcript.format`, while paths, globs, session regexes, and tool-category maps are 100% data.

### 4.4 Schema-Driven CRUD / Enum-Cycle / Picker Dispatch + Policy Data (`-4,200 Go LOC`)
- **Before:** 108 imperative CRUD/cycle/open/sync cases in `dispatch/handlers_*.go`; 57 pre-dispatch picker intercepts in `app/app_actions.go:70`; 28-clause UI action `if`-chain in `dispatch/dispatcher.go:233`; hardcoded `"topic.sort_older"` in `cmd/bright/no_writes.go:30`; hardcoded `josh|joshua` in `checker/rules.go:135`; hardcoded `"/Volumes/yaba"` in `sysmon/look.go:72`; 254 LOC of Markdown prose in `setup/skill.go`; custom line-DSL string in `domain/page_order.go` (1,726 LOC across 4 files).
- **After:**
  - `ActionSpec` gains declarative fields: `Surface` (`ui|backend|hybrid`), `ReadOnly`, `AcceptsExtraProps`, `PromptMode` (`picker|form|none`), `Handler` (`crud.list|create|patch|cycle_enum|open_prop|sync_edge`).
  - `checker_rules.json` (with `ownerAliases` from user settings), `terminal_rules.json` (shared idle/needs-input/chrome rules between `mux` and `signals`), `sysmon` `KeepPaths` setting, `//go:embed skill.md`, and structured `[]PageSlot` JSON for page order.
- **Pros:** Eliminates rule-engine bypass bugs, removes personal PII/paths from source, makes CLI/MCP/TUI behavior 100% consistent, and shrinks `app_actions.go` (790→~250L) and `dispatch` (-3.2k LOC).
- **Cons:** Requires one-time DB migration for legacy `ui.page_order` text format and legacy pipeline inline `steps`.

---

## 5. Cohesive Subsystems to Form (Mabuchii Internal Architecture)

After extracting reusable mechanics into libraries, Mabuchii's internal architecture compresses from **39 tangled packages (268k LOC)** into **7 crisp, cohesive Mabuchii-specific subsystems (~48.1k LOC)**:

| # | Internal Subsystem | Target LOC | Single Responsibility & Core Contracts | Replaces / Absorbs |
|---|---|---:|---|---|
| **1** | **Mabuchii Shell & CLI/MCP/Web Entry** (`cmd/bright`, `internal/cli`, `internal/mcp`, `internal/web`, `internal/app`) | **~8,150** | Thin composition root wiring `o-tui/shell`, `o-graph`, `o-mux`, `o-flow`, and `o-mdweb`. Owns single `PageRegistry` (`PageDescriptor`), map-backed `RecordCache` (`map[string][]Record`), `mcp` JSON-RPC gateway (274L, unchanged), catalog-driven CLI, and Mabuchii's `/api/*` web dashboard. | `cmd/bright` (1.4k→650), `cli` (1.2k→750), `web` (634+548 `cmd/web.go`→650), `app` (31.9k→5.8k); deletes `app/*_host.go` sprawl, 5 legacy overlays, and `proto` host. |
| **2** | **Mabuchii Workspace Pages** (`internal/page/*`) | **~9,900** | Only truly bespoke Mabuchii page cores (`tasks` 1.6k, `checklists` 450, `branches` DAG 1.8k, `agents` PTY tiling 800, `replay` playback 900, `sandbox` 700, `files` 800) + thin action/query adapters (~2.85k) for the ~25 declarative `ViewNode` v2 pages. | 51 `internal/page/*` pkgs (74.9k→9.9k); deletes superseded `questions` & legacy `pipelines`; collapses `files` 5→1. |
| **3** | **Mabuchii Schema, Store Adapter & Catalog Bundle** (`internal/store`, `internal/catalog`) | **~1,350** | Registers Mabuchii lifecycle hooks (`task`, `pane`, `turn`, `noun`) onto `o-graph/sqlite`, embeds Mabuchii's JSON `builtin_records/*.json` + `actions/*.json` + `views/*.json` + `bindings.json`, and keeps the tamper-isolated `message_okays`/`message_checks` security table. | `store` (14.2k→1.2k), `catalog` (4.6k→150). |
| **4** | **Mabuchii Domain Value Objects** (`internal/domain`) | **~6,600** | Pure, zero-I/O Mabuchii domain models answering rich queries: unified `LaneForest`/`Lane`, `Outliner` (indent/outdent patch calculator), unified `SummarySubject`, `WorkBoard`, `CommitGraph`/`Pulls`, `QuestionBatch`, `Topic`, `OffLimits`/`CommandWords`, `ProjectResolve`. | `domain` (18.2k→6.6k); expels `provider_usage.go` I/O & UI chrome (`page_order`, `status_indicators`). |
| **5** | **Mabuchii Domain Dispatch** (`internal/dispatch`) | **~8,400** | Only real Mabuchii side-effect/orchestration handlers: pane/companion spawn (`pane_archive.go` moved here!), git/worktree/branch/PR actions, pipeline/queue/coordination triggers, `shell_runner`, `project_context`, and thin `extension` adapter. Zero CRUD boilerplate; zero goroutine workers. | `dispatch` (24.1k→8.4k). |
| **6** | **Mabuchii Agent Orchestration & Observability** (`internal/pipeline` [agent steps], `internal/turns`, `internal/signals`, `internal/coordination`, `internal/workers`, `internal/daemon`, `internal/setup`, `internal/buildinfo`) | **~10,600** | Mabuchii-specific agent choreography (`step_agent`, `fresh_agent`, `check_in`, `what_was_read`, `handoff`, `artifacts`), **single-writer `turns` coordinator** (absorbing `turntext` + `signals/turn_*` + `daemon/turn_text.go`), pure artifact `signals`, `coordination` board, unified headless `aiworker` (`turnSummarizer`, `topicSorter`, `messageChecker`, `summary`, `checker`, `topics`), thin Mabuchii `daemon` host (1.15k), `setup`, and `buildinfo`. | `pipeline` agent core (2.6k), `turns`+`signals`+`coordination`+`workers` (5.2k), `daemon`+`setup`+`buildinfo` (2.8k). |
| **7** | **Mabuchii External Integrations & Architectural Gates** (`internal/gittrack`, `internal/watch`, `internal/providerusage`, `internal/archtest`) | **~3,300** | Thin `gittrack` store-reconciler adapter (1.45k) over `o-git`, generalized `watch`+`watch/github` (950), `providerusage` CLI/FS collectors moved out of `domain` (500), and upgraded `archtest` structural gates (900). | `gittrack` adapter (1.45k), `watch` (950), `providerusage` (500), `archtest` (900). |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 3 · 7 Cohesive Internal Subsystems](#chart-3-7-cohesive-internal-subsystems) — *Target LOC per Internal Subsystem (~48.1k Total)*
<!-- loc-chart:end -->


### Upgraded `internal/archtest` Gates to Lock In the New Size Permanently
1. **`TestPackageLOCAndFileBudgets`:** Per-package non-test LOC & file-count ceilings with shrinking ratchets (eliminates Hydra Splitting).
2. **`TestDependencyDAG`:** Enforces strict acyclic layer boundaries (`app` never writes `store`; `domain` has zero `os/exec`/`os.Open`; `dispatch` never imports `app`/`page`).
3. **`TestNoProductionTestingImport`:** Bans `import "testing"` in all non-`_test.go` files (fixes 5 live leaks).
4. **`TestCanonicalSubprocessOwners`:** Only `o-git` runs `git`, only `o-ghcli` runs `gh`, only `o-sysmon` runs `ps`/`lsof` — mechanically preventing future runner forks.
5. **`TestDeclarativeViewRatchet`:** Ratchets raw `render.Screen.DrawText` calls inside `internal/page/*` down toward zero for non-custom pages.
6. **Dynamic `TestNoBindingClashes` & `TestNoHardcodedMachinePaths`:** Auto-discovers all registered pages/nouns (fixing the 9-page blind spot) and bans `/Volumes/`, `/Users/`, `/home/` literals in Go code.
7. **Refined `CheckPrivateAccess`:** Auto-detects stateful structs (holding `sync.*`, `atomic.*`, `chan`, `*sql.DB`, `*http.Server`) while exempting pure immutable package-private DTOs — eliminating the incentive to write 498 trivial 1-line getters.

---

## 6. Reusable Libraries to Extract (External Composition for the o-Family)

Eight standalone, zero-Mabuchii-domain Go libraries (~58.6k LOC total) turn Mabuchii into a clean, composable shell and unlock instant reuse across **Matomeru (`mtm`), Ochazuke, Oden, Nabe, and future `o-*` tools**:

```mermaid
flowchart TD
    Mabuchii["Mabuchii App (~48.1k LOC)"]
    MTM["Matomeru / Future o-* Apps"]
    Proto["mabuchii-prototypes (33.4k, external tool)"]

    Mabuchii --> OTUI["o-tui (~22.4k)<br/>render · keymap · textedit · view v2 · widgets · shell"]
    Mabuchii --> OGraph["o-graph (~5.3k)<br/>model · sqlite · catalog · dispatch"]
    Mabuchii --> OMux["o-mux (~6.8k)<br/>vt · pty · tui-guard · rpc-upgrade"]
    Mabuchii --> OFlow["o-flow (~5.4k)<br/>sequence · answers · queue · scheduler · shguard"]
    Mabuchii --> OMDWeb["o-mdweb (~8.3k)<br/>parser · patcher · server · sideproxy"]
    Mabuchii --> OGit["o-git (~5.8k)<br/>repo · worktree · keep · merge · trace · ghcli"]
    Mabuchii --> OSysmon["o-sysmon (~2.5k)<br/>probe (Mach/proc/ps) · advisor"]
    Mabuchii --> OAgentIO["o-agentio (~2.1k)<br/>harness · transcript · hookclient · textpatch"]

    MTM --> OTUI
    MTM --> OGraph
    MTM --> OMux
    MTM --> OAgentIO
    Proto --> OTUI
    Proto --> OMux

    OTUI --> OMux
    OTUI --> OGraph
    OFlow --> OGraph
    OFlow --> OMux
```

### Detailed Library Specifications

| # | Library | Extracted LOC | Subpackages & Public Contracts | Dependencies | Mabuchii Adapter Left |
|---|---|---:|---|---|---:|
| **1** | **`o-tui`** | **~22,400** | `render` (`Screen`, `Palette`, `HitZone`, `Dots`), `keymap` (`Resolver`, `ContextChain`, minor modes `split`/`drill`/`outline`), `textedit` (`Buffer`), `view` (**`ViewNode` v2**: `split`, `tabs`, `list`, `table`, `stops`, `badges`, `embed`, `property`), `widgets` (`OutlineTree`, `ListView`, `TableView`, `SplitPane`, `DrillStack`, `PropertyPresenter`, `Form`, `Picker`, `Confirm`, `Input`, `TurnFeed`, `PaneDock`, `ModalFrame`, `Composer`, `FileList`, `CommitList`), `shell` (`PageHost`, `Poller`, `Chrome`/tabs/pins, `TermUI` `CopyMode` + `ViewportManager`, `Clipboard`). | `o-mux/vt`, `o-graph/model`, `o-graph/catalog` | ~5.8k (`app`) + ~9.9k (`page/*`) |
| **2** | **`o-mdweb`** | **~8,298** | `mdweb` (`Parser` -> `DocumentIR` with UTF-8 `SourceSpan`, surgical `Patcher`, `Handler` HTTP/SSE doc/file/index server parameterized by `Config{AppName, ConfigDir, DataDir}`), optional `sideproxy` plugin (`http.Handler` for sandbox/reverse/headless-Chrome CDP). | **Stdlib only** (0 Mabuchii deps!) | ~650 (`internal/web`) |
| **3** | **`o-mux`** | **~6,800** | `vt` (`Terminal`, `Snapshot`, `Cell`, `EncodeCells`/`DecodeCells`), `pty` (`Multiplexer`, `Backend`, `SpawnSpec{Meta, Env}`, `BeforeStart`, `ExportForUpgrade`/`AdoptFromUpgrade`), `tui` (`BoxGuard` parameterized by `PromptChromeSpec`), `rpc` (Unix-socket JSON-line `Server.Handle(method, fn)`, `Client`, zero-loss `syscall.Exec` FD handoff). | `go-runewidth`, `creack/pty`, `x/sys/unix` | ~1,350 (`daemon` host + Mabuchii env/rules) |
| **4** | **`o-git`** | **~5,780** | `repo` (single canonical `Setsid`-safe git runner, `Worktree` via `--porcelain -z`, `Status` via `--porcelain=v2 -z`, `Refs`, `Diff`/`FileList`), `keep` (safe backup-to-refs removal + resume), `merge` (`CheckClash`, `MergeSet`, `BringIn`, `Push`, `Bisect`), `trace` (trace2 socket with injectable env names), `ghcli` (zero-dep `gh` wrapper). | **Stdlib only** | ~1,450 (`gittrack` store reconciler) |
| **5** | **`o-flow`** | **~5,400** | `sequence` (`RunSequence`, cycle/depth guard, `StepsOf`), `engine` (answer/branch/loop-back FSM, `soFar` checkpoint & crash restart, `TurnKeeper` with rich `RunState` snapshot), `queue` (event-driven release/batch queue keeper), `scheduler` (event+timer wake scheduler), `shguard` (715-LOC POSIX shell-injection lexer + template expander). | `o-graph`, `o-mux/pty` | ~2,600 (Mabuchii agent-step choreography) |
| **6** | **`o-graph`** | **~5,320** | `model` (`Ref`, `Record`, `Relation`, `Event`, `NounSchema`, `PropertySpec`, unified `FilterMatcher`, `RuleSpec`, `ScopeSpec`, `MarkSet`), `sqlite` (universal 3-table store, `PatchIf`, auto `PropRef`→`Relation` sync, `Relink`, `Undo`, `History`, `Mirror`, `WAL` `record_signals`, `RegisterLifecycle`, `embed.FS` JSON seeder), `catalog` (`ActionSpec`, `Composes`, `DefaultBinding`, JSON loader), `dispatch` (`Dispatcher`, dynamic verbs, `Composes` runner, rules, bulk, schema-driven CRUD/enum-cycle/edge-sync, `exec` extensions). | `modernc.org/sqlite` | ~1,350 (`store` hooks + `catalog` JSON embed) |
| **7** | **`o-sysmon`** | **~2,500** | `probe` (zero-cgo Mach/`/proc`/`Statfs` meters + **single shared `ps -A` PID-tree snapshotter** + `lsof`/disk probes + byte formatter), `advisor` (safety classifier, leftover detector, external-tool consent/fingerprinting, plan/execute cleanup with configurable `KeepPaths`). | `x/sys` + darwin libSystem asm | ~100 (thin DTO/config bridge) |
| **8** | **`o-agentio`** | **~2,110** | `harness` (declarative `HarnessManifest` JSON loader + registry), `transcript` (JSONL `Reader`, `Exchanges`, `Steps`), `hookclient` (zero-DB <10ms hook CLI shim), `textpatch` (459-LOC byte-exact format-preserving JSON & TOML editors). | **Stdlib only** | ~150 (store bridge) |

<!-- loc-chart:start -->
> **Graphs (2 views):** [Chart 4 · 8 Reusable o-* Libraries](#chart-4-8-reusable-o-libraries) — *Extracted Library LOC vs. Mabuchii Adapter Left · Thin Mabuchii Adapter LOC Left per Library*
<!-- loc-chart:end -->


### Multi-Repo vs. Go Workspace Packaging Tradeoffs (Pros / Cons)

| Strategy | Pros | Cons | Recommendation |
|---|---|---|---|
| **Option A: Go Multi-Module Monorepo (`o-libs/` + `go.work`) first, split repos on v1.0** | Atomic cross-library refactors during extraction; zero tag-bump churn while interfaces stabilize; single CI run; Mabuchii repo itself still drops to ~48k LOC immediately when `o-libs/` is a sibling repo/workspace. | Slightly more discipline needed to prevent accidental `replace` shortcuts leaking into release builds. | **Recommended for Phases 1–6.** Use a single `o-libs` sibling repo with independent `go.mod` per library (`o-libs/o-mdweb/go.mod`, `o-libs/o-git/go.mod`, etc.) + local `go.work` during dev; tag independently (`o-mdweb/v0.1.0`). |
| **Option B: 8 Separate GitHub Repos from Day 1** | Maximum external visibility and strict semver isolation from commit 1. | High friction during early API iteration (every `o-tui` or `o-graph` signature tweak requires PR → tag → `go get` in Mabuchii); 8 CI setups to maintain. | **Adopt only after an API stabilizes** (e.g., `o-mdweb`, `o-sysmon`, `o-git`, `o-mux` can graduate to standalone repos immediately since their boundaries are already mature!). |

---

## 7. Intermediate Steps (7-Phase Migration Roadmap: 268k → ~48k LOC)

Every phase is **independently shippable, behavior-preserving, and guarded by Mabuchii's release pipeline + `archtest`**. Following `principle-migrate-callers-then-delete-legacy-apis`, legacy code is deleted in the same phase callers migrate — zero permanent compatibility layers.

| Phase | Scope & Concrete Actions | Mabuchii LOC After Phase | Delta | What This Phase Unlocks | Verification Gate & Risk Posture |
|---|---|---:|---:|---|---|
| **Phase 0: Zero-Risk Hygiene & Decouple Prototypes** | 1) Move `internal/proto/*` (33.4k) + `app` proto host (1.3k) to `mabuchii-prototypes` companion repo/binary.<br>2) Delete superseded `page/questions` (1.8k) & legacy `page/pipelines` (0.9k); collapse `page/files` 5→1 renderer (1.5k).<br>3) Delete duplicate `daemon.EncodeCells` & triple-pasted schemas in `seed.go`; fix 5 `import "testing"` leaks; embed `setup/skill.go`; move `AlwaysKept` & `checker/rules.go` personal literals to config.<br>4) Land new `archtest` ratchets (`TestPackageLOCAndFileBudgets`, `TestNoProductionTestingImport`, dynamic `TestNoBindingClashes`). | **~228,000** | **-40,564** | Cuts 15% of repo in days with near-zero behavioral risk; stops new bloat immediately via `archtest`. | Full `app-tests.sh` + `archtest` + verify `mabuchii-proto` launches inside a Mabuchii pane. **Risk: Very Low.** Rollback: revert PR. |
| **Phase 1: Data Extraction (`seed`, `catalog`, `harnesses`)** | 1) Move `store/seed*.go` + `demo.go` → `builtin_records/*.json` via existing `builtin_records.go`.<br>2) Move `catalog/builtins.go` + 31 `*_actions.go` + `bindings.go` → `catalog/data/*.json` (with `Surface`, `ReadOnly`, `AcceptsExtraProps`).<br>3) Introduce declarative `HarnessManifest` JSON across `mux`, `agenthook`, `signals`, `transcript`, `setup`, `summary`.<br>4) Move `cmd/bright/web.go` (548L) into `internal/web` and `replay/storage.go` out of `internal/page/`. | **~216,500** | **-11,500** | Activates `ActionSpec.Composes`; eliminates 6-way harness drift; proves 100% JSON data parity before touching engines. | `archtest` catalog/CLI/MCP/binding parity tests + strict JSON `DisallowUnknownFields` + snapshot diff of seeded DB before/after. **Risk: Low.** |
| **Phase 2: Extract Mature Zero-Coupling Satellite Libraries (`o-mdweb`, `o-sysmon`, `o-git`, `o-agentio`)** | 1) Extract `o-mdweb` (core + optional `sideproxy`, -8.3k).<br>2) Unify `sysstats` + `sysmon` into `o-sysmon` (-3.0k).<br>3) Move misplaced git/worktree/cleanup out of `pipeline` (2.5k) + unify `gittrack` & `gitwork` + `ghcli` into `o-git` (-8.1k).<br>4) Extract `o-agentio` (`transcript` + `agenthook` + `harness` + `o-textpatch`, -2.1k).<br>5) Add `TestCanonicalSubprocessOwners` gate. | **~195,000** | **-21,500** | Removes 4 complete standalone products from Mabuchii; eliminates 4 duplicate git runners & 3 duplicate `ps` runners; immediately reusable across o-family. | Run each library's full unit/race suite + Mabuchii integration tests (`gittrack`, `web`, `sysmon`, `setup`). **Risk: Low–Medium** (clean seams already exist). |
| **Phase 3: Extract `o-mux` & Consolidate Internal Domain/Turns/Workers** | 1) Extract `o-mux` (`vt` + `pty` + `tui` + `rpc` FD-handoff, -7.8k from Mabuchii).<br>2) Split `signals` into pure artifact extractor vs. **single-writer `internal/turns`** (absorbing `turntext` + `daemon/turn_text.go`).<br>3) Move `provider_usage.go` I/O out of `domain`; move 5 goroutine workers out of `dispatch` into `internal/workers`; unify `SummarySubject` + `aiworker`, `LaneForest`, and `FilterMatcher`. | **~176,000** | **-19,000** | Eliminates 3-writer `turn` race, breaks `domain`'s 29-importer bloat, and creates a standalone zero-loss PTY/daemon library for `mtm` & Mabuchii. | `-race` tests on `o-mux`, `daemon`, `turns`, `signals`, `workers` + live `daemon upgrade` smoke test preserving live panes. **Risk: Medium** (keep FD-handoff wire format byte-compatible). |
| **Phase 4: Extract `o-graph` & `o-flow` + Schema-Driven Dispatch** | 1) Invert Mabuchii hooks out of `store.go`/`patch.go` into `RegisterLifecycle`; fold 7 telemetry SQL tables into `records` (keeping `record_signals` & `message_checks` isolated).<br>2) Replace ~108 CRUD/enum-cycle/open-prop/edge-sync handlers with schema-driven verb templates + `ActionSpec.Composes`; route `extensions` through `ActionSpec`.<br>3) Extract `o-graph` (`model` + `sqlite` + `catalog` + `dispatch`) and `o-flow` (`pipeline` core + `queue` + `scheduler` + `shguard`), keeping Mabuchii agent-step choreography in Mabuchii. | **~145,000** | **-31,000** | Delivers the universal o-family data+action+workflow core; cuts `store`+`catalog`+`dispatch`+`pipeline` by >60%; eliminates rule-bypass bugs. | Full `store`/`dispatch`/`pipeline`/`queue` `-race` tests + CLI/MCP golden output parity tests + DB migration test from `v0.3.135` snapshot. **Risk: Medium.** |
| **Phase 5: Build `o-tui` Foundational Widgets & `OutlineTree` (`tasks` + `checklists`)** | 1) Build `o-tui/widgets`: `OutlineTree` (first! collapses `tasks` + `checklists` immediately, **-11.5k LOC**), `ListView`/`TableView`, `SplitPane`/`DrillStack`, `PropertyPresenter`, `TurnFeed`, `PaneDock`, `ModalFrame`.<br>2) Add `minor.split`/`minor.drill`/`minor.outline` keymap modes in `o-tui/keymap`.<br>3) Extract `o-tui/shell` (`CopyMode`, `ViewportManager`, `Clipboard`, `Chrome`, `PageHost` + `Poller` interface, map-backed `RecordCache`, unified `PageRegistry`); host remaining 5 legacy overlays; move companion spawn & `record.paste` to `dispatch`. | **~103,000** | **-42,000** | Pays off the highest active bug-duplication hotspot (`tasks`/`checklists`), shrinks `internal/app` from 31.9k → ~5.8k, and zeroes out `access_debt.json` (711→0). | Interactive TUI frame-budget + golden render tests for `tasks`, `checklists`, `agents`, copy-mode, and modals; `archtest` `access_debt.json == 0`. **Risk: Medium–High** (strictly preserve all keybindings & Tasks insert-mode editing!). |
| **Phase 6: Upgrade `o-tui/view` to `ViewNode` v2 & Wave-Migrate 25+ Pages** | 1) Implement `split`, `tabs`, `list`, `table`, `stops`, `badges`, `embed`, `property` in `o-tui/view`.<br>2) Pilot on `nouns` (2,183→~150L) and `bypane` (2,216→~400L).<br>3) Wave-migrate master-detail & board pages (`topics`, `asks`, `whatsnew`, `helpers`, `system`, `result`, `prompts`, `config`, `schedules`, `coordination`, `runs`, `queues`, `checkouts`, `prs`, `pull`, `data`, `show`, `feed`, `activity`, `focus`, `today`, `tasks` Hub) into JSON view specs + thin Go adapters.<br>4) Slim `internal/page` root contract (delete 12 optional `Snapshot` interfaces & page-private `Effect`s). | **~48,100** | **-54,900** | **Hits target `<40k–60k` LOC!** Every built-in page uses the exact same `ViewNode` v2 engine as user/MCP pages; adding a new Mabuchii screen takes ~50 lines of JSON instead of 2,000 lines of Go. | Side-by-side TUI golden snapshot & mouse hit-zone tests per wave + `TestDeclarativeViewRatchet` locked near zero. **Risk: Medium** (mitigated by migrating 2–3 pages per release wave). |

<!-- loc-chart:start -->
> **Graphs (3 views):** [Chart 5 · 7-Phase Migration Roadmap (268.6k → 48.1k)](#chart-5-7-phase-migration-roadmap-268-6k-48-1k) — *Migration Waterfall (Per-Phase Cuts) · Step-Down Burndown Curve · Net LOC Removed per Phase*
<!-- loc-chart:end -->


---

## 8. Before / After & Pros / Cons Summary Matrix

### Side-by-Side Architecture Comparison

| Dimension | Before (`v0.3.135`) | After (Target Architecture) |
|---|---|---|
| **Mabuchii Core Non-Test Go LOC** | **268,564 LOC** (1,006 files) | **~48,100 LOC** (~220 files, **-82.1%**) |
| **Combined Runtime Go (incl. 8 `o-*` libs)** | 268,564 LOC (all monolithic) | **~106,708 LOC** (**-60.3%** real code reduction) |
| **Declarative Data Assets (`//go:embed`)** | ~860 lines JSON (`views` + 1 `builtin_records` file) | **~6,500–8,000 lines JSON** (nouns, settings, actions, bindings, harnesses, views, rules) |
| **Embedded Prototypes in Main Binary** | 33,357 LOC (`internal/proto/*`) + 1,269 LOC host | **0 LOC** in core (`mabuchii-prototypes` companion tool) |
| **Page Implementation Pattern** | 50+ imperative Go packages; 1,108 raw `DrawText`; 16 `KeysFirst` overrides | `ViewNode` v2 JSON specs + `o-tui` widgets + 7 bespoke interactive cores |
| **Adding a New Master-Detail Page** | ~1,500–2,200 Go LOC across 7 files (`page/*`, `page_host`, `app_dispatch`, `scope`, `catalog`, `pickers`, `work_tabs`) | ~50–100 lines JSON view spec + 1 `PageDescriptor` entry |
| **Adding a New AI Harness** | Edit 6 Go packages (`mux`, `agenthook`, `signals`, `transcript`, `setup`, `summary`) | Add 1 JSON entry to `harnesses.json` (+ parser only if brand-new JSONL format) |
| **Adding a New Noun + CRUD Actions** | Edit `seed.go`, `state.go`, `cache_refresh.go`, `page_host.go`, `catalog`, `dispatch` (panics if missed in `cachedRecords`!) | Add 1 JSON noun schema; `map[string][]Record` cache, forms, show, index, CLI, MCP, and CRUD verbs work automatically |
| **Cross-Project Reuse (`o-*` Family)** | Zero — everything trapped under `bright/internal/` | **8 reusable libraries** (`o-tui`, `o-graph`, `o-mux`, `o-flow`, `o-mdweb`, `o-git`, `o-sysmon`, `o-agentio`) |
| **Test Surface & Build Feedback** | 102,865 test LOC across 1 monolith; 5 production `import "testing"` leaks; `archtest` debt = 711 | ~35–45k focused Mabuchii tests + independent library test suites; **0** `testing` leaks; `archtest` debt = **0**; faster incremental `go test` |
| **Functionality & UX Preserved** | All 40+ pages, Tasks outliner/Hub, Checklists, Branches DAG, Agents PTY, Replay, Sandbox, Web/MDWeb, Git release train, Daemon zero-loss upgrade, CLI/MCP parity | **100% preserved** (zero keybinding changes, zero insert-mode changes, zero lost user features) |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 6 · Before vs. After Architecture Footprint](#chart-6-before-vs-after-architecture-footprint) — *Code, Prototypes & Declarative JSON Comparison*
<!-- loc-chart:end -->


### Honest Pros & Cons Assessment

#### Pros
- **Massive cognitive-load reduction:** A developer or agent can hold Mabuchii's ~48k-LOC core in working memory again instead of navigating 1,006 files and 7 parallel registries.
- **Bug fixes propagate everywhere automatically:** Fixing a scroll/fold/focus/hit-zone bug in `o-tui/OutlineTree` or `ViewNode` v2 fixes `tasks`, `checklists`, and 25+ pages simultaneously (preventing repeats of the `ed53899`/`57afdf2` double-fix).
- **True Constitutional Law compliance:** Built-in nouns, actions, bindings, harnesses, and pages travel through the exact same data pipeline as user/MCP extensions — turning Mabuchii into a genuinely self-service, composable system.
- **Compounding o-family leverage:** Extracting `o-mux`, `o-graph`, `o-tui`, `o-flow`, `o-git`, `o-mdweb`, `o-sysmon`, and `o-agentio` pays dividends across every future o-family tool (Matomeru, Ochazuke, CLI utilities) without re-implementing PTY handoffs, SQLite record graphs, or git worktree safety.
- **Faster builds & tighter test isolation:** Per-library test suites and zero `proto` bloat cut compile/link/test times dramatically.

#### Cons & Mitigations
- **Up-front design cost in `o-tui/view` v2 (Phase 6):** Extending `ViewNode` to handle `split`/`tabs`/`list`/`table`/`stops`/`embed` cleanly is the hardest engineering step. *Mitigation:* Pilot on `nouns` and `bypane` first; refuse to encode bespoke interaction engines (`branches` DAG, `agents` PTY tiling, `replay`, `sandbox`) in JSON.
- **Multi-module coordination overhead:** Extracting 8 libraries introduces version/dependency management across repos. *Mitigation:* Keep all 8 modules in a single `o-libs/` sibling workspace with `go.work` during Phases 2–6; only split into independent repos once each contract stabilizes.
- **Risk of subtle TUI regressions during page wave-migrations:** Keybindings, mouse hit zones, and Tasks outliner insert-mode feel are muscle-memory critical. *Mitigation:* Lock golden frame snapshots + keymap/insert-mode invariant tests *before* touching each page; migrate 2–3 pages per release wave using Mabuchii's automated release-bisect queue.
- **JSON data shifts some checks from Go compiler to tests:** Moving 10k LOC of Go struct literals to embedded JSON means invalid field names aren't caught by `go build`. *Mitigation:* `archtest` validates every embedded JSON asset with `DisallowUnknownFields()` and referential-integrity checks (action→noun, binding→action, view→property) on every test run.

<!-- loc-charts-appendix:start -->
---

## Appendix · Charts & Visual Analysis

All charts below are generated directly from the exact figures in the tables above (with exact `git` commit timestamps for wall-clock growth curves). Every multi-view section shows the primary chart inline plus switchable alternate views.

- [Chart 1 · Historical Growth Curve (v0.1.0 → v0.3.135)](#chart-1-historical-growth-curve-v0-1-0-v0-3-135) (5 views)
- [Chart 2 · Layer-by-Layer LOC Accounting](#chart-2-layer-by-layer-loc-accounting) (3 views)
- [Chart 3 · 7 Cohesive Internal Subsystems](#chart-3-7-cohesive-internal-subsystems) (1 view)
- [Chart 4 · 8 Reusable o-* Libraries](#chart-4-8-reusable-o-libraries) (2 views)
- [Chart 5 · 7-Phase Migration Roadmap (268.6k → 48.1k)](#chart-5-7-phase-migration-roadmap-268-6k-48-1k) (3 views)
- [Chart 6 · Before vs. After Architecture Footprint](#chart-6-before-vs-after-architecture-footprint) (1 view)

### Chart 1 · Historical Growth Curve (v0.1.0 → v0.3.135)

*Source table:* [Historical Growth Curve (v0.1.0 → v0.3.135, Verified via git ls-tree)](#historical-growth-curve-v0-1-0-v0-3-135-verified-via-git-ls-tree)

![Neon Wall-Clock LOC Growth](charts/neon/t1-growth-wallclock.svg)

<details><summary>Switch graph view: Growth Velocity (LOC Added per Hour)</summary>

![Neon Growth Velocity](charts/neon/t1-growth-velocity.svg)

</details>

<details><summary>Switch graph view: Semi-Log Scale (Exponentiality Check)</summary>

![Neon Semi-Log Growth](charts/neon/t1-growth-semilog.svg)

</details>

<details><summary>Switch graph view: Evenly-Spaced Version Tags (LOC)</summary>

![Neon Historical LOC Growth](charts/neon/t1-growth-loc.svg)

</details>

<details><summary>Switch graph view: File Count Explosion (Total, page/*, proto/*)</summary>

![Neon File Count Growth](charts/neon/t1-growth-files.svg)

</details>

### Chart 2 · Layer-by-Layer LOC Accounting

*Source table:* [Exact Layer-by-Layer LOC Accounting (Current → Mabuchii Target + Libraries + Eliminated)](#exact-layer-by-layer-loc-accounting-current-bright-target-libraries-eliminated)

![Neon Layer-by-Layer LOC Accounting](charts/neon/t2-layer-accounting.svg)

<details><summary>Switch graph view: Remaining Mabuchii Target LOC by Layer (48.1k)</summary>

![Neon Mabuchii Target by Layer](charts/neon/t2-bright-target.svg)

</details>

<details><summary>Switch graph view: Extracted Libs vs. Eliminated / Data by Layer</summary>

![Neon Libs vs Eliminated](charts/neon/t2-libs-vs-eliminated.svg)

</details>

### Chart 3 · 7 Cohesive Internal Subsystems

*Source table:* [5. Cohesive Subsystems to Form (Mabuchii Internal Architecture)](#5-cohesive-subsystems-to-form-bright-internal-architecture)

![Neon 7 Cohesive Internal Subsystems](charts/neon/t5-subsystems.svg)

### Chart 4 · 8 Reusable o-* Libraries

*Source table:* [Detailed Library Specifications](#detailed-library-specifications)

![Neon 8 Reusable Libraries vs Mabuchii Adapters](charts/neon/t6-libraries.svg)

<details><summary>Switch graph view: Thin Mabuchii Adapter LOC Left per Library</summary>

![Neon Adapter LOC Left](charts/neon/t6-adapter-left.svg)

</details>

### Chart 5 · 7-Phase Migration Roadmap (268.6k → 48.1k)

*Source table:* [7. Intermediate Steps (7-Phase Migration Roadmap: 268k → ~48k LOC)](#7-intermediate-steps-7-phase-migration-roadmap-268k-48k-loc)

![Neon 7-Phase Migration Waterfall](charts/neon/t8-roadmap-waterfall.svg)

<details><summary>Switch graph view: Step-Down Burndown Curve</summary>

![Neon 7-Phase Migration Burndown](charts/neon/t8-roadmap-burndown.svg)

</details>

<details><summary>Switch graph view: Net LOC Removed per Phase</summary>

![Neon LOC Cut per Phase](charts/neon/t8-phase-deltas.svg)

</details>

### Chart 6 · Before vs. After Architecture Footprint

*Source table:* [Side-by-Side Architecture Comparison](#side-by-side-architecture-comparison)

![Neon Before vs After Footprint](charts/neon/t9-before-after.svg)

<!-- loc-charts-appendix:end -->

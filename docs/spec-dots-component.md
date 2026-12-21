# Specification: Reusable Focusable Dots Component (`task-9134db53`)

- **Task:** `task-9134db53` — IMPLEMENT a dots compoment
- **Pipeline Run:** `run-fb29487c` (`pipe-tdd-7step`)
- **Isolated Worktree:** `/Users/unixsuperhero/proj/bright/gemini-neon-task-9134db53` (`wt-dd5b82f529`)
- **Branch:** `tdd/task-9134db53-dots-component` (branched from clean `main` at `e96da00`)
- **Handoff Note for Downstream Stages (S2–S7):** `run-fb29487c` was initialized before a task was attached, so stage prompt templates may expand `{{taskTitle}} ({{taskId}})` as empty. **Target task is unconditionally `task-9134db53` ("IMPLEMENT a dots compoment").** All stages MUST execute inside `/Users/unixsuperhero/proj/bright/gemini-neon-task-9134db53` on branch `tdd/task-9134db53-dots-component`.

---

## Executive Summary & Design Philosophy

Build **one** universal, reusable, data-driven **Dots** component for `bright` — inspired by `mtm-v2/app/shell/dot.go` and `matomeru/views/lane_strip.go` — that renders any record's linked neighborhood (ref properties + live relation edges + live mux panes) as a compact, focusable horizontal strip of 3-cell status-colored blocks (`" " + glyph + " "`), with keyboard focus (`,` / `.`), deep-link navigation (`enter` / `g d`), Dot-scoped contextual actions (`;`), clean `esc` unwind, and full 5-surface parity (Keymap, Command Palette, `?` Help, CLI `bright dot <verb>`, MCP JSON-RPC `tools/list` + `tools/call`).

### Constitutional Laws & Architectural Standing Gates
1. **Single-System / Reuse-First:** One shared pure resolution pipeline (`domain.BuildDotSpecs`), one pure cell-grid renderer (`render.DrawDotStrip` + `render.DrawDotDetail`), one strictly encapsulated focus controller (`app.DotStrip`), and one 1-line integration helper (`(*App).drawRecordDotStrip`) reused across every surface (Inspector, `[2] Feed`, `[4] Tasks`, `[9] Show`, and any future page such as the upcoming `task-06f1cb45` Tasks page rebuild).
2. **Zero Hardcoded Noun Switches:** Dot glyphs and fallback tones come live from each target noun's `domain.NounSchema` (`Icon` and `Color`) in SQLite. Editing a noun's icon or color immediately updates every Dot of that kind.
3. **Opt-Out Configuration Inside One Renderer:** Setting `ui.dot_style` (`blocks` | `labels` | `off`), `ui.dot_props`, and `ui.dot_max` live as first-class inspectable `setting` records in SQLite — adjusting layout inside the **same** renderer (never a parallel legacy renderer).
4. **Strict Encapsulation (`TestStrictEncapsulationBoundaries`):** `DotStrip` is registered in `archtest.StatefulStructs()`, exposes **zero exported fields**, uses **zero anonymous struct embeddings**, and is accessed by `(*App)` exclusively through its methods (`go/types` cross-receiver check).
5. **Exclusive Focus Color (`TestExclusiveFocusColor`):** Unfocused Dot fills come from `Palette.DotBlockBg` and NEVER return `Palette.Focus` (`#FF2E97`) or `Palette.FocusBg` (`#361433`). Focused Dots exclusively use `Palette.Focus` background + `Palette.Bg` bold ink.
6. **Zero Binding Clashes (`TestNoBindingClashes`) & 5-Surface Parity (`TestSurfaceParity`):** Every `dot.*` action is declared once in `internal/catalog/builtins.go`, passes `TestReferenceParamsDeclareTheirTarget`, and has zero key clashes in both `dotFocused=false` and `dotFocused=true` states across every page and minor mode.
7. **Zero-Lag 60Hz Budget (`TestAppAllSevenPagesOverlaysAndZeroLagPerf`):** Steady-state TUI rendering performs **0 SQLite queries per frame** by building an epoch-cached relation + record lookup index inside `refreshCacheIfNeeded()`.

---

## Baseline Codebase Audit (Grounded in `HEAD` `e96da00`)

- **Relations & Graph (`internal/store/graph.go`):** `Store.BackfillRefRelations` already materializes `standardRefTargets` (`taskId`, `paneId`, `runId`, `pipelineId`, `worktreeId`, `repoId`, `prId`, `documentId`, `questionId`, `parentId`, etc.) into SQLite `relations` rows. `Store.ConnectedGraph(ctx, ref, maxDepth)` hydrates 1-hop and 2-hop neighbors, but currently no bulk `AllRelations(ctx)` exists for epoch-cached TUI indexing.
- **Noun Schemas (`internal/store/seed.go:410–650`):** Every built-in noun already declares `Icon` (`◆`, `▸`, `●`, `⚡`, `⟳`, `→`, `▤`, `⎇`, `⌥`, `⌘`, etc.) and `Color` (`amber`, `violet`, `cyan`, `emerald`, `blue`, etc.). Note: `⚡` (`pipeline`) may report rune width 2 on some terminals, so 3-cell Dot rendering MUST validate `runewidth.RuneWidth(r) == 1` with deterministic fallback `'•'`.
- **Keymap & Facts (`internal/domain/facts.go`, `internal/keymap/keymap.go`, `internal/catalog/builtins.go`, `internal/catalog/bindings.go`):**
  - `,`, `.`, `g d`, and `g D` are **100% unused** across all modes, pages, and minor modes.
  - `enter` is currently bound only on `minor.pane` (`pane.attach`, `When: ""`) and handled imperatively in `app.go:847–883`. Adding `When: "!dotFocused"` to `pane.attach` and binding `enter` (`When: "dotFocused"`, `Priority: 80`) to `dot.open` eliminates all clashes in both states while keeping Inspector Top Actions & `?` Help truthful.
- **UI Surfaces (`internal/app/`):**
  - `overlays.go:16–130` (`drawInspector`): Renders focused item header, Minor Modes, Top Actions, Artifacts, and Properties. Ideal universal mount point for `DOTS (N)` + `FOCUSED DOT` detail on **every** page.
  - `overlays.go:475–510, 693–705, 855–876` + `forms.go:129–160` (`overlayActions` / `paletteAction`): `;` opens Contextual Minor-Mode Actions for the focused item. Extending it to target the focused Dot when `dotFocused == true` enables instant rich actions (`PR diff`, `approve PR`, `open doc`, `stop pane`, `edit`, etc.) on any linked Dot.
  - `pages_focus_feed.go:322–418` (`drawFeedPage`, `measureFeedCard`): Renders Turn cards with header + prompt + response lines. Ideal inline card mount for Turn Dots + focused detail line.
  - `pages_agents_tasks.go:303–408` (`drawTasksPage`): Renders Tasks outliner rows. Adding a clean 1-call `a.drawRecordDotStrip` sub-row for the selected task (with `computeVariableScrollWindow` height accounting) gives live Tasks Dots now while staying decoupled from the future `task-06f1cb45` Tasks page rebuild.
  - `show_page.go:317–370` (`drawShowPage`): Renders Hero Header + Subtitle + Sections. Adding the interactive Dot strip beneath the hero subtitle enables instant neighborhood hopping on every Show page.
  - `app.go:479–521` (`drawBottomBar`) and `app.go:664–675` (`handleNormalKey` Esc unwind): Ready for `DOT` badge and strict Esc unwind priority.

---

## 1. Disjoint `ownedGlobs` & Execution Ownership

Every implementation slice and the Step 2 contract test suite own strictly disjoint files:
`S1 ∩ S2 = ∅`, `S1 ∩ S3 = ∅`, `S2 ∩ S3 = ∅`, and `(S1 ∪ S2 ∪ S3) ∩ lockedFiles = ∅`.

- **Step 2 (Red TDD Contract)** authors and locks ONLY `lockedFiles[]` (and records them in `docs/locked-files-task-9134db53.json`).
  - **CRITICAL COMPILE-SAFETY RULE:** Every file in `lockedFiles[]` MUST compile cleanly against `HEAD` (`e96da00`) BEFORE Step 3 begins, driving ONLY existing public entrypoints (`app.New`, `App.SetSize`, `App.RenderFrame`, `App.HandleKeyForTest`, `dispatch.New`, `Dispatcher.Execute`, `catalog.NewDefault`, `keymap.NewResolver`, `keymap.EvalWhen`, `mcp.NewServer`, `store.Open`, `store.SeedDefaults`, `store.SeedDemo`, `render.DefaultPalette`, `archtest.StatefulStructs`, `archtest.CheckStatefulStructs`, `archtest.CheckCrossReceiverAccess`), and MUST fail with deterministic RED behavioral assertions on `HEAD`.
- **Step 3 (Hill-Climb Impl)** implements S1, S2, and S3 strictly inside their `ownedGlobs` (including optional unit tests in S1/S2 `ownedGlobs`) until every locked contract test and standing archtest passes green. Step 3 MUST NEVER edit any file in `lockedFiles[]`.

| Slice / Owner | Responsibility | `ownedGlobs` (Strictly Disjoint) | Key Constraints |
|---|---|---|---|
| **S1** (Domain, Store, Facts, Settings, Registry) | Pure `DotSpec`/`DotStyle`/`BuildDotSpecs`, `Facts` dot fields, `keymap.EvalWhen` dot guards, `Store.AllRelations` + `Store.ResolveDots`, opt-out settings (`ui.dot_style`, `ui.dot_props`, `ui.dot_max`), `StatefulStructs` entry | `internal/domain/dot.go` *(new)*<br>`internal/domain/dot_test.go` *(new)*<br>`internal/domain/facts.go`<br>`internal/keymap/keymap.go`<br>`internal/store/graph.go`<br>`internal/store/seed.go`<br>`internal/archtest/stateful_structs.go` | `DotSpec` is an immutable value DTO (exported fields, zero private fields, zero pointer methods). Register `"internal/app/dots.go": {"DotStrip"}` in `StatefulStructs()`. Preserve all existing seeded records. |
| **S2** (Renderer & Encapsulated `DotStrip` Component) | Semantic `Palette.DotBlockBg`, pure cell renderer (`DrawDotStrip`, `DrawDotDetail`, `DotGlyphRune`), strictly encapsulated `DotStrip` state machine + `(*App)` helper methods (`dotsForRecord`, `syncFocusedDots`, `openDotTarget`, `dotActionTarget`, `drawRecordDotStrip`) | `internal/render/theme.go`<br>`internal/render/dots.go` *(new)*<br>`internal/render/dots_test.go` *(new)*<br>`internal/app/dots.go` *(new)*<br>`internal/app/dots_test.go` *(new)* | `DotBlockBg` MUST NEVER return `pal.Focus` or `pal.FocusBg`. `DotStrip` MUST have zero exported fields and zero anonymous embeddings. `(*App)` methods MUST access `DotStrip` exclusively through methods. |
| **S3** (Catalog, Bindings, Headless Dispatch & TUI Wiring) | 6 `dot.*` catalog actions + `pane.attach` guard, `enter` dot binding, headless `dispatchDotAction`, epoch-cached dot index in `state.go`, Esc unwind + `handleUIAction` + `drawBottomBar` in `app.go`, Inspector + `;` Dot-scoped Actions in `overlays.go` + `forms.go`, inline mounts in Feed / Tasks / Show | `internal/catalog/builtins.go`<br>`internal/catalog/bindings.go`<br>`internal/dispatch/handlers_dots.go` *(new)*<br>`internal/dispatch/handlers.go`<br>`internal/app/state.go`<br>`internal/app/app.go`<br>`internal/app/overlays.go`<br>`internal/app/forms.go`<br>`internal/app/pages_focus_feed.go`<br>`internal/app/pages_agents_tasks.go`<br>`internal/app/show_page.go` | Zero raw syntax/ID prompts (`TestNoRawSyntaxPromptsInApp`). All `id`/`kind` params typed `ref` with `targetKind`/`targetKindFrom` (`TestReferenceParamsDeclareTheirTarget`). Keep `pages_agents_tasks.go` edit minimal (1-call helper delegation). |
| **Step 2 Contract Tests** (`lockedFiles[]`) | Compile-safe RED behavioral, keystroke, 5-state UI, CLI/MCP dispatch, and archtest contract suite covering `AC-1`..`AC-12` | `internal/app/dots_ui_contract_test.go` *(new)*<br>`internal/dispatch/handlers_dots_contract_test.go` *(new)*<br>`internal/archtest/dots_contract_test.go` *(new)* | Compiles cleanly against `HEAD` (`e96da00`) before Step 3 starts. Locked in `docs/locked-files-task-9134db53.json`. Never modified in Step 3. |

---

## 2. Slice 1 (`S1`): Domain Value Types, Store Resolution, Facts & Settings

### 2.1 Pure Value DTOs & Universal Resolution (`internal/domain/dot.go`)

Pure value enums and immutable DTOs (zero private fields, zero pointer-receiver methods):

```go
package domain

type DotStyle string

const (
	DotStyleBlocks DotStyle = "blocks"
	DotStyleLabels DotStyle = "labels"
	DotStyleOff    DotStyle = "off"
)

// ParseDotStyle normalizes a setting value into a valid DotStyle, falling back
// to DotStyleBlocks for empty or unrecognized strings.
func ParseDotStyle(raw string) DotStyle

// NextDotStyle returns the deterministic cycle: blocks -> labels -> off -> blocks.
func NextDotStyle(cur DotStyle) DotStyle

// DotSpec is the immutable display descriptor for one linked-record Dot.
type DotSpec struct {
	Ref    Ref    `json:"ref"`
	Kind   string `json:"kind"`
	Glyph  string `json:"glyph"`
	Color  string `json:"color"`
	Status string `json:"status,omitempty"`
	Label  string `json:"label"`
	Edge   string `json:"edge,omitempty"`
}

// DefaultDotProps returns the default ordered reference property names scanned for Dots.
func DefaultDotProps() []string
// Returns: []string{"paneId", "taskId", "runId", "pipelineId", "worktreeId", "repoId", "prId", "documentId", "questionId", "parentId"}

// ParseDotProps parses a comma/whitespace-separated setting string into normalized
// property names, falling back to DefaultDotProps() if empty.
func ParseDotProps(raw string) []string
```

#### Single Universal Resolution Algorithm: `BuildDotSpecs`

```go
// BuildDotSpecs resolves an ordered, deduplicated slice of DotSpecs for owner
// by combining ref-valued properties (in propNames order) with direct 1-hop
// relation edges. Self-references and dangling/unresolvable targets are skipped.
func BuildDotSpecs(
	owner Record,
	propNames []string,
	rels []Relation,
	lookup func(Ref) (Record, bool),
	schemaOf func(kind string) (NounSchema, bool),
) []DotSpec
```

Exact deterministic rules for `BuildDotSpecs`:
1. Initialize `seen := map[Ref]bool{owner.Ref(): true}` (a record NEVER renders a Dot pointing to itself).
2. **Phase 1 — Configured Ref Properties (`propNames` order):**
   - Resolve target noun kind for each `propName`: first check `owner`'s schema (`schemaOf(owner.Kind)`) for `PropSpec{Name: propName, Type: PropRef, TargetKind != ""}`; if absent, check the standard ref map (`parentId -> owner.Kind`, `taskId -> task`, `paneId/activePaneId -> pane`, `runId -> run`, `pipelineId/defaultPipelineId -> pipeline`, `turnId -> turn`, `worktreeId -> worktree`, `repoId -> repo`, `prId -> pr`, `documentId -> document`, `questionId -> question`, `scheduleId -> schedule`, `pomodoroId -> pomodoro`, `harness -> harness`, `profileId -> profile`).
   - Support string, `[]string`, and `[]any` property values.
   - For each candidate `ref`: if `seen[ref]` skip; call `rec, ok := lookup(ref)`; if `!ok` skip (dangling ref silently omitted — never crashes or renders raw broken ID!).
   - Mark `seen[ref] = true`, build `DotSpec` with `Edge: propName`.
3. **Phase 2 — Direct 1-Hop Relations (`rels`):**
   - Collect every `rel` where `rel.From == owner.Ref()` (target `rel.To`) OR `rel.To == owner.Ref()` (target `rel.From`).
   - **Complete Transparency (zero hidden kinds):** include all resolved direct neighbors, ordering operational nouns (`task, pane, turn, run, pipeline, step, pr, question, document, snippet, link, slack_message, video, worktree, repo`) ahead of metadata/hub nouns (`tag, harness, profile, mode, binding, theme, setting`), then alphabetically by `(Kind, strings.ToLower(Label), ID)`.
   - Deduplicate against `seen` and skip unresolvable targets (`!ok`).
4. **Field Projection per Target Record `rec`:**
   - `Ref`: `rec.Ref()`
   - `Kind`: `rec.Kind`
   - `Glyph`: `schemaOf(rec.Kind).Icon` (fallback `"◆"` if empty)
   - `Color`: `schemaOf(rec.Kind).Color` (fallback `"cyan"` if empty)
   - `Status`: first non-empty of `rec.StringProp("status")`, `rec.StringProp("runStatus")`, `rec.StringProp("state")`
   - `Label`: `rec.Title()`; if empty or equal to `rec.ID`, use `rec.DerivedLabel()` (guarantees human-readable labels).
   - `Edge`: property name (Phase 1) or `rel.Edge` (Phase 2).

### 2.2 `domain.Facts` & `keymap.EvalWhen` (`internal/domain/facts.go`, `internal/keymap/keymap.go`)

Add 4 read-only fields to `domain.Facts`:
```go
DotFocused bool   `json:"dotFocused"`
DotCount   int    `json:"dotCount,omitempty"`
DotKind    string `json:"dotKind,omitempty"`
DotID      string `json:"dotId,omitempty"`
```

Extend `internal/keymap/keymap.go`:
- `factField`:
  - `"dotKind"` -> `f.DotKind`
  - `"dotId"` -> `f.DotID`
- `factBool`:
  - `"dotFocused"` -> `f.DotFocused`
  - `"hasDots"` -> `f.DotCount > 0`

### 2.3 Store Bulk Relations & Headless Dot Resolution (`internal/store/graph.go`)

Add two methods to `*Store`:
```go
// AllRelations returns all relation edges in the store ordered newest-first,
// enabling single-query epoch-cached indexing in the TUI.
func (s *Store) AllRelations(ctx context.Context) ([]domain.Relation, error)

// ResolveDots resolves the ordered, deduplicated DotSpecs for ref using
// domain.BuildDotSpecs over live store records, 1-hop relations, and noun schemas.
// Returns store.ErrNotFound if ref does not exist.
func (s *Store) ResolveDots(ctx context.Context, ref domain.Ref, propNames []string) ([]domain.DotSpec, error)
```

### 2.4 Opt-Out Settings (`internal/store/seed.go`)

Seed 3 inspectable, editable settings in `defaultSettings()`:

| Setting ID | `title` | `valueType` | Default `value` | `options` / Constraints | `category` |
|---|---|---|---|---|---|
| `ui.dot_style` | `"Dot Strip Style"` | `"enum"` | `"blocks"` | `[]string{"blocks", "labels", "off"}` | `"appearance"` |
| `ui.dot_props` | `"Dot Reference Properties"` | `"string"` | `"paneId,taskId,runId,pipelineId,worktreeId,repoId,prId,documentId,questionId,parentId"` | comma-separated prop names | `"appearance"` |
| `ui.dot_max` | `"Max Dots Per Row"` | `"int"` | `8` | clamped to `[1, 24]` at render time | `"appearance"` |

### 2.5 Encapsulation Registry (`internal/archtest/stateful_structs.go`)

Add `"internal/app/dots.go": {"DotStrip"}` to `StatefulStructs()`.

---

## 3. Slice 2 (`S2`): Reusable Cell Renderer & Encapsulated `DotStrip`

### 3.1 Semantic Dot Background Color (`internal/render/theme.go`)

Add method on `Palette`:
```go
// DotBlockBg returns the semantic background fill for an unfocused 3-cell Dot block.
// Status takes priority when non-empty; otherwise falls back to the noun's color token.
// NEVER returns Palette.Focus or Palette.FocusBg (exclusive to keyboard focus).
func (p Palette) DotBlockBg(status, nounColor string) vt.Color
```
Exact mapping:
- If `strings.TrimSpace(status) != ""`: resolve via `p.SemanticColor(status)`. If `SemanticColor` returns `p.TextDim` (unrecognized status), fall through to `nounColor`.
- Else resolve `nounColor` via `p.SemanticColor(nounColor)`.
- Final fallback: `p.SurfaceHi` (neutral dark badge).
- **Hard invariant:** `DotBlockBg` MUST NEVER return `p.Focus` or `p.FocusBg`.

### 3.2 Pure Reusable Cell-Grid Renderer (`internal/render/dots.go`)

Immutable options DTO (exported fields, zero private fields, zero pointer methods):
```go
package render

import (
	"bright/internal/domain"
	"bright/internal/vt"
)

type DotRenderOptions struct {
	Style     domain.DotStyle // blocks (default), labels, off
	MaxDots   int             // <=0 defaults to 8; clamped to [1, 24]
	FocusIdx  int             // -1 when no dot in this strip is focused
	RowBG     vt.Color        // background of enclosing row/surface for 1-cell gaps
	Loading   bool            // renders deterministic loading placeholder
	ErrMsg    string          // renders deterministic error badge when non-empty
	EmptyHint string          // optional muted text when len(dots)==0 ("" draws nothing)
}
```

Pure rendering functions:
1. **`DotGlyphRune(raw string) rune`**
   - Trims whitespace; takes the first rune `r`.
   - If empty: returns `' '`.
   - If `runewidth.RuneWidth(r) == 1`: returns `r`.
   - Otherwise (e.g., wide emoji/symbol like `'⚡'` with width 2): returns `'•'` (guaranteed width 1 so every block is strictly 3 cells wide!).
2. **`DrawDotStrip(s *Screen, x, y, maxW int, dots []domain.DotSpec, pal Palette, opts DotRenderOptions) int`**
   - Returns final `x` coordinate after drawing (or `x` unchanged if nothing drawn / `maxW < 3`).
   - **Style `off`:** Returns `x` immediately (draws 0 cells — clean opt-out inside the same renderer!).
   - **Error state (`opts.ErrMsg != ""`):** Draws `"! Dots unavailable: " + opts.ErrMsg` clipped to `maxW` in `pal.Rose` on `opts.RowBG` (`vt.AttrBold`), returns final `x`.
   - **Loading state (`opts.Loading`):** Draws `"··· loading dots"` clipped to `maxW` in `pal.Muted` on `opts.RowBG` (`vt.AttrItalic`), returns final `x`.
   - **Empty state (`len(dots) == 0`):** If `opts.EmptyHint != ""`, draws `opts.EmptyHint` in `pal.Muted` on `opts.RowBG` (`vt.AttrItalic`); otherwise returns `x` unchanged (zero wasted space!).
   - **Populated — `blocks` style (default):**
     - Each block is strictly **3 cells**: `" " + string(DotGlyphRune(dot.Glyph)) + " "`, followed by a **1-cell space gap** (`" "` on `opts.RowBG`) between consecutive blocks (4 cells per dot).
     - `capDots := clamp(opts.MaxDots, 1, 24)` (default 8 if `<= 0`).
     - Compute how many dots fit in `maxW` (reserving up to 5 cells for `"+N"` overflow badge and 2 cells for `"‹ "` left-scroll indicator if needed).
     - **Focus-following window:** Choose `[winStart, winEnd)` of size `<= min(capDots, fitCount)` such that if `opts.FocusIdx >= 0 && opts.FocusIdx < len(dots)`, `opts.FocusIdx` is ALWAYS inside `[winStart, winEnd)`.
     - If `winStart > 0`: draw `"‹ "` in `pal.Muted` on `opts.RowBG`.
     - For each `i` in `[winStart, winEnd)`:
       - Unfocused: `bg = pal.DotBlockBg(dot.Status, dot.Color)`, `fg = pal.Bg`, `attrs = vt.AttrBold`.
       - Focused (`i == opts.FocusIdx`): `bg = pal.Focus`, `fg = pal.Bg`, `attrs = vt.AttrBold`.
       - Draw 3-cell block `" " + string(mid) + " "` via `s.DrawText`, then 1-cell gap `" "` on `opts.RowBG`.
     - If `hidden := len(dots) - winEnd; hidden > 0`: draw `fmt.Sprintf("+%d", hidden)` in `pal.Muted` on `opts.RowBG`.
   - **Populated — `labels` style (`ui.dot_style == "labels"`):**
     - Same `[winStart, winEnd)` focus-following window.
     - Unfocused: `"● "` in `pal.DotBlockBg(dot.Status, dot.Color)` + truncated `dot.Label` (max 20 cells) in `pal.TextDim` + `"  "` gap.
     - Focused (`i == opts.FocusIdx`): `" ● " + truncated(dot.Label, 20) + " "` in `pal.Bg` on `pal.Focus` (`vt.AttrBold`) + `" "` gap.
     - Trailing `"+N"` badge if truncated.
3. **`DrawDotDetail(s *Screen, x, y, maxW int, dot domain.DotSpec, kindLabel string, pal Palette, rowBG vt.Color) int`**
   - Draws clean under-card / Inspector detail line clipped to `maxW`:
     - `"↳ "` (`pal.Muted`)
     - `kindLabel` (e.g. `"Task"`, `"Agent Pane"`, `"PR"`, or title-cased `dot.Kind`) as badge (`pal.Bg` on `pal.DotBlockBg(dot.Status, dot.Color)`, bold) + `" "`
     - `dot.Label` (`pal.Text`, bold, truncated cleanly)
     - If `dot.Status != ""`: `" · " + dot.Status` (`pal.SemanticColor(dot.Status)`, bold)
     - If room remains: `"   enter open · ; actions · esc clear"` (`pal.Muted`)

### 3.3 Strictly Encapsulated `DotStrip` Controller & `(*App)` Helpers (`internal/app/dots.go`)

`DotStrip` is registered in `StatefulStructs()`, has **zero exported fields**, and **zero anonymous struct embeddings**:

```go
type DotStrip struct {
	owner    domain.Ref
	items    []domain.DotSpec
	focusIdx int    // -1 = no dot focused
	loading  bool
	errMsg   string
}

func NewDotStrip() *DotStrip // returns &DotStrip{focusIdx: -1}
```

#### Exact `DotStrip` Method Contract

| Method | Exact Behavior |
|---|---|
| `Sync(owner domain.Ref, items []domain.DotSpec)` | Copies `items`. Clears `loading = false`, `errMsg = ""`. If `owner != d.owner`, sets `d.owner = owner` and resets `d.focusIdx = -1`. If `owner == d.owner`, clamps `d.focusIdx`: if `len(items) == 0`, sets `-1`; else if `d.focusIdx >= len(items)`, sets `len(items) - 1`. |
| `SetLoading(owner domain.Ref)` | Sets `d.loading = true`, `d.errMsg = ""`. If `owner != d.owner`, sets `d.owner = owner`, `d.items = nil`, `d.focusIdx = -1`. |
| `SetError(owner domain.Ref, msg string)` | Sets `d.owner = owner`, `d.loading = false`, `d.errMsg = msg`, `d.focusIdx = -1`. |
| `Step(delta int) bool` | If `d.loading \|\| d.errMsg != "" \|\| len(d.items) == 0`, sets `d.focusIdx = -1` and returns `false`. Otherwise steps through `[-1, 0..n-1]`:<br>• From `-1`: `delta > 0` -> `0`; `delta < 0` -> `n-1`.<br>• From `i >= 0`: `next := i + delta`; if `next < 0 \|\| next >= n` -> `-1` (cleanly exits dot focus back to parent record); else `next`.<br>Returns `true`. |
| `ClearFocus()` | Sets `d.focusIdx = -1`. |
| `HasFocus() bool` | Returns `d.focusIdx >= 0 && d.focusIdx < len(d.items) && !d.loading && d.errMsg == ""`. |
| `FocusIndex() int` | Returns `d.focusIdx` (`-1` when unfocused). |
| `Focused() (domain.DotSpec, bool)` | If `!d.HasFocus()`, returns `domain.DotSpec{}, false`. Else returns `d.items[d.focusIdx], true`. |
| `Count() int` | Returns `len(d.items)`. |
| `Items() []domain.DotSpec` | Returns a defensive copy of `d.items`. |
| `Owner() domain.Ref` | Returns `d.owner`. |
| `IsLoading() bool` | Returns `d.loading`. |
| `Error() string` | Returns `d.errMsg`. |
| `Summary() string` | Returns `""` when unfocused; else `fmt.Sprintf("DOT %d/%d · %s · %s", d.focusIdx+1, len(d.items), d.items[d.focusIdx].Kind, d.items[d.focusIdx].Label)`. |

#### `(*App)` Reusable Helpers in `internal/app/dots.go`
All helpers call `a.ui.dots` exclusively via `DotStrip` methods:
- `dotStyle() domain.DotStyle`: reads setting `ui.dot_style` via `domain.ParseDotStyle(...)`.
- `dotProps() []string`: reads setting `ui.dot_props` via `domain.ParseDotProps(...)`.
- `dotMax() int`: reads setting `ui.dot_max` via `a.settingInt("ui.dot_max", 8)`, clamped `[1, 24]`.
- `dotsForRecord(rec domain.Record) []domain.DotSpec`:
  - Uses epoch-cached `a.ui.cache.dotRecords` + `a.ui.cache.dotRels` + `a.ui.cache.schemas` (**0 SQLite queries per frame!**).
  - Also injects any live `a.mux.List()` panes referencing `rec.ID` (when `rec.Kind == "task"`, or `rec.StringProp("paneId")` lookup fallback for ephemeral live panes not yet persisted in SQLite) so live panes always appear as Dots!
  - Calls `domain.BuildDotSpecs(...)`.
- `syncFocusedDots()`:
  - Called before `currentFacts()` in `renderAndFlush` and `handleKey`.
  - If `a.ui.cache.dotLoadErr != ""`: calls `a.ui.dots.SetError(ref, a.ui.cache.dotLoadErr)`.
  - Else if `rec, ok := a.focusedRecord(); ok`: calls `a.ui.dots.Sync(rec.Ref(), a.dotsForRecord(rec))`.
  - Else: calls `a.ui.dots.Sync(domain.Ref{}, nil)`.
- `openDotTarget(ref domain.Ref) error`:
  - Verifies target exists (live `mux.Get(ref.ID)` for `pane`, OR `a.store.Get(ctx, ref)`). If missing, clears dot focus and returns `fmt.Errorf("target %s no longer exists", ref)`.
  - Clears Dot focus (`a.ui.dots.ClearFocus()`).
  - Routing:
    - `ref.Kind == "pane"` and live in `a.mux`: jumps to `pageAgents` with `a.ui.agentIdx` set to that pane's index in `visibleWorkspacePanes()` (clearing `agentWorkspaceTask` filter if needed so the pane is visible) and sets status `"Opened pane " + p.Title`.
    - `ref.Kind == "question"`: calls `a.openQuestionsPageFor(rec)`.
    - All other nouns (or exited/non-live pane): calls `a.openRecordShow(ref)`.
- `dotActionTarget() (domain.Record, bool)`:
  - If `dot, ok := a.ui.dots.Focused(); ok`: returns cached/store record (or `paneToRecord` for live mux pane).
- `drawRecordDotStrip(x, y, maxW int, rec domain.Record, isSelected bool, rowBG vt.Color, pal render.Palette, emptyHint string) int`:
  - Single reusable 1-line helper any page can call! Computes `dots := a.dotsForRecord(rec)`, determines `focusIdx := -1` (or `a.ui.dots.FocusIndex()` when `isSelected && a.ui.dots.Owner() == rec.Ref()`), and delegates to `render.DrawDotStrip(...)`.

---

## 4. Slice 3 (`S3`): Catalog Actions, Bindings, Headless Dispatch & Wiring Map

### 4.1 6 First-Class Catalog Actions (`internal/catalog/builtins.go`)

All 6 actions live in `BuiltinActions()` -> 100% automatic 5-surface parity (Keymap, `:`, `?`, CLI `bright dot <verb>`, MCP `tools/list` + `tools/call`):

| Action ID | Noun | Verb | Mode | DefaultKey | When | Params (`ref` annotated!) | Headless CLI/MCP Behavior |
|---|---|---|---|---|---|---|---|
| `dot.list` | `dot` | `list` | `normal` | *(none)* | `""` | `kind` (`ref`, `targetKind: "noun"`, required), `id` (`ref`, `targetKindFrom: "kind"`, required) | Resolves `[]domain.DotSpec` via `store.ResolveDots` respecting `ui.dot_props`; returns `Data: map[string]any{"owner": ref, "style": style, "dots": dots, "count": len(dots)}`. |
| `dot.next` | `dot` | `next` | `normal` | `.` | `""` | *(none)* | TUI: `a.ui.dots.Step(1)` (or non-error status if empty / `off`). Headless: returns informative non-error message `"dot.next is an interactive TUI focus action"`. |
| `dot.prev` | `dot` | `prev` | `normal` | `,` | `""` | *(none)* | TUI: `a.ui.dots.Step(-1)`. Headless: informative message. |
| `dot.open` | `dot` | `open` | `normal` | `g d` | `dotFocused` | `kind` (`ref`, `targetKind: "noun"`, optional), `id` (`ref`, `targetKindFrom: "kind"`, optional) | TUI: opens focused Dot (or explicit `kind`/`id` if supplied) via `openDotTarget`. Headless: requires `kind` & `id`, validates record exists in store, returns `Data: map[string]any{"opened": ref, "record": rec}`. |
| `dot.clear` | `dot` | `clear` | `normal` | *(none)* | `dotFocused` | *(none)* | TUI: `a.ui.dots.ClearFocus()` + status `"Cleared dot focus"`. Headless: informative message. |
| `dot.cycle_style` | `dot` | `cycle_style` | `normal` | `g D` | `""` | `style` (`string`, `Enum: ["blocks", "labels", "off"]`, optional) | Persists new `value` on `setting:ui.dot_style` (either explicit `style` or `NextDotStyle(cur)`). Undoable via `record.undo`! Returns `Data: map[string]any{"style": next}` and `Message: "Dot style -> " + next`. |

**Binding Hygiene Update in `internal/catalog/builtins.go`:**
- Update `pane.attach` (line 332): set `When: "!dotFocused"` so `enter` binds cleanly to `pane.attach` when `!dotFocused` and to `dot.open` when `dotFocused` with **ZERO** key clashes in either state!

### 4.2 Data-Driven Binding Addition (`internal/catalog/bindings.go`)

Add to `bindingJSON`:
```json
{"id":"bind.dot.open.enter","key":"enter","mode":"normal","action":"dot.open","label":"open dot","when":"dotFocused","priority":80}
```

### 4.3 Headless Dispatcher (`internal/dispatch/handlers_dots.go` + `internal/dispatch/handlers.go`)

- Route `case "dot.list", "dot.next", "dot.prev", "dot.open", "dot.clear", "dot.cycle_style":` in `handlers.go` -> `d.dispatchDotAction(ctx, actionID, args)`.
- Note: `dot.cycle_style` mutates `setting:ui.dot_style` in the store directly in `dispatchDotAction` (not swallowed as UI-only!) so `u` (`record.undo`), CLI `bright dot cycle_style`, MCP `dot.cycle_style`, and TUI `g D` share one atomic code path!
- `dot.next`, `dot.prev`, `dot.clear`, and TUI-mode `dot.open` (when `uiHook != nil`) route through `uiHook` when attached; `dot.open` with explicit `kind`+`id` works headlessly without a TUI.

### 4.4 Complete TUI Wiring Map

| File | Exact Wiring Point | Behavior |
|---|---|---|
| `internal/app/state.go` | `uiState.dots *DotStrip` (init `NewDotStrip()` in `newUIState()`).<br>`dataCache.dotRels []domain.Relation`, `dataCache.dotRecords map[domain.Ref]domain.Record`, `dataCache.dotLoadErr string`.<br>`refreshCacheIfNeeded()`: loads `AllRelations` once per epoch & indexes all cached records by `domain.Ref` (plus any store records referenced by relations not in standard lists).<br>`baseFacts()`: populates `DotFocused`, `DotCount`, `DotKind`, `DotID` via `a.ui.dots` methods. | Zero SQLite queries on steady-state render frames; truthful read-only `Facts` for keymap guards & Inspector. |
| `internal/app/app.go` | 1. `renderAndFlush` & `handleKey`: call `a.syncFocusedDots()` right after `refreshCacheIfNeeded()`.<br>2. `handleNormalKey` Esc block (line 664): after clearing prefixes (`vimCount`/`winPrefixPending`/`keymap.Pending()`), if `!hadPrefix && a.ui.dots.HasFocus()`, call `a.ui.dots.ClearFocus()`, `a.setStatus("Cleared dot focus", false)`, and `return` (preserving active `/` search!).<br>3. `handleNormalKey` `enter` case (line 847): guard page-default `enter` with `if a.ui.dots.HasFocus() { break }` so `resolveKey` dispatches `bind.dot.open.enter` -> `dot.open`!<br>4. `handleUIAction`: handle `dot.next`, `dot.prev`, `dot.open`, `dot.clear`. (`dot.cycle_style` executes directly through `Dispatcher` -> store epoch bumps -> `refreshCacheIfNeeded()` re-renders immediately!).<br>5. `drawBottomBar`: when `a.ui.dots.HasFocus()`, draw a `pal.Focus` badge `"DOT"` + `a.ui.dots.Summary()` before bindings. | Strict Esc unwind ladder; unified `enter` routing via keymap; always-visible focus feedback even when Inspector is hidden (`I`). |
| `internal/app/overlays.go` | 1. `drawInspector` (after Minor Modes / Top Actions): draw `DOTS (N)   ,/. focus · g D style` header + `a.drawRecordDotStrip(..., emptyHint: "No linked dots (g r to relate)")`; if `a.ui.dots.HasFocus()`, render `FOCUSED DOT` block via `render.DrawDotDetail` (or stacked kind/title/status/hints fitting 33-col width).<br>2. `overlayActionsList(facts)`: when `a.ui.overlay == overlayActions && a.ui.dots.HasFocus()`, resolve target record's enabled minor modes (`targetKind == focusedDot.Kind`) + `"normal"` actions.<br>3. `drawOverlay` (`overlayActions` title): when `a.ui.dots.HasFocus()`, show `"Contextual Actions · " + dot.Label + " (;)"`.<br>4. `handleOverlayKey` (`overlayActions` `enter`): when `a.ui.overlay == overlayActions && a.ui.dots.HasFocus()`, call `a.paletteActionForTarget(chosen, dotTarget, true)` so the action runs on the focused Dot's record! | Universal Dots visibility on **every** page via Inspector; true Dot-scoped `;` rich actions. |
| `internal/app/forms.go` | Extract `paletteActionForTarget(sp catalog.ActionSpec, rec domain.Record, hasRec bool)` from `paletteAction(sp)`; `paletteAction(sp)` simply calls `rec, ok := a.focusedRecord(); a.paletteActionForTarget(sp, rec, ok)`. | Zero code duplication between parent-scoped `:` / `;` and Dot-scoped `;`. |
| `internal/app/pages_focus_feed.go` | `measureFeedCard` & `drawFeedPage`: when `a.dotStyle() != domain.DotStyleOff` and `len(a.dotsForRecord(tr)) > 0`, reserve 1 bottom row inside the Turn card for `a.drawRecordDotStrip(...)` (plus 1 row directly below the selected card for `render.DrawDotDetail` when `selected && a.ui.dots.HasFocus()`). | Compact mixed-type Dot strip on every populated Feed card (matching `mtm-v2`). |
| `internal/app/pages_agents_tasks.go` | `drawTasksPage`: when `a.dotStyle() != domain.DotStyleOff`, for the selected task row (when `len(a.dotsForRecord(tk)) > 0`), render a clean 1-line indented sub-row via `a.drawRecordDotStrip(...)` (and 1-line `render.DrawDotDetail` when `a.ui.dots.HasFocus()`), accounted in `computeVariableScrollWindow`. | Clean 1-call integration; zero interference with future `task-06f1cb45` Tasks page redesign. |
| `internal/app/show_page.go` | `drawShowPage`: right beneath the hero subtitle/tags row (when `a.dotStyle() != domain.DotStyleOff`), render `a.drawRecordDotStrip(..., emptyHint: "")` + focused detail line when `a.ui.dots.HasFocus()`. | Instant neighborhood Dot bar on every Record Show page. |

---

## 5. Complete UI State Specification (`empty` / `loading` / `populated` / `error` / `esc`)

| State | Trigger / Condition | Inline Surfaces (Feed / Tasks / Show) | Right Inspector Rail | Bottom Status Bar & Keys |
|---|---|---|---|---|
| **`empty`** | Focused record has 0 resolvable linked refs/relations (or all refs are self/dangling). | Zero extra rows drawn (no empty brackets, no wasted height). | `DOTS (0)` header + muted italic `"No linked dots (g r to relate)"`. | `.` / `,` leave `FocusIndex() == -1`, set non-error status `"No linked dots on <title>"`. `g d` / `dot.open` not active (`dotFocused=false`). |
| **`loading`** | `DotStrip.IsLoading() == true` (cache hydrating or explicit loading state). | Inline cards stay stable (no layout jump); Show header draws `"··· loading dots"` in muted italic. | `DOTS (…)` header + `"··· loading dots"` in muted italic. | `.` / `,` safely no-op with non-error status `"Loading linked dots…"`; zero panic; transitions cleanly to `populated`/`empty` on next `Sync`. |
| **`populated`** | Focused record has `1..N` resolvable deduplicated `DotSpec`s. | • `blocks`: 3-cell `" " + mid + " "` semantic-BG blocks + 1-cell gap, capped by `ui.dot_max` & width with `‹` / `+N` focus-windowing.<br>• `labels`: `"● <label>  "` chips.<br>• `off`: 0 cells drawn.<br>• Focused Dot uses exclusive `pal.Focus` BG + `pal.Bg` bold ink + `↳` detail line underneath. | `DOTS (N)` strip + `FOCUSED DOT` detail block (kind badge, title, status, hints) when a Dot is focused. | • `.` steps `-1 -> 0 -> ... -> N-1 -> -1`.<br>• `,` steps `-1 -> N-1 -> ... -> 0 -> -1`.<br>• `enter` / `g d` opens focused Dot (`pane` -> Agents, `question` -> Questions, else Show) and clears Dot focus.<br>• `;` opens Dot-scoped Contextual Actions.<br>• `g D` cycles `blocks -> labels -> off -> blocks` (persisted & undoable).<br>• Bottom bar shows `DOT i/N · <kind> · <label>` badge when focused.<br>• Moving `j`/`k` to another record auto-resets `focusIdx = -1`. |
| **`error`** | Store relation query fails (`dotLoadErr != ""`), OR `dot.open` targets a deleted/missing record, OR `ui.dot_style` holds an invalid string. | • Store error: Show header draws `"! Dots unavailable: <msg>"` in `pal.Rose`; Feed/Tasks stay readable without crashing.<br>• Invalid `ui.dot_style`: silently falls back to `"blocks"`.<br>• Dangling single ref: omitted cleanly while valid sibling dots still render. | `DOTS (!)` header + `"! Dots unavailable: <msg>"` in `pal.Rose`. | • `.` / `,` set red error status (`statusIsErr=true`).<br>• `dot.open` on missing target clears stale focus and shows red error status `"Cannot open dot: target … no longer exists"` (never navigates to a blank Show page). |
| **`esc`** | User presses `Esc` while in any state. | Focused Dot highlight immediately returns to semantic BG; `↳` detail line disappears. | `FOCUSED DOT` section collapses; parent record Inspector remains intact. | Strict priority ladder:<br>1. Open overlay (e.g. `;` Actions): standard 2-step overlay Esc (INSERT -> NORMAL -> close overlay, preserving Dot focus).<br>2. Pending vim count / `ctrl+w` / chord prefix: clears prefix ONLY (preserving Dot focus).<br>3. Active Dot focus (`dotFocused=true`): clears Dot focus (`cursor = -1`), sets `"Cleared dot focus"`, **does NOT clear active `/` search filter**.<br>4. No Dot focus: clears active `/` search filter (existing behavior unchanged). |

---

## 6. Observable Acceptance Criteria (`AC-1`..`AC-12`)

Every criterion maps 1:1 to deterministic tests in `lockedFiles[]`:

- **`AC-1` (5-Surface Parity & Typed Ref Params):**
  - `catalog.NewDefault()` exposes `dot.list`, `dot.next`, `dot.prev`, `dot.open`, `dot.clear`, `dot.cycle_style`.
  - Every action is reachable via `Catalog.FindByNounVerb("dot", <verb>)` (CLI), `mcp.NewServer(cat, disp).Tools()` (MCP `tools/list`), and `TestReferenceParamsDeclareTheirTarget` passes with zero errors.
- **`AC-2` (Clash-Free Keybindings in Both Focus States):**
  - `keymap.NewResolver` binds `.` -> `dot.next`, `,` -> `dot.prev`, `g d` -> `dot.open` (`when: "dotFocused"`), `enter` -> `dot.open` (`when: "dotFocused"`, `priority: 80`), `g D` -> `dot.cycle_style`.
  - Across every page (`focus`, `feed`, `agents`, `tasks`, `pipelines`, `data`, `config`) and every noun kind, **both** `DotFocused: false` AND `DotFocused: true` produce **zero** binding clashes (specifically `enter` resolves to `pane.attach` when `kind=="pane", DotFocused: false` and to `dot.open` when `kind=="pane", DotFocused: true`).
- **`AC-3` (Opt-Out Settings Seeded & Editable):**
  - `store.SeedDefaults` seeds `setting:ui.dot_style` (`"blocks"`, enum `blocks|labels|off`), `setting:ui.dot_props` (string), and `setting:ui.dot_max` (`8`, int).
  - Executing `dot.cycle_style` via `Dispatcher.Execute` cycles `blocks -> labels -> off -> blocks` in SQLite; passing `{"style":"labels"}` sets `"labels"` directly; `record.undo` restores the previous value.
- **`AC-4` (Headless `dot.list` Deduplication, Ordering & Dangling-Ref Resilience):**
  - Given a task linked via both `props` (`parentId`) and `relations` (to a `pr`, `document`, `pane`, plus a self-ref and a deleted/dangling target), `Dispatcher.Execute(ctx, "dot.list", {"kind":"task","id":...})` returns a deduplicated list containing every valid neighbor with non-empty `glyph`, `color`, `label` (never raw broken IDs), zero self-refs, and zero dangling refs.
  - On an isolated record with no links, `dot.list` returns `count: 0` with zero error.
- **`AC-5` (Exclusive Focus Color & Encapsulation Contract):**
  - `archtest.StatefulStructs()` includes `"internal/app/dots.go": {"DotStrip"}`.
  - `TestStrictEncapsulationBoundaries` (`CheckStatefulStructs` + `CheckCrossReceiverAccess`) passes with **0 violations**.
  - `TestExclusiveFocusColor` passes AND no status/noun combination passed to Dot rendering ever emits `Palette.Focus` (`#FF2E97`) or `Palette.FocusBg` (`#361433`) for an unfocused Dot; a focused Dot emits `Palette.Focus` (`#FF2E97`).
- **`AC-6` (Populated Rendering & Keyboard Stepping `,` / `.`):**
  - In TUI (`App.RenderFrame` on `[2] Feed`, `[4] Tasks`, `[9] Show`, and Right Inspector on seeded demo data), a record with linked neighbors renders its `DOTS (` strip in the Inspector and inline strip on Feed/Tasks/Show.
  - Pressing `.` focuses Dot 0 (renders `DOT 1/N`, `↳`, and `enter open · ; actions · esc clear`); pressing `.` `N` times wraps cleanly back to unfocused (`-1`); pressing `,` from unfocused enters Dot `N-1`.
- **`AC-7` (Deep-Link Opening via `enter` and `g d`):**
  - Focusing a `document` or `pr` or `task` Dot and pressing `enter` (or `g d`) navigates to that record's Show page (`pageShow`) displaying its title and clears Dot focus.
  - Focusing a live `pane` Dot and pressing `enter` navigates to `[3] Agents` focused on that pane and clears Dot focus.
  - Focusing a `question` Dot and pressing `enter` navigates to `[8] Questions` for that question and clears Dot focus.
- **`AC-8` (Dot-Scoped Contextual Actions via `;`):**
  - Focusing a `pr` Dot on a task and pressing `;` opens Contextual Actions displaying `minor.pr` actions (e.g. `PR diff` / `approve PR`) scoped to that PR record, and executing an action mutates the PR record (not the parent task).
- **`AC-9` (Opt-Out `ui.dot_style` Live Switching: `blocks` / `labels` / `off`):**
  - Pressing `g D` cycles `blocks` -> `labels` (renders `● <label>` chips in frame) -> `off` (omits Dot strip in frame, `.` shows `"Dots hidden"` hint) -> `blocks` (restores 3-cell blocks), persisted in `setting:ui.dot_style`.
- **`AC-10` (Empty, Error & Deleted-Target States):**
  - Focused isolated record renders `"No linked dots"` in Inspector and 0 inline rows; pressing `.` keeps focus unfocused and sets non-error status without crashing.
  - Deleting a Dot's target record before `dot.open` returns a descriptive error (headless `Dispatcher.Execute`) and shows an error status in TUI without navigating to a blank page.
  - Setting `ui.dot_style` to an invalid value `"bogus"` falls back cleanly to `"blocks"` without panicking.
- **`AC-11` (Exact `Esc` Unwind Ladder & Parent Row Change Reset):**
  - With an active `/` search filter AND a focused Dot:
    - First `Esc` clears Dot focus (`Cleared dot focus`) while **preserving** the `/` search filter!
    - Second `Esc` clears the `/` search filter!
  - With a focused Dot AND `;` Actions overlay open:
    - First `Esc` switches modal INSERT -> NORMAL; second `Esc` closes modal (returning to page); next `Esc` clears Dot focus.
  - Moving parent row (`j`/`k`) while a Dot is focused automatically resets Dot focus to `-1` (never leaks stale focus onto the next record).
- **`AC-12` (Zero-Lag 60Hz Performance Budget):**
  - Rendering 60 consecutive frames at `200×56` with populated Dots visible on Feed, Tasks, and Inspector averages `< 5ms/frame` (preserving `TestAppAllSevenPagesOverlaysAndZeroLagPerf`).

---

## 7. Verification Gates (S4 / S5 / S6)

- **S4 Automated Gate:**
  - `GOWORK=off go vet ./...`
  - `GOWORK=off go test -count=1 ./internal/archtest ./internal/keymap ./internal/render ./internal/domain ./internal/store ./internal/dispatch ./internal/app`
- **S5 UX & 1-by-1 QA Checklist (isolated trial binary):**
  1. Launch trial binary (`--demo`), verify Inspector `DOTS (N)` strip renders on `[1] Focus`, `[2] Feed`, `[4] Tasks`, and `[9] Show`.
  2. Press `.` / `,` to step across Dots — verify exclusive magenta `Focus` block highlight, `↳` detail line, and bottom bar `DOT i/N` badge.
  3. Press `enter` on a linked `task`/`pr`/`doc` Dot -> opens its Show page; press `backspace` -> returns cleanly.
  4. Press `;` on a focused Dot -> verify Contextual Actions target the Dot's noun minor mode.
  5. Press `g D` -> verify live toggle `blocks` -> `labels` -> `off` -> `blocks`, then `u` to undo.
  6. Filter with `/`, focus a Dot with `.`, press `Esc` once (clears Dot focus, keeps filter), press `Esc` again (clears filter).
  7. Inspect empty record (0 links) -> verify clean empty hint and zero stray rows.
- **S6 Architecture & Encapsulation Review:**
  - Confirm `S1 ∪ S2 ∪ S3` untouched `lockedFiles[]`, `DotStrip` zero exported fields + zero cross-receiver private access, zero hardcoded noun switches, zero raw IDs in prompts, zero SQL queries per frame in `RenderFrame`.

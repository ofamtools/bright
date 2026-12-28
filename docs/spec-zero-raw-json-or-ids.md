# Specification: Zero Raw JSON or IDs — Universal Human Label & Fuzzy Pickers

- **Task:** `task-dffa66c8` — Zero raw JSON or IDs: universal human label & fuzzy pickers
- **Subtasks:**
  - `task-71471b0e` — Ensure every noun schema & record has a searchable human label field
  - `task-758ed592` — Audit all overlays & prompts to remove raw JSON or ID entry in favor of pickers/forms
  - `task-c4a5623e` — Support human-label fuzzy resolution in CLI flags alongside IDs
- **Core UX Rule:** Users must **NEVER** be expected to type raw JSON (`{"a":1}` / `["x"]`), key=value syntax (`status=done`), space-delimited command formats (`claude my-pane`, `agent step-name`), or raw record IDs (`task-08`, `pipe-tdd-7step`, `run-tdd-3`) anywhere in `bright`. Every record across all nouns exposes a human-readable searchable/filterable label field, and every action argument or reference selector uses fuzzy autocomplete pickers or structured field forms.
- **Architectural Laws:** Complete Transparency (zero hidden fields — `id` remains visible & inspectable in Inspector `AllProperties()` and Data table, just never required to be typed), Single Reusable Modal Container (zero per-feature `*_modal.go` subclasses), Data-Driven System (`NounSchema.LabelProp`, `PropertySpec`, and `catalog.ParamSpec` drive every picker, form, CLI flag, and MCP tool generically), Strict Encapsulation (`TestStrictEncapsulationBoundaries`), 5-Surface Catalog Parity (`TestSurfaceParity`), Zero Binding Clashes (`TestNoBindingClashes`), and `[` / `]` Page-Switch Exclusivity (`TestPageSwitchBindingHygiene`).

---

## 1. Disjoint `ownedGlobs` & Execution Ownership

Each subtask owns a strictly disjoint file set (`S1 ∩ S2 = ∅`, `S1 ∩ S3 = ∅`, `S2 ∩ S3 = ∅`, and `(S1 ∪ S2 ∪ S3) ∩ LockedTests = ∅`).
In the 7-step TDD pipeline, **Step 2 (Red TDD Contract)** authors and locks the `lockedFiles[]` test suite before production edits; **Step 3 (Hill-Climb Impl)** implements `task-71471b0e`, `task-c4a5623e`, and `task-758ed592` strictly inside their `ownedGlobs` without touching any locked test file.

| Owner / Subtask | Role | `ownedGlobs` (Strictly Disjoint) | Constraints & Preservation Notes |
|---|---|---|---|
| `task-71471b0e` | Universal `LabelProp` schema metadata, shared fuzzy matcher, label guarantee on create, seeded defaults/demo/pipeline runs, `Store.ResolveRef` & `Store.SearchFuzzy` | `internal/domain/schema.go`<br>`internal/domain/record.go`<br>`internal/domain/match.go` *(new)*<br>`internal/store/store.go`<br>`internal/store/seed.go`<br>`internal/store/demo.go`<br>`internal/pipeline/engine.go` | Preserve blank outliner task creation (`Store.Create` only auto-populates `labelProp` when the key is absent from `props`, never when explicitly passed as `""`). Keep zero exported fields on `store.Store` and `pipeline.Engine`. |
| `task-758ed592` | Universal `overlayForm` & structured KV/List editor inside single reusable modal, type-aware `record.set`, audit & replacement of all raw prompts/syntax/IDs, human-label display hygiene | `internal/app/forms.go` *(new)*<br>`internal/app/overlays.go`<br>`internal/app/app.go`<br>`internal/app/state.go`<br>`internal/app/motions.go`<br>`internal/app/pages_pipe_data_cfg.go`<br>`internal/app/pages_agents_tasks.go` | Preserve all existing Vim motions, Readline insert ops, Tasks outliner `o`/`O`/`enter`/`esc`/`backspace` rules, composer draft auto-save/undo/paste, and `<5ms` steady-state render budget. Keep zero exported fields on `App` and `uiState`. |
| `task-c4a5623e` | `catalog.ParamSpec` `ref`/`TargetKind`/`TargetKindFrom` annotations, universal Dispatcher ref resolution, CLI fuzzy flags & repeatable `--prop key=value`, MCP schema descriptions | `internal/catalog/catalog.go`<br>`internal/catalog/builtins.go`<br>`internal/dispatch/dispatcher.go`<br>`internal/dispatch/handlers.go`<br>`internal/cli/cli.go`<br>`internal/mcp/server.go` | Maintain 100% 5-surface parity (`len(mcpSrv.Tools()) == len(cat.All())`). Keep exact IDs and legacy `--props` JSON working for scripts/MCP while enabling human labels & `--prop key=val` everywhere. Zero exported fields on `Catalog`, `Dispatcher`, `Runner`, `Server`. |
| **Step 2 Contract Tests** (`lockedFiles[]`) | Deterministic failing behavioral, keystroke, CLI, dispatcher, store & architecture tests | `internal/store/labels_test.go` *(new)*<br>`internal/app/pickers_forms_test.go` *(new)*<br>`internal/cli/fuzzy_flags_test.go` *(new)*<br>`internal/dispatch/resolve_test.go` *(new)*<br>`internal/archtest/human_labels_test.go` *(new)* | Existing `*_test.go` files (`app_test.go`, `cli_test.go`, `store_test.go`, `dispatcher_test.go`, `architecture_test.go`, etc.) remain untouched and 100% green. |

---

## 2. Subtask 1 (`task-71471b0e`): Universal Searchable Human Label Field

### 2.1 `domain.NounSchema` & `domain.Record` Contracts (`internal/domain/schema.go`, `record.go`)

1. **`domain.NounSchema` (`internal/domain/schema.go`)**:
   - Add field `LabelProp string` (`json:"labelProp,omitempty"`) to `NounSchema`.
   - Add pure methods on `NounSchema`:
     ```go
     // EffectiveLabelProp returns the canonical searchable human-label property name for this noun.
     func (n NounSchema) EffectiveLabelProp() string

     // HasLabelProp reports whether Properties declares EffectiveLabelProp() as a string/text property.
     func (n NounSchema) HasLabelProp() bool

     // PropertySpec returns the PropertySpec matching name, if declared.
     func (n NounSchema) PropertySpec(name string) (PropertySpec, bool)
     ```
   - `EffectiveLabelProp()` precedence:
     1. If `strings.TrimSpace(n.LabelProp) != ""` -> return `strings.TrimSpace(n.LabelProp)`.
     2. Else scan `n.Properties` in order for the first property named `"title"`, `"name"`, or `"label"` -> return its `Name`.
     3. Else return `"title"`.
   - `HasLabelProp()` returns `true` iff `n.PropertySpec(n.EffectiveLabelProp())` exists AND its `Type` is `PropString` or `PropText`.

2. **`domain.Record` (`internal/domain/record.go`)**:
   - Add pure methods:
     ```go
     // Label returns the human-readable display label using labelProp first,
     // falling back to Title() if unset.
     func (r Record) Label(labelProp string) string

     // SearchText returns a single lowercase searchable string prioritizing Label(labelProp),
     // Title(), all scalar property values, Kind, and ID.
     func (r Record) SearchText(labelProp string) string
     ```
   - Expand `Record.Title()` fallback key order to:
     `[]string{"title", "name", "label", "plural", "taskTitle", "prompt", "subject", "summary", "url", "command"}`
     before falling back to `r.ID`. If the matched value contains newlines (e.g., multi-line `prompt`), `Title()` trims to the first non-empty line (up to 96 runes, appending `"…"` if truncated) so pickers and headers stay single-line and scannable.

3. **Shared Deterministic Fuzzy Matcher (`internal/domain/match.go`)**:
   One pure-data scoring engine shared by `store`, `dispatch`, `cli`, and `app` (zero duplicated `fuzzySubseq` loops):
   ```go
   const (
       ScoreExactID        = 1000
       ScoreExactLabel     = 900
       ScoreLabelPrefix    = 700
       ScoreLabelWord      = 600
       ScoreLabelSubstring = 500
       ScoreLabelFuzzy     = 300
       ScoreFieldSubstring = 150
       ScoreFieldFuzzy     = 50
   )

   // FuzzySubseq reports whether every rune of needle appears in order in haystack,
   // returning a compactness bonus in [0..99] (higher = tighter consecutive run).
   func FuzzySubseq(haystack, needle string) (bonus int, ok bool)

   // MatchRecord scores how well rec matches query using its schema labelProp.
   // Returns (score, true) on match or (0, false) on miss.
   func MatchRecord(rec Record, labelProp, query string) (int, bool)
   ```
   **Exact `MatchRecord` scoring rules (case-insensitive, trimmed `query`):**
   - Empty `query`: returns `(1, true)`.
   - Strip optional `rec.Kind + ":"` prefix from `query` when testing exact ID (`task:task-01` -> `task-01`).
   - Exact ID match (`strings.EqualFold(rec.ID, cleanQuery)`): `ScoreExactID` (`1000`).
   - Exact label match (`strings.EqualFold(lbl, q)` where `lbl := rec.Label(labelProp)`): `ScoreExactLabel` (`900`).
   - Label prefix match (`strings.HasPrefix(lowLbl, q)`): `ScoreLabelPrefix` (`700`) + length tie-breaker (`max(0, 50 - (len(lowLbl)-len(q)))`, clamped).
   - Label word-boundary substring match (match starts at index 0 or right after space/`-`/`_`/`/`/`·`/`.`): `ScoreLabelWord` (`600`).
   - Label substring match (`strings.Contains(lowLbl, q)`): `ScoreLabelSubstring` (`500`).
   - Label fuzzy subsequence (`bonus, ok := FuzzySubseq(lowLbl, q)`): `ScoreLabelFuzzy + bonus` (`300..399`).
   - Substring in `rec.ID` or `rec.SearchText(labelProp)`: `ScoreFieldSubstring` (`150`).
   - Fuzzy subsequence in `rec.SearchText(labelProp)`: `ScoreFieldFuzzy + bonus/2` (`50..99`).
   - Otherwise: `(0, false)`.

### 2.2 Complete Audit of All 21 Built-In Noun Schemas (`internal/store/seed.go`)

Every single built-in noun in `defaultNouns()` MUST explicitly declare `LabelProp` AND include that property as `domain.PropString` in `Properties` AND put it first (or lead column) in `Columns`:

| Noun Kind | `LabelProp` | Required Change in `internal/store/seed.go` |
|---|---|---|
| `task` | `"title"` | Set `LabelProp: "title"` |
| `pane` | `"title"` | Set `LabelProp: "title"` |
| `turn` | `"title"` | **Add** `LabelProp: "title"`, **add** `{Name: "title", Type: domain.PropString}` to `Properties`, update `Columns: []string{"title", "status", "harness", "taskId"}` |
| `pipeline` | `"title"` | Set `LabelProp: "title"` |
| `run` | `"title"` | **Add** `LabelProp: "title"`, **add** `{Name: "title", Type: domain.PropString}` and `{Name: "taskTitle", Type: domain.PropString}` to `Properties`, update `Columns: []string{"title", "status", "currentStep", "summary"}` |
| `step` | `"name"` | Set `LabelProp: "name"` (`name` already declared as `PropString`) |
| `document` | `"title"` | Set `LabelProp: "title"` |
| `snippet` | `"title"` | Set `LabelProp: "title"` |
| `question` | `"title"` | Set `LabelProp: "title"` |
| `profile` | `"title"` | Set `LabelProp: "title"` |
| `schedule` | `"title"` | Set `LabelProp: "title"` |
| `pomodoro` | `"title"` | Set `LabelProp: "title"` |
| `pr` | `"title"` | Set `LabelProp: "title"` |
| `slack_message` | `"title"` | Set `LabelProp: "title"` |
| `video` | `"title"` | Set `LabelProp: "title"` |
| `link` | `"title"` | Set `LabelProp: "title"` |
| `harness` | `"title"` | Set `LabelProp: "title"` |
| `mode` | `"title"` | Set `LabelProp: "title"` |
| `binding` | `"label"` | Set `LabelProp: "label"` (`label` already declared as `PropString`), update `Columns: []string{"label", "key", "mode", "action", "when"}` |
| `theme` | `"title"` | Set `LabelProp: "title"` |
| `setting` | `"title"` | Set `LabelProp: "title"` |
| `noun` | `"title"` | **Add** `LabelProp: "title"`, **add** `{Name: "title", Type: domain.PropString}` and `{Name: "labelProp", Type: domain.PropString}` to `Properties`, update `Columns: []string{"title", "plural", "icon", "color", "minorMode"}` |

In `SeedDefaults(ctx, s)`:
- When seeding each `noun` record, persist `"title": n.Plural` and `"labelProp": n.EffectiveLabelProp()`.

In `SeedDemo(ctx, s)` (`internal/store/demo.go`) & `pipeline.Engine.RunForTask` (`internal/pipeline/engine.go`):
- Every seeded demo `turn` gets a concise human `"title"` (e.g., `"Wire Mode-2026 framebuffer"`, `"Verify CLI/MCP/Keymap parity"`, etc.).
- Every seeded demo `run` gets a human `"title"` (e.g., `"7-Step TDD · Add JSON & Markdown live file watcher"`).
- `pipeline.Engine.RunForTask` sets `runProps["title"]`: if `taskTitle != ""` -> `fmt.Sprintf("%s · %s", pipeRec.Title(), taskTitle)`, else `pipeRec.Title()`.

### 2.3 Store Label Guarantee, Fuzzy Search & Reference Resolution (`internal/store/store.go`)

1. **`RecordToNounSchema(rec domain.Record) domain.NounSchema`**:
   - Decode `ns.LabelProp = rec.StringProp("labelProp")`; if empty, `ns.LabelProp = ns.EffectiveLabelProp()`.
2. **`(s *Store) LabelPropForKind(ctx context.Context, kind string) string`**:
   - Looks up `noun:<kind>` schema record if present and returns `RecordToNounSchema(rec).EffectiveLabelProp()`; otherwise defaults to `"title"`.
3. **Universal Human Label Guarantee in `Store.Create`**:
   - Resolve `labelProp := s.labelPropForKindLocked(ctx, kind)` (or before tx lock).
   - **Critical rule (preserves Outliner blank tasks!):** Check `_, explicit := cleanProps[labelProp]`.
   - ONLY when `!explicit` (the caller did not provide `labelProp` at all):
     - Derive a human label in order:
       1. For `kind == "noun"`: `"plural"` prop, else capitalized `id`.
       2. For `kind == "run"`: combine `pipelineId`/`taskTitle` if present (e.g. `taskTitle`), else `"summary"`.
       3. For `kind == "binding"`: `"label"`, else `"action"` + `" (" + key + ")"`.
       4. General fallback across `cleanProps`: first non-empty string among `title`, `name`, `label`, `plural`, `taskTitle`, first line of `prompt` (truncated to 72 runes), `subject`, `summary`, `url`, `command`, `action`.
       5. Final fallback: `humanizeKind(kind) + " " + id` (never empty!).
     - Store into `cleanProps[labelProp]`.
   - Note: When `task` outliner `o`/`O` calls `Create(ctx, "task", "", map[string]any{"title": "", ...})`, `explicit == true`, so `title` stays `""` verbatim and `TestTasksDrawerFocusAndOutlinerEditing` remains 100% green.
4. **Fuzzy Search in `Store.List` & `Store.SearchFuzzy`**:
   - Upgrade `matchesSearch(rec, labelProp, needle)` in `Store.List` to return `true` whenever `_, ok := domain.MatchRecord(rec, labelProp, needle)` is true. When `q.Search != "" && q.SortBy == ""`, sort results descending by `MatchRecord` score (stable tie-break preserves `updated_at DESC`).
   - Add exported method:
     ```go
     func (s *Store) SearchFuzzy(ctx context.Context, kind, query string, limit int) ([]domain.Record, error)
     ```
5. **Deterministic Human-Label & ID Resolution (`Store.ResolveRef`)**:
   - Define typed ambiguity error in `internal/store/store.go`:
     ```go
     // ErrAmbiguous is wrapped by AmbiguousRefError when a fuzzy label matches multiple records equally.
     var ErrAmbiguous = errors.New("ambiguous reference")

     type AmbiguousRefError struct {
         Kind       string
         Query      string
         Candidates []domain.Record
     }

     func (e *AmbiguousRefError) Error() string
     func (e *AmbiguousRefError) Unwrap() error { return ErrAmbiguous }
     ```
     `Error()` formats clearly with up to 5 human labels + IDs, e.g.:
     `ambiguous task "pipeline": matches 3 records — "7-Step Deterministic TDD Pipeline Rollout" (task-05), "OFAM Pipeline..." (task-12); refine query or specify ID`
   - Add exported method:
     ```go
     // ResolveRef resolves a record of `kind` by exact ID, `kind:id`, exact case-insensitive
     // human label, or unambiguous fuzzy label match.
     func (s *Store) ResolveRef(ctx context.Context, kind, query string) (domain.Record, error)
     ```
   - **Exact resolution algorithm (zero ambiguity):**
     1. Trim `query`. If `query == ""` or `kind == ""` -> `ErrNotFound`.
     2. Strip optional `kind + ":"` prefix when checking exact ID.
     3. Try exact ID: `if rec, err := s.Get(ctx, domain.Ref{Kind: kind, ID: stripped}); err == nil { return rec, nil }`.
     4. Load all records of `kind` (`s.List(ctx, domain.Query{Kind: kind})`) and `labelProp := s.LabelPropForKind(ctx, kind)`.
     5. Check exact case-insensitive label matches (`strings.EqualFold(rec.Label(labelProp), query)`):
        - If exactly 1 -> return it.
        - If >1 -> return `&AmbiguousRefError{Kind: kind, Query: query, Candidates: exactMatches}`.
     6. Score all records via `domain.MatchRecord(rec, labelProp, query)`. Keep all with `ok == true`.
        - If 0 matches -> return `fmt.Errorf("%w: no %s matching %q", ErrNotFound, kind, query)`.
        - If 1 match -> return it.
        - Sort matches descending by `score`, then ascending by `len(rec.Label(labelProp))`, then ascending by `rec.ID`.
        - **Unambiguous winner rule:** if `matches[0].score - matches[1].score >= 200` (e.g., exact/prefix/word match beating a weaker substring/fuzzy hit) -> return `matches[0].rec`.
        - Otherwise -> return `&AmbiguousRefError{Kind: kind, Query: query, Candidates: top5}`.

---

## 3. Subtask 2 (`task-758ed592`): Complete Overlay & Prompt Audit + Universal Structured Forms & Pickers

### 3.1 Exhaustive Audit of Every Existing Interactive Prompt & Overlay in `internal/app/`

Every single interactive dialog/prompt in the codebase was audited. Here is the exact Before -> After contract for every single one:

| Action / Entry Point | Current Violation (`internal/app/app.go`) | New Zero-Raw-JSON/ID Behavior |
|---|---|---|
| `record.set` (`e` on any page/Inspector/Config/Data) | `openInputDialog("Edit Property on "+rec.Ref().String(), "Enter key=value...", "status=", ...)` — raw `ref`, raw `key=value`, raw IDs for `PropRef`, raw JSON for `PropJSON`, raw text for `PropEnum`/`PropBool`. | Opens **fuzzy Property Picker** (`"Edit Property · " + rec.Title()`) showing every property (core + schema + ad-hoc, zero hidden fields!) with type badge + human-resolved value, plus `"+ Add custom property…"` item.<br>• `PropEnum` -> fuzzy Enum Picker<br>• `PropRef` -> fuzzy Record Picker over `TargetKind` (human labels + `"(none / clear)"`)<br>• `PropBool` -> 2-option Picker (`true` / `false`)<br>• `PropJSON` -> Structured KV / List Editor (`overlayForm`, zero `{}`/`[]` syntax)<br>• Scalar (`string`/`text`/`int`/`path`/`url`/`color`/`datetime`/`tags`) -> clean single-field `overlayInput` titled `"Set <prop> on <rec.Title()>"` prefilled with current value<br>• `"+ Add custom property…"` -> 2-field `overlayForm` (`Property Name`, `Value`) |
| `pane.spawn` (`n` on Agents, `s` on `minor.pane`, Palette) | `openSpawnDialog()`: `"Format: harness [title] (claude \| codex \| ...)"` — space-delimited syntax, no task selector. | Opens **Structured Form (`overlayForm`: `"Spawn Agent Pane"`)** with fields:<br>1. `Harness` (`ref` -> fuzzy picker over `harness` records, default `claude`)<br>2. `Title` (`string`, optional)<br>3. `Task` (`ref` -> optional fuzzy picker over `task` records + `"(none)"`)<br>4. `Prompt` (`string`, optional initial prompt) |
| `step.create` (`o` in Pipelines steps, Palette) | `openAddStepDialog()`: `"Format: kind name (agent\|shell\|gate\|record)"` — space-delimited syntax. | Opens **Structured Form (`overlayForm`: `"Add Step · " + selPipe.Title()`)** with fields:<br>1. `Step Kind` (`enum` -> fuzzy picker `agent \| shell \| gate \| record`, default `agent`)<br>2. `Name` (`string`, required)<br>3. `Harness` (`ref` -> fuzzy picker over `harness`, default `claude`)<br>4. `Prompt / Command` (`string`, maps to `command` when `shell`, `expect` when `gate`, `action` when `record`, else `prompt`) |
| `record.create` (`n` on Focus/Tasks/Data/Pipelines/Config or Palette) | Hardcodes `kind := "task"` outside Data/Agents; single raw title input; Palette invocation ignores noun choice or schema fields. | When `kind` is missing (invoked from Palette) -> first opens **fuzzy Noun Picker** over all `schemas` (showing icon + human `Title`/`Plural`).<br>Once `kind` is known -> opens **Structured Form (`overlayForm`: `"Create " + schema.Title`)** populated from `schema.Properties` (leading with `LabelProp` required, plus `enum`/`ref`/`bool`/scalar fields; omits `PropJSON` raw boxes or renders KV sub-editor). On `[4] Tasks` / Tasks Drawer, `o`/`O` inline outliner remains instant and unchanged! |
| `noun.define` (`g N` or Palette) | Single input `"Enter singular noun kind"` — no structured icon/color/label fields. | Opens **Structured Form (`overlayForm`: `"Define New Noun"`)** with fields: `Kind` (`string`, required), `Plural` (`string`, optional auto-derived), `Label Field` (`string`, default `title`), `Icon` (`string`, default `◆`), `Color` (`enum` picker: `amber`, `blue`, `cyan`, `emerald`, `magenta`, `pink`, `rose`, `violet`, default `cyan`), `Description` (`string`). |
| `pane.send` (`p` on pane) | Dialog title `"Prompt Pane " + rec.ID` (raw ID). | Dialog title `"Prompt Pane · " + rec.Title()` (human label). Plain text prompt input (no syntax). |
| `question.answer` (`a` on question, or from `V` artifacts picker) | Always opens raw text input even when `question.choices` is populated. | If `rec.Props["choices"]` has options -> opens **fuzzy Choice Picker** listing each choice + `"✎ Custom answer…"` (which opens plain text input). If no choices -> plain text input titled `"Answer · " + truncateTitle(rec.Title(), 46)`. |
| `link.attach_task` (`t a` on link, Palette) | Never prompted in TUI — silently attached to `tasks[0]` in handler! | Opens **fuzzy Task Picker** (`"Attach Link to Task · " + rec.Title()`) using `a.taskPickerItems(false)`. |
| `pipeline.run` (from Palette/Actions without focused pipeline, or `r` on Pipelines) | From Palette without `id`, failed with error; no task selection from Palette. | If `id` missing -> opens **fuzzy Pipeline Picker** -> executes (or optional Task Picker when invoked via `task.run_pipeline`, which already opens fuzzy Pipeline Picker). |
| **Any Catalog Action Invoked from Command Palette (`:`) or Contextual Actions (`;`)** (`relation.add`, `record.show`, `record.delete`, `task.create`, `schedule.create`, `question.ask`, `turn.reply`, `slack.reply`, `pipeline.status`, `ui.page.goto`, `ui.minor_mode.toggle`, etc.) | Executed immediately with `nil` args -> failed with `"id is required"` / `"fromKind is required"` / `"title is required"`! | **Universal Data-Driven Action Form (`openActionForm(spec, prefilled)`):**<br>• Prefills `id`/`kind` from focused record when `focusedRecord().Kind` matches the action's target kind.<br>• If all required params are satisfied and action is non-prompting (e.g. `task.cycle_status`, `turn.toggle_star`, `ui.theme.cycle`), executes immediately.<br>• If **exactly 1 missing required param** and it is `ref`, `enum`, or `bool`: opens `overlayPicker` directly (1-step zero-friction!).<br>• Otherwise (1+ missing scalar params or 2+ missing/editable params): opens `overlayForm` built dynamically from `spec.Params` — every `Type=="ref"` field uses fuzzy record picker over `TargetKind` (or dynamic `TargetKindFrom` sibling field!), every `Enum` uses fuzzy enum picker, every `bool` toggles, every `json` uses structured KV editor! |

### 3.2 Single Reusable Modal Container Extension (`internal/app/state.go`, `forms.go`, `overlays.go`, `motions.go`)

No separate modal class or second overlay renderer — extend the single reusable `overlayKind` in `internal/app/state.go`:

```go
const (
    overlayNone    overlayKind = ""
    overlayPalette overlayKind = "palette"
    overlayActions overlayKind = "actions"
    overlayHelp    overlayKind = "help"
    overlayInput   overlayKind = "input"
    overlayPicker  overlayKind = "picker"
    overlayForm    overlayKind = "form"
)
```

All new form types in `internal/app/forms.go` are **unexported** (zero exported fields on `App` or `uiState`):

```go
type formFieldKind string

const (
    fieldText formFieldKind = "text"
    fieldInt  formFieldKind = "int"
    fieldBool formFieldKind = "bool"
    fieldEnum formFieldKind = "enum"
    fieldRef  formFieldKind = "ref"
    fieldKV   formFieldKind = "kv"   // structured map[string]any editor (replaces raw JSON objects)
    fieldList formFieldKind = "list" // structured []string editor (replaces raw JSON arrays)
)

type formField struct {
    name           string
    label          string
    kind           formFieldKind
    required       bool
    value          string            // canonical value (ID for ref, "true"/"false" for bool, scalar for text/int/enum)
    display        string            // human display label (for ref: target record's Label; for kv/list: summary e.g. "2 entries")
    options        []string          // for fieldEnum
    targetKind     string            // for fieldRef
    targetKindFrom string            // sibling field name providing dynamic targetKind (e.g. "kind", "fromKind", "toKind")
    allowClear     bool              // show "(none / clear)" in ref picker for optional refs
    kvData         map[string]any    // backing data for fieldKV
    listData       []string          // backing data for fieldList
    buf            *textedit.Buffer  // inline Readline buffer for fieldText/fieldInt
}

type formDialog struct {
    title    string
    hint     string
    fields   []formField
    errMsg   string
    onSubmit func(values map[string]any)
}
```

**Nested Child Picker / Sub-Form Stack (`uiState` unexported fields):**
- Add `form *formDialog` and `parentForm *formDialog` + `parentFormIdx int` to `uiState` (or a small unexported slice `formStack []*formDialog` + `formIdxStack []int`).
- When a user presses `enter` on a `fieldRef` or `fieldEnum` row inside `overlayForm`, `App` opens `overlayPicker` while keeping `a.ui.form` intact (`picker.returnToForm = true`).
  - Selecting an item updates the field's `value` + human `display`, restores `a.ui.overlay = overlayForm` at the same `overlayIdx`, and if the field is a `targetKindFrom` source (e.g. `fromKind` changed from `task` to `pr`), automatically clears the dependent ref field (`fromId`) so stale cross-kind refs are impossible!
  - Pressing `esc` twice in the child picker (INSERT -> NORMAL -> close) restores `a.ui.overlay = overlayForm` cleanly with all previously entered fields intact!
- When a user presses `enter` on a `fieldKV` or `fieldList` row (or edits a `PropJSON` property via `record.set`), `App` opens a structured sub-picker/sub-form listing every existing key-value pair or list item plus `"+ Add entry…"` and `"✕ Remove entry…"` actions — **zero JSON braces, brackets, quotes, or commas ever typed by the user**.
- **Motion & Readline Integration (`internal/app/motions.go`):**
  - `inputBuffer()`: when `overlay == overlayForm && overlayInsert`, returns `a.ui.form.fields[idx].buf` (so ALL 17 GNU Readline bindings work natively inside every text/int form field!).
  - `motionTarget()`: when `overlay == overlayForm && !overlayInsert`, returns `list(&a.ui.overlayIdx, len(a.ui.form.fields)+1, boxH-6)` (the `+1` is the `[ ✓ Submit ]` action row at the bottom, so `j`/`k`/`3j`/`gg`/`G` move seamlessly across every field and the Submit button!).
  - `drawOverlay()`: renders `overlayForm` inside the exact same centered box (`w = min(76, r.W-6)`, `h = min(24, r.H-4)`), showing title, inline validation error banner (in `pal.Rose` if `form.errMsg != ""`), each field row with Focus bar (`▌`), label, type badge (`REF`, `ENUM`, `BOOL`, `KV`, `LIST`, `TEXT`, `INT`), required asterisk `*`, and human display value (or active Readline cursor when editing inline), plus `[ ✓ Submit ]` row and mode-aware footer hints (`enter edit/pick · tab next · ctrl+s submit · esc back/close`).

### 3.3 Human-Label Display Hygiene (`pages_agents_tasks.go`, `pages_pipe_data_cfg.go`, `overlays.go`, `app.go`)

- **`taskPickerItems` (`app.go`)**: set `badge` to priority/status (`strings.ToUpper(t.StringProp("priority"))` or status), NOT raw `t.ID`! (`it.id` stays populated for callback & fuzzy search, never cluttering the primary visual badge.)
- **`drawPipelinesPage` (`pages_pipe_data_cfg.go`)**: `runLabel` displays `latestRun.Title()` and `a.taskTitleByID(latestRun.StringProp("taskId"))` instead of raw `latestRun.ID` and `taskId`.
- **`drawDataPage` (`pages_pipe_data_cfg.go`)**: place the noun's `EffectiveLabelProp()` column **FIRST**, followed by the remaining schema columns, and render `id` as the trailing column (still 100% visible & inspectable, human label first). For any `PropRef` column cell, resolve and display the target record's human label when cached (falling back to the raw value if unresolved).
- **`drawConfigPage` (`pages_pipe_data_cfg.go`)**: lead every row with human `rec.Title()` (bold `pal.Text`), with compact `rec.ID` secondary/dimmed rather than leading with raw `bind.motion.normal.down`.
- **`drawInspector` (`overlays.go`)**: under `PROPERTIES`, keep EVERY property visible (`rec.AllProperties()`, zero hidden fields); for any `PropRef` property whose target exists in cache, render `Human Label (id)` so users immediately see what a reference points to!
- **`drawTasksPage` (`pages_agents_tasks.go`)**: lead with status glyph + human `title` (replacing raw `tk.ID` column between glyph and title with clean indentation + human title; ID remains inspectable in Inspector).

---

## 4. Subtask 3 (`task-c4a5623e`): Human-Label Fuzzy Resolution in CLI Flags & Unified Catalog

### 4.1 `catalog.ParamSpec` Reference Annotations (`internal/catalog/catalog.go`, `builtins.go`)

1. Extend `catalog.ParamSpec` (`internal/catalog/catalog.go`):
   ```go
   type ParamSpec struct {
       Name           string   `json:"name"`
       Type           string   `json:"type"` // string, int, bool, json, ref
       Required       bool     `json:"required,omitempty"`
       Description    string   `json:"description,omitempty"`
       Enum           []string `json:"enum,omitempty"`
       Default        any      `json:"default,omitempty"`
       TargetKind     string   `json:"targetKind,omitempty"`     // for Type=="ref": target noun kind (e.g. "task", "pipeline")
       TargetKindFrom string   `json:"targetKindFrom,omitempty"` // for Type=="ref": sibling param providing target noun kind
   }
   ```
2. Annotate **every** reference parameter across `BuiltinActions()` (`internal/catalog/builtins.go`) with `Type: "ref"` and `TargetKind` (or `TargetKindFrom`):
   - **Dynamic-kind universal actions:**
     - `record.show`, `record.set`, `record.delete`, `record.duplicate`, `relation.list`: `kind` (`Type: "ref", TargetKind: "noun"`), `id` (`Type: "ref", TargetKindFrom: "kind"`).
     - `relation.add`: `fromKind` (`Type: "ref", TargetKind: "noun"`), `fromId` (`Type: "ref", TargetKindFrom: "fromKind"`), `toKind` (`Type: "ref", TargetKind: "noun"`), `toId` (`Type: "ref", TargetKindFrom: "toKind"`).
     - `record.list`: `kind` (`Type: "ref", TargetKind: "noun"` — optional; resolves plural/title like `"Tasks"` -> `"task"`).
     - `record.create`: `kind` stays `Type: "string"` (so brand-new zero-migration kinds can be created directly, while still resolving existing noun titles like `"Pull Requests"` -> `"pr"` if matched!).
   - **Fixed-kind actions:**
     - `task.*`: `id` -> `TargetKind: "task"`; `task.create.parentId` -> `"task"`; `task.create.harness` / `task.dispatch_agent.harness` -> `"harness"`; `task.run_pipeline.pipelineId` -> `"pipeline"`.
     - `pane.*`: `id` -> `"pane"`; `pane.spawn.harness` -> `"harness"`; `pane.spawn.taskId` / `pane.assign_task.taskId` -> `"task"`.
     - `agent.event`: `pane` -> `Type: "ref", TargetKind: "pane"` (note: `agent.event` upserts new pane IDs, so resolution is best-effort: resolves existing pane by ID/label, passes through if not found).
     - `turn.*`: `id` -> `"turn"`; `turn.create.paneId` -> `"pane"`; `turn.create.taskId` -> `"task"`.
     - `pipeline.run`: `id` -> `"pipeline"`, `taskId` -> `"task"`.
     - `pipeline.status`, `pipeline.advance`, `pipeline.cancel`, `pipeline.open_pane`: `runId` -> `"run"`.
     - `pr.*`: `id` -> `"pr"`; `pr.review.harness` -> `"harness"`.
     - `slack.*`: `id` -> `"slack_message"`.
     - `video.*`: `id` -> `"video"`.
     - `link.*`: `id` -> `"link"`; `link.summarize.harness` -> `"harness"`; `link.attach_task.taskId` -> `"task"`.
     - `document.open`: `id` -> `"document"`.
     - `snippet.copy`: `id` -> `"snippet"`.
     - `question.ask`: `taskId` -> `"task"`, `paneId` -> `"pane"`.
     - `question.answer`, `question.dismiss`: `id` -> `"question"`.
     - `step.create`: `pipelineId` -> `"pipeline"`, `harness` -> `"harness"`.
     - `step.move`: `id` -> `"step"`.
     - `schedule.create`: `taskId` -> `"task"`, `harness` -> `"harness"`.
     - `schedule.toggle`, `schedule.run_now`: `id` -> `"schedule"`.
     - `pomodoro.*`: `id` -> `"pomodoro"`.
     - `ui.minor_mode.toggle`: `mode` -> `"mode"`.
     - `ui.page.goto`: `page` gets `Enum: []string{"focus", "feed", "agents", "tasks", "pipelines", "data", "config"}` (still accepting `"1".."7"`).

### 4.2 Universal Dispatcher Reference Resolution (`internal/dispatch/dispatcher.go`, `handlers.go`)

1. In `Dispatcher.Execute(ctx, actionID, args)`, right after applying defaults and **before** `Composes` / `dispatchBuiltin` / `handleUIHeadless`:
   - Call `if err := d.resolveRefParams(ctx, spec, merged); err != nil { return Result{}, err }`.
   - **`resolveRefParams` two-pass order:**
     - **Pass 1:** Resolve all params with static `p.TargetKind != ""` (so `kind`, `fromKind`, `toKind` resolve before `id`, `fromId`, `toId`!).
     - **Pass 2:** Resolve all params with dynamic `p.TargetKindFrom != ""` using the already-resolved sibling value in `merged[p.TargetKindFrom]`.
   - **Per-param resolution behavior:**
     - If value is empty string -> skip (let handler enforce `Required`).
     - If `targetKind == "noun"` and action is `record.list`/`record.show`/`record.set`/`record.delete`/`record.duplicate`/`relation.list`/`relation.add`:
       - If `val` is already an exact noun kind OR records of kind `val` exist in store -> keep `val` (preserves zero-migration ad-hoc kinds!).
       - Else call `d.store.ResolveRef(ctx, "noun", val)` -> replace with `rec.ID` (e.g., `"Pull Requests"` -> `"pr"`, `"Tasks"` -> `"task"`).
     - If `targetKind == "pane"` and `d.mux != nil`:
       - Check exact live pane ID first; if not found, combine live `d.mux.List()` panes + stored `pane` records (deduped by ID) and run the exact same `domain.MatchRecord` resolution so live-only panes resolve by human title too!
       - For `agent.event` specifically, if `ResolveRef` returns `ErrNotFound`, preserve the raw pane ID (since hooks may upsert a pane before it exists in store), while still surfacing `ErrAmbiguous`!
     - For all other `targetKind`: call `d.store.ResolveRef(ctx, targetKind, val)` -> on success write `merged[p.Name] = rec.ID`; on `ErrAmbiguous` or `ErrNotFound`, return a clear error prefixed with the parameter name (e.g. `fmt.Errorf("resolve --%s (%s %q): %w", p.Name, targetKind, val, err)`).
2. **`record.set` property-ref resolution (`internal/dispatch/handlers.go`)**:
   - When `record.set` updates property `key` with non-empty string `value`, look up the target noun's schema `PropertySpec(key)`.
   - If `spec.Type == domain.PropRef && spec.TargetKind != ""`, resolve `value` via `d.resolveTargetRef(ctx, spec.TargetKind, value)` so `bright record set --kind task --id "Outliner" --key parentId --value "7-Step"` resolves BOTH `--id` and `--value` by human label!
3. **`noun.define` (`internal/dispatch/handlers.go`)**:
   - Accept optional `labelProp` param (default `"title"`), persist `"title": plural` and `"labelProp": labelProp`, and include `{Name: labelProp, Type: "string"}` as the first property in `properties` and first entry in `columns`.

### 4.3 CLI Human-Label Flags, Aliases, Positional Target & Structured `--prop` (`internal/cli/cli.go`)

1. **Human-Friendly Flag Aliases (normalized against `spec.Params` before dispatch):**
   - For any `ParamSpec` whose `Name` ends in `"Id"` (e.g., `taskId`, `parentId`, `pipelineId`, `paneId`, `runId`, `fromId`, `toId`), the CLI automatically accepts the shorter human flag without `Id` (`--task`, `--parent`, `--pipeline`, `--pane`, `--run`, `--from`, `--to`) whenever the canonical flag is not explicitly set!
   - Also accept `--label` / `--name` as alias for `--title` (and `--title` as alias for `--name` on `step create`) when the spec has one and not the other.
2. **Positional Target Argument Support:**
   - If the user passes a leading positional value after `bright <noun> <verb>` (e.g. `bright task cycle_status "Outliner"` or `bright pipeline run "7-Step" --task "Mode-2026"` or `bright pr approve "sync cell"`):
     - If `spec` has a primary required `ref` param (`id`, `runId`, or `mode`) that was not provided via flag, bind the first positional arg to that param!
     - If `spec` has a single required non-ref param like `title` (e.g., `bright task create "Ship v2"`) and `--title` was not passed, bind the first positional arg to it!
3. **Structured Repeatable `--prop key=value` Flag (Zero Raw JSON Required in CLI):**
   - `parseFlags` supports repeatable `--prop key=value` (and `--field key=value`) across `record create` / any action accepting `props`:
     - Example: `bright record create --kind deployment --title "prod-us" --prop version=1.2.0 --prop healthy=true`
     - Parses typed scalars (`true`/`false`, ints, strings) into `args["props"]` map without requiring `--props '{"version":"1.2.0","healthy":true}'`!
     - Backwards-compatible: explicit `--props '{...}'` JSON continues to work for scripts and merges cleanly with `--prop` overrides.
4. **MCP Schema Clarity (`internal/mcp/server.go`)**:
   - For every `ParamSpec` with `Type == "ref"`, append `" (accepts exact ID or fuzzy human label)"` to the generated MCP JSON Schema `description` (and set `x-targetKind` metadata if `TargetKind != ""`), while keeping JSON Schema `type: "string"` and exact `len(tools) == len(cat.All())`.
5. **CLI Help (`bright help [noun]`)**:
   - When `nounFilter != ""` (e.g. `bright help task`), list each action's parameters with `(ID or label)` annotations for `ref` params and `--prop key=val` guidance instead of raw JSON examples.

---

## 5. End-to-End Wiring Map

```mermaid
flowchart LR
    subgraph DATA["Single Source of Truth (Data)"]
        NS["NounSchema (LabelProp + Properties)"]
        CAT["Catalog ActionSpec (ParamSpec: ref, TargetKind, TargetKindFrom, Enum)"]
    end

    subgraph CORE["Shared Domain & Store"]
        MATCH["domain.MatchRecord + FuzzySubseq"]
        STORE["Store.Create (Label Guarantee)<br/>Store.List (Fuzzy Search)<br/>Store.ResolveRef (ID or Label)"]
    end

    subgraph TUI["TUI Single Reusable Modal (internal/app)"]
        ACT["executeBoundAction / Palette / Actions"]
        FORM["overlayForm (Structured Fields + KV/List Editor)"]
        PICK["overlayPicker (Fuzzy Human-Label Autocomplete)"]
        INP["overlayInput (Scalar Text + Readline)"]
    end

    subgraph GATEWAY["5-Surface Execution Gateway"]
        CLI["cli.Runner (aliases, positional label, --prop k=v)"]
        MCP["mcp.Server (tools/list + tools/call)"]
        DISP["Dispatcher.Execute -> resolveRefParams"]
    end

    NS --> STORE
    NS --> FORM
    NS --> DISP
    MATCH --> STORE
    MATCH --> PICK
    CAT --> DISP
    CAT --> FORM
    CAT --> CLI
    CAT --> MCP
    ACT -->|"ref/enum/bool"| PICK
    ACT -->|"multi-field / kv"| FORM
    FORM -->|"enter on ref/enum"| PICK
    PICK -->|"select / esc"| FORM
    FORM -->|"enter on text"| INP
    FORM -->|"submit"| DISP
    CLI --> DISP
    MCP --> DISP
    DISP --> STORE
```

| Layer | File(s) | Exact Responsibility |
|---|---|---|
| Domain Schema & Fuzzy Matcher | `internal/domain/schema.go`, `record.go`, `match.go` | `NounSchema.LabelProp`, `EffectiveLabelProp()`, `HasLabelProp()`, `Record.Label()`, `Record.SearchText()`, `FuzzySubseq()`, `MatchRecord()` |
| Store & Seeding | `internal/store/store.go`, `seed.go`, `demo.go`, `internal/pipeline/engine.go` | All 21 noun schemas declare `LabelProp`; `Store.Create` guarantees label when omitted; `Store.List` fuzzy-matches labels; `Store.ResolveRef` & `AmbiguousRefError`; demo & live `run`/`turn` records carry human `title` |
| Catalog Metadata | `internal/catalog/catalog.go`, `builtins.go` | `ParamSpec.TargetKind` & `TargetKindFrom`; every target/FK param annotated as `Type: "ref"` |
| Unified Resolution Gateway | `internal/dispatch/dispatcher.go`, `handlers.go` | Two-pass `resolveRefParams` (static `TargetKind` -> dynamic `TargetKindFrom`), live mux pane resolution, `record.set` `PropRef` value resolution, `noun.define` `labelProp` + `title` seeding |
| CLI & MCP Surfaces | `internal/cli/cli.go`, `internal/mcp/server.go` | CLI flag aliases (`--task` -> `--taskId`), positional label binding, repeatable `--prop k=v` (zero JSON), helpful ambiguity errors, MCP ref param descriptions |
| TUI Forms, Pickers & Display | `internal/app/forms.go`, `overlays.go`, `app.go`, `state.go`, `motions.go`, `pages_pipe_data_cfg.go`, `pages_agents_tasks.go` | Single reusable `overlayForm` + KV/List structured editor + nested `overlayPicker`; type-aware `record.set`; zero `Format:` or `key=value` dialogs; human-first display on Pickers, Tasks, Pipelines, Data, Config, Inspector |

---

## 6. All UI States (`empty`, `loading`, `populated`, `error`, `esc`)

| State | Exact Behavior & Visual Contract Across Pickers, Forms & CLI |
|---|---|
| **`empty`** | **1) Empty `overlayPicker` (0 items or 0 fuzzy matches):** renders `"No matching items."` in `pal.Muted` italic; `Facts.Empty == true`, `Facts.AtTop == true`, `Facts.AtBottom == true`; `enter` is a safe no-op (never panics or submits blank ID); all motions (`j`/`k`/`3j`/`G`/`gg`) clamp to `0`.<br>**2) Empty target kind in `fieldRef` picker:** if `allowClear == true`, still offers `"(none / clear)"`; otherwise renders `"No <kind> records yet."` cleanly.<br>**3) Empty `fieldKV` / `fieldList` editor:** displays `"(no entries yet)"` plus `"+ Add entry…"` so users can add structured pairs without raw JSON.<br>**4) Empty `Store.List` / CLI resolution on 0 records:** `ResolveRef` returns wrapped `store.ErrNotFound` (`no <kind> matching "<query>"`) with non-zero CLI exit and `isError: true` in MCP. |
| **`loading`** | Before rendering or handling any key, `refreshCacheIfNeeded()` synchronously hydrates `cache.schemas`, `cache.tasks`, `cache.pipelines`, `cache.harnesses`, etc. when `cache.epoch != store.Epoch()`. Opening any `overlayForm` or `overlayPicker` reads fresh cached/store records immediately (never shows a stale or empty list before first frame, and never blocks the UI thread on background PTYs). Steady-state frame render time remains `<5ms` at `200×56`. |
| **`populated`** | **1) `overlayPicker`:** opens in `INSERT` mode (`overlayInsert == true`) with live fuzzy filtering via `domain.MatchRecord`/`FuzzySubseq` as the user types; header shows `"<Title> (<filtered> / <total>)"`; every row leads with semantic badge + human label + muted context detail (no raw ID clutter). `ctrl+n`/`ctrl+p`/`up`/`down` move selection in INSERT; `esc` switches to NORMAL (`picker` mode) for counted Vim motions (`3j`, `2k`, `4G`, `gg`, `G`, `ctrl+d/u`).<br>**2) `overlayForm`:** opens in NORMAL (`picker`) mode with cursor on field 0 (or immediately in `INSERT` when field 0 is a required scalar text field like `Title`? Deterministic rule: opens in NORMAL mode focused on field 0 so `j`/`k`/`enter`/`tab`/`ctrl+s` work predictably, AND pressing `enter` or `i` on a text field enters inline Readline `INSERT`, pressing `enter` on `ref`/`enum` opens `overlayPicker`, pressing `enter`/`space` on `bool` toggles it, pressing `enter` on `kv`/`list` opens the structured KV/List editor, pressing `enter` on `[ ✓ Submit ]` or `ctrl+s` anywhere submits!).<br>**3) CLI:** accepts exact ID, `kind:id`, exact label (case-insensitive), unambiguous prefix/substring/fuzzy label, flag aliases (`--task`, `--pipeline`, `--parent`, `--pane`, `--run`), positional labels, and `--prop key=val`. |
| **`error`** | **1) Missing required field on `overlayForm` submit:** does NOT close the form and does NOT discard entered fields; sets `form.errMsg = "<Field Label> is required"` (rendered in `pal.Rose` inside the modal), moves focus to the first missing required field, and sets `statusIsErr = true`.<br>**2) Invalid int in `fieldInt`:** keeps form open, renders `"<Field Label> must be an integer"` in `pal.Rose`, preserves user input.<br>**3) Action execution error after submit:** closes form only on success OR keeps status error clearly visible (`statusIsErr = true`) without panicking.<br>**4) Ambiguous fuzzy CLI/MCP label:** returns `*store.AmbiguousRefError` (`errors.Is(err, store.ErrAmbiguous)`) listing up to 5 matching human labels + IDs, non-zero exit in CLI, `isError: true` in MCP, zero store mutations.<br>**5) Unmatched CLI/MCP label:** returns wrapped `store.ErrNotFound` (`no <kind> matching "<query>"`), zero store mutations. |
| **`esc`** | **1) Child `overlayPicker` opened from `overlayForm`:** 1st `esc` in INSERT -> picker NORMAL (`overlayInsert = false`, keeps picker open); if `vimCount > 0 \|\| keymap.Pending() != ""`, `esc` cancels count/chord (keeps picker open); next `esc` closes child picker and **returns directly to parent `overlayForm`** on the exact same field with all other field values preserved!<br>**2) Structured KV/List sub-editor opened from `overlayForm`:** `esc` unwinds back to parent `overlayForm` preserving any committed KV/list edits.<br>**3) `overlayForm` inline field INSERT:** 1st `esc` commits/exits inline text edit -> form NORMAL (`overlayInsert = false`, keeps form open).<br>**4) `overlayForm` NORMAL:** if `vimCount > 0 \|\| keymap.Pending() != ""`, cancels count/chord; otherwise closes `overlayForm` cleanly with zero store mutations.<br>**5) `overlayPicker` (standalone):** 1st `esc` INSERT -> NORMAL; 2nd `esc` (with no pending count/chord) closes modal cleanly.<br>**6) `overlayInput` (scalar text):** 1st `esc` INSERT -> NORMAL; 2nd `esc` saves draft and closes cleanly.<br>**7) Modal isolation:** `[` and `]` inside `overlayForm`, `overlayPicker`, `overlayInput`, `overlayPalette`, `overlayActions`, and `overlayHelp` NEVER switch the background workspace page. |

---

## 7. Observable Acceptance Criteria

Every criterion below is deterministic and directly verifiable by automated tests in `lockedFiles[]`:

1. **AC-1 (Every Noun Schema Declares a Searchable Human Label Field):**
   - After `store.SeedDefaults(ctx, st)`, `st.NounSchemas(ctx)` returns all 21+ built-in nouns (`task`, `pane`, `turn`, `pipeline`, `run`, `step`, `document`, `snippet`, `question`, `profile`, `schedule`, `pomodoro`, `pr`, `slack_message`, `video`, `link`, `harness`, `mode`, `binding`, `theme`, `setting`, `noun`), and **100%** satisfy `ns.LabelProp != ""` AND `ns.HasLabelProp() == true` (including previously missing `turn`, `run`, and `noun`).
   - Creating a brand-new custom noun via `noun.define` (e.g., `kind: "deployment"`) produces a `NounSchema` with `LabelProp == "title"`, `HasLabelProp() == true`, and a human `Title()` (`"Deployments"`), not raw ID `"deployment"`.

2. **AC-2 (Every Record Exposes a Searchable Human Label & Fuzzy Search Works Across All Nouns):**
   - After `store.SeedDefaults` + `store.SeedDemo` + executing `pipeline.RunForTask`, **every** record across all nouns has a non-empty `rec.Label(schema.EffectiveLabelProp())` that is NOT equal to its raw generated ID (except where a record's ID is itself its literal slug and no separate title exists — specifically all `turn`, `run`, `noun`, `binding`, `step`, `task`, `pipeline`, `pr`, `document`, `snippet`, `question`, `schedule`, `pomodoro`, `profile`, `theme`, `setting`, `mode`, `harness`, `slack_message`, `video`, `link` records have true human labels).
   - `Store.Create(ctx, "turn", "", map[string]any{"prompt": "Refactor auth middleware\ndetails"})` auto-populates `title` (`"Refactor auth middleware"`) without requiring caller to set it.
   - `Store.Create(ctx, "task", "", map[string]any{"title": ""})` preserves `title == ""` verbatim (blank outliner tasks remain intact!).
   - `Store.List(ctx, domain.Query{Kind: kind, Search: fuzzyQuery})` and `Store.SearchFuzzy(ctx, kind, fuzzyQuery, 10)` match records by partial/fuzzy human label across every noun.

3. **AC-3 (Zero Raw JSON or `key=value` or `Format:` Prompts in TUI Overlays):**
   - Pressing `e` (`record.set`) on a focused `task`, `pane`, `pipeline`, `binding`, or `setting`:
     - Opens `overlayPicker` (`"Edit Property · …"`), **NEVER** an `overlayInput` asking for `key=value`!
     - Selecting an `enum` property (`status` on `task`) opens `overlayPicker` with `["todo", "in_progress", "review", "blocked", "done"]`; picking `"review"` updates `task.status == "review"`.
     - Selecting a `ref` property (`parentId` on `task`, `taskId` on `pane`) opens `overlayPicker` populated with human task titles (never asking user to type a raw ID); filtering `"outliner"` + `enter` sets `parentId == "task-08"`.
     - Selecting a `bool` property (`starred` on `task`) opens 2-option picker (`true`/`false`); selecting `"true"` updates `task.starred == true`.
     - Selecting a `PropJSON` property (`args` on `binding` or `choices` on `question`) opens structured KV/List editor (`overlayForm` / picker), **NEVER** raw JSON text input; adding/editing a key-value entry updates the underlying map cleanly without typing `{}` or quotes.
     - Selecting `"+ Add custom property…"` opens a 2-field `overlayForm` (`Property Name`, `Value`) and persists the ad-hoc property without `key=value` syntax.
   - Pressing `n` on `[3] Agents` (`pane.spawn`) opens `overlayForm` with `Harness` (`fieldRef` picker), `Title`, `Task` (`fieldRef` picker), and `Prompt` — **NEVER** `"Format: harness [title]"`.
   - Pressing `o` on `[5] Pipelines` steps (`step.create`) opens `overlayForm` with `Step Kind` (`fieldEnum` picker), `Name`, `Harness` (`fieldRef` picker), `Prompt / Command` — **NEVER** `"Format: kind name"`.
   - Pressing `a` on a `question` with `choices` (e.g., `qst-agent-01`) opens `overlayPicker` with those choices + `"✎ Custom answer…"`; pressing `enter` on choice 1 saves `"Run immediately via gh CLI"` and marks `status == "answered"`.
   - Pressing `t a` on a `link` (`link.attach_task`) opens fuzzy Task Picker (`overlayPicker`) instead of silently linking to `tasks[0]`.

4. **AC-4 (Command Palette Actions Auto-Prompt With Structured Forms & Fuzzy Pickers):**
   - Opening `:` Command Palette and selecting `relation.add`: opens `overlayForm` with `fromKind` (`noun` picker), `fromId` (dynamic `ref` picker using `fromKind`), `edge` (text), `toKind` (`noun` picker), `toId` (dynamic `ref` picker using `toKind`). Picking `"Tasks"` -> `"Outliner"`, edge `"relates_to"`, `"Pull Requests"` -> `"minor-mode"`, and submitting creates the exact relation in SQLite with **zero typed IDs**.
   - Opening `:` Command Palette and selecting `task.create` or `schedule.create` or `noun.define` opens `overlayForm` (never fails with `"title is required"` / `"kind is required"`).
   - Submitting `overlayForm` with a missing required field keeps the form open, displays a clear error message, preserves all other fields, and does not mutate the store.

5. **AC-5 (Nested Modal Esc Unwind & Binding Isolation):**
   - Inside `overlayForm`, entering a `fieldRef` child `overlayPicker`, typing a partial filter, pressing `esc` (picker INSERT -> NORMAL), then `esc` again closes ONLY the child picker and returns to `overlayForm` with all previously filled fields intact.
   - Pressing `esc` in `overlayForm` NORMAL closes the form without mutating SQLite.
   - Pressing `[` or `]` inside `overlayForm` or `overlayPicker` NEVER changes `a.ui.page`.

6. **AC-6 (CLI Human-Label Fuzzy Resolution Alongside Exact IDs + Structured `--prop`):**
   - `bright task cycle_status --id "Outliner"` resolves `"Outliner"` -> `task-08` and advances its status; `bright task cycle_status --id task-08` (exact ID) continues to work identically.
   - Positional label works: `bright task cycle_status "Outliner"` resolves `task-08`.
   - Friendly flag aliases work: `bright pane assign_task --id "workspace" --task "Outliner"` and `bright pipeline run "Deterministic" --task "Mode-2026"` resolve both target and foreign-key refs by human label!
   - Dynamic-kind resolution works: `bright record show --kind "Pull Requests" --id "minor-mode"` resolves `kind="pr"`, `id="pr-145"`; `bright record set --kind task --id "Outliner" --key parentId --value "Ship Bright"` resolves both `--id` (`task-08`) and `PropRef` `--value` (`task-01`)!
   - Repeatable structured `--prop` works with zero raw JSON: `bright record create --kind deployment --title "prod-east" --prop version=2.0 --prop healthy=true` stores `props["version"] == "2.0"` and `props["healthy"] == true`.
   - Ambiguous fuzzy query (e.g. `"Ship"` matching `"Ship Alpha"` and `"Ship Beta"`): returns error wrapping `store.ErrAmbiguous` listing candidate human labels + IDs, makes zero mutations.
   - Non-matching fuzzy query: returns error wrapping `store.ErrNotFound`, makes zero mutations.

7. **AC-7 (Static Architecture & Regression Gates):**
   - Static audit test in `internal/archtest/human_labels_test.go` verifies:
     - Every built-in `NounSchema` has `HasLabelProp() == true`.
     - Zero `openInputDialog` calls in `internal/app/` contain `"Format:"`, `"key=value"`, or `"JSON"` in their title or hint strings!
     - Every `ActionSpec` param named `id`, `taskId`, `parentId`, `pipelineId`, `paneId`, `runId`, `fromId`, `toId` (except `record.create.id` which is an optional new ID) has `Type == "ref"` and non-empty `TargetKind` or `TargetKindFrom`.
   - Existing architecture & regression suites remain 100% green:
     - `go vet ./...`
     - `TestStrictEncapsulationBoundaries`
     - `TestSurfaceParity`
     - `TestNoBindingClashes`
     - `TestPageSwitchBindingHygiene`
     - `TestAppAllSevenPagesOverlaysAndZeroLagPerf` (`<5ms` avg frame time at `200×56`)
     - `TestAppVimMotionsAndReadlineInsert`
     - `TestTasksDrawerFocusAndOutlinerEditing`
     - `TestTaskRunPipelineOpensReusablePicker`
     - `TestPromptNeverLostDraftUndoPasteAndHistory`
     - `go test -race -count=1 ./...`

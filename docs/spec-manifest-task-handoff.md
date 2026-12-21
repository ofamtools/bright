# Specification: Task Info & Task Details in Pipeline Manifest and Prior Stage Handoff

- **Run ID:** `run-39cd14b6` (`pipe-tdd-7step`)
- **Feature Request (Owner-Assigned):** Update the app so a prior stage handoff includes task info and task details in the manifest (`manifest.json`) and in the `Prior Stage Handoff & Disk Artifacts:` prompt block.
- **Note for Downstream Stages:** `run-39cd14b6` was initiated before a task was bound (`taskId: ""`). Downstream stages MUST treat this specification as the authoritative source of truth for the feature scope, contract tests, and implementation.
- **Isolated Worktree:** `wt-0cac007610`
  - **Path:** `/Users/unixsuperhero/proj/bright/gemini-neon-run-39cd14b6-manifest-task-handoff`
  - **Branch:** `tdd/run-39cd14b6-manifest-task-handoff` (branched from `main` @ `2815635`)
- **Architectural Laws (Zero Exceptions):**
  1. **Complete Transparency:** Zero hidden or omitted task fields. `TaskManifest` exposes all standard task metadata plus a cloned `props` map carrying every declared and custom/ad-hoc property on the task record.
  2. **Strict Encapsulation (`TestStrictEncapsulationBoundaries`):** Zero exported fields on stateful structs, zero anonymous struct embedding on stateful structs, zero same-package cross-receiver private field accesses. All manifest DTO types (`RunManifest`, `StepArtifactEntry`, `TaskManifest`, `TaskSubtaskEntry`, `TaskRelatedEntry`) MUST remain pure passive data structs with **zero receiver methods**.
  3. **File Hygiene (`< 1,000` lines per non-test file):** `internal/pipeline/engine.go` is currently 956 lines and MUST NOT grow past 1,000 lines (keep `<= 960` lines by placing task manifest construction and handoff formatting in `internal/pipeline/handoff.go`).
  4. **Single Source of Truth & Atomic Persistence:** `Engine.RunForTask` is the single writer of `manifest.json` across stage boundaries; `WriteManifest` writes atomically (temp file + rename) so concurrent readers never observe partial JSON. `FormatHandoffPrompt` projects the `Prior Stage Handoff & Disk Artifacts:` prompt block directly from the exact `RunManifest` written to disk.
  5. **Zero-Lag UI Loop:** Zero SQLite queries or disk reads inside `drawPipelinesPage`; the selected-run header reads strictly from `a.ui.cache.tasks` and `latestRun`.
  6. **Backward Compatibility:** Preserve all existing `RunManifest` JSON keys (`runId`, `pipelineId`, `taskId`, `taskTitle`, `cwd`, `repoId`, `worktreeId`, `worktreePath`, `branch`, `artifactsDir`, `updatedAt`, `steps`, `allArtifacts`), preserve `store.FormatTaskTreePrompt` unchanged (used by `task.tree`, `task.dispatch_agent`, and `app.go`), and keep `TestSurfaceParity`, `TestNoBindingClashes`, `TestPageSwitchBindingHygiene`, and `TestStrictEncapsulationBoundaries` 100% green.

---

## 1. Disjoint `ownedGlobs` & Execution Ownership

Every implementation stream and Step 2 contract test suite owns a strictly disjoint file set (`StreamA ∩ StreamB = ∅`, `StreamA ∩ StreamC = ∅`, `StreamB ∩ StreamC = ∅`, and `(StreamA ∪ StreamB ∪ StreamC) ∩ LockedTests = ∅`).

| Owner / Stream | Responsibility | `ownedGlobs` (Strictly Disjoint) | Preservation & Hygiene Constraints |
|---|---|---|---|
| **Stream A — Run Noun Schema** | Declare `artifactsDir` (`PropPath`) and `manifestPath` (`PropPath`) on the `run` noun schema in `defaultNouns()`. | `internal/store/seed.go` | Preserve all existing nouns, properties, modes, pipelines, and settings. Zero DB migrations. |
| **Stream B — Manifest Task Details, Live Refresh & Handoff Builder** | Add `TaskManifest`, `TaskSubtaskEntry`, `TaskRelatedEntry`, `BuildTaskManifest`, and `FormatHandoffPrompt` in `handoff.go`; add `Task`, `ManifestPath`, `StepArtifactEntry.Summary`, and atomic writes in `artifacts.go`; wire live task/run refresh, template token expansion, and unified handoff formatting in `engine.go`. | `internal/pipeline/handoff.go` *(new)*<br>`internal/pipeline/artifacts.go`<br>`internal/pipeline/engine.go` | Keep `handoff.go` `< 300` lines and `engine.go` `<= 960` lines. All manifest DTO structs MUST have **zero receiver methods**. Preserve all existing `RunManifest` JSON keys and existing `engine_test.go` / `worktree_artifacts_test.go` behavior. |
| **Stream C — Pipelines Page Run Header Polish** | Render clean task info (`◆ <title> [<status> <priority>]` or `no task`, never empty `()`) and `manifest` indicator in `drawPipelinesPage` using only `a.ui.cache.tasks`. | `internal/app/pages_pipe_data_cfg.go` | Zero store or filesystem I/O in `drawPipelinesPage`. Pure helper `formatSelectedRunHeader` with zero receiver side effects. Keep `pages_pipe_data_cfg.go` `< 650` lines. |
| **Step 2 Contract Tests (`lockedFiles[]`)** | Compile-safe Red TDD behavioral + manifest JSON + prompt handoff + UI rendering tests covering `AC-1`..`AC-12`. | `internal/pipeline/manifest_handoff_contract_test.go` *(new)*<br>`internal/app/pipelines_manifest_contract_test.go` *(new)* | **Compile-Safety Rule:** Every Step 2 test MUST compile cleanly against `HEAD` (`2815635`) BEFORE Step 3 runs! Drive tests strictly through existing public/package APIs (`store.Open`, `store.SeedDefaults`, `pipeline.NewEngine`, `Engine.RunForTask`, `pipeline.ParseStepLogs`, `pipeline.StepSignalID`, `mux.Backend`, `os.ReadFile` + `json.Unmarshal` into `map[string]any` or test-local structs, `app.New`, `App.SetSize`, `App.HandleKeyForTest`, `App.RenderFrame`). NEVER reference new exported types/functions that do not exist yet on `HEAD`. Step 3 MUST NOT edit any file in `lockedFiles[]`. |

---

## 2. Manifest Data Contract (`Stream B`)

### 2.1 Extended `RunManifest` and `StepArtifactEntry` (`internal/pipeline/artifacts.go`)

```go
// StepArtifactEntry records one stage's status, summary, disk output path, and reported artifacts.
type StepArtifactEntry struct {
	Index      int      `json:"index"`
	StepID     string   `json:"stepId"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Summary    string   `json:"summary,omitempty"`
	OutputPath string   `json:"outputPath,omitempty"`
	Artifacts  []string `json:"artifacts,omitempty"`
}

// RunManifest is the structured JSON handoff written to disk for every pipeline run
// so downstream stages read deterministic task details and file paths rather than scraping scrollback.
type RunManifest struct {
	RunID        string              `json:"runId"`
	PipelineID   string              `json:"pipelineId"`
	TaskID       string              `json:"taskId,omitempty"`
	TaskTitle    string              `json:"taskTitle,omitempty"`
	Task         *TaskManifest       `json:"task,omitempty"`
	Cwd          string              `json:"cwd,omitempty"`
	RepoID       string              `json:"repoId,omitempty"`
	WorktreeID   string              `json:"worktreeId,omitempty"`
	WorktreePath string              `json:"worktreePath,omitempty"`
	Branch       string              `json:"branch,omitempty"`
	ArtifactsDir string              `json:"artifactsDir"`
	ManifestPath string              `json:"manifestPath,omitempty"`
	UpdatedAt    string              `json:"updatedAt"`
	Steps        []StepArtifactEntry `json:"steps"`
	AllArtifacts []string            `json:"allArtifacts,omitempty"`
}
```

### 2.2 Task Details DTOs (`internal/pipeline/handoff.go`)

All three structs are pure passive JSON value objects with **zero receiver methods**:

```go
// TaskManifest captures full task info, properties, subtasks, and related context
// in the run manifest so every stage has zero-ambiguity task details on disk.
type TaskManifest struct {
	ID           string             `json:"id"`
	Title        string             `json:"title"`
	Status       string             `json:"status,omitempty"`
	Priority     string             `json:"priority,omitempty"`
	Level        int                `json:"level,omitempty"`
	Order        int                `json:"order,omitempty"`
	ParentID     string             `json:"parentId,omitempty"`
	ParentTitle  string             `json:"parentTitle,omitempty"`
	Harness      string             `json:"harness,omitempty"`
	Cwd          string             `json:"cwd,omitempty"`
	Notes        string             `json:"notes,omitempty"`
	Tags         []string           `json:"tags,omitempty"`
	Starred      bool               `json:"starred,omitempty"`
	CreatedAt    string             `json:"createdAt,omitempty"`
	UpdatedAt    string             `json:"updatedAt,omitempty"`
	Props        map[string]any     `json:"props,omitempty"`
	Subtasks     []TaskSubtaskEntry `json:"subtasks,omitempty"`
	SubtaskTotal int                `json:"subtaskTotal,omitempty"`
	SubtaskDone  int                `json:"subtaskDone,omitempty"`
	Related      []TaskRelatedEntry `json:"related,omitempty"`
}

// TaskSubtaskEntry captures one descendant subtask in depth-first tree order.
type TaskSubtaskEntry struct {
	ID        string         `json:"id"`
	Title     string         `json:"title"`
	Status    string         `json:"status,omitempty"`
	Priority  string         `json:"priority,omitempty"`
	Level     int            `json:"level,omitempty"`
	Order     int            `json:"order,omitempty"`
	ParentID  string         `json:"parentId,omitempty"`
	Harness   string         `json:"harness,omitempty"`
	Cwd       string         `json:"cwd,omitempty"`
	Notes     string         `json:"notes,omitempty"`
	Tags      []string       `json:"tags,omitempty"`
	Starred   bool           `json:"starred,omitempty"`
	CreatedAt string         `json:"createdAt,omitempty"`
	UpdatedAt string         `json:"updatedAt,omitempty"`
	Props     map[string]any `json:"props,omitempty"`
}

// TaskRelatedEntry captures one directly connected record around the root task.
type TaskRelatedEntry struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	Edge      string `json:"edge"`
	Direction string `json:"direction"` // "out" or "in"
	Status    string `json:"status,omitempty"`
	Path      string `json:"path,omitempty"`
	URL       string `json:"url,omitempty"`
}
```

### 2.3 Exact `BuildTaskManifest` Semantics (`internal/pipeline/handoff.go`)

```go
func BuildTaskManifest(ctx context.Context, st *store.Store, taskID string) *TaskManifest
```

1. **Empty / Missing Guard:** If `st == nil` or `strings.TrimSpace(taskID) == ""`, return `nil`.
2. **Root Lookup:** Load `tree, err := st.TaskTree(ctx, taskID)`. If `err != nil || len(tree) == 0`, return `nil` (never panics, never aborts pipeline execution).
3. **Root Fields:** From `root := tree[0]`:
   - `ID: root.ID`, `Title: root.Title()`, `Status: root.StringProp("status")`, `Priority: root.StringProp("priority")`, `Level: root.IntProp("level")`, `Order: root.IntProp("order")`, `ParentID: root.StringProp("parentId")`, `Harness: root.StringProp("harness")`, `Cwd: root.StringProp("cwd")`, `Notes: root.StringProp("notes")`, `Tags: root.Tags()`, `Starred: root.BoolProp("starred")`.
   - `CreatedAt`: `root.CreatedAt.UTC().Format(time.RFC3339)` if `!root.CreatedAt.IsZero()`.
   - `UpdatedAt`: `root.UpdatedAt.UTC().Format(time.RFC3339)` if `!root.UpdatedAt.IsZero()`.
   - `Props`: cloned copy of `root.Props` (via `root.Clone().Props`; nil if empty) — zero fields omitted.
   - `ParentTitle`: if `ParentID != ""`, look up `st.Get(ctx, domain.Ref{Kind: "task", ID: ParentID})`; if found, set `ParentTitle = parentRec.Title()`.
4. **Subtasks (`tree[1:]`):**
   - Preserve exact deterministic depth-first order from `st.TaskTree`.
   - Populate every field of `TaskSubtaskEntry` (including `Notes`, `Tags`, `Props: sub.Clone().Props`).
   - Track `subtaskIDs[sub.ID] = true`.
   - Set `SubtaskTotal = len(subtasks)` and `SubtaskDone = count(sub.Status == "done")`.
5. **Related Records (`st.ConnectedGraph(ctx, root.Ref(), 1)`):**
   - Iterate `graph.Direct`.
   - Exclude child subtasks (`node.Record.Kind == "task" && subtaskIDs[node.Record.ID]`) since they are already serialized in full under `Subtasks`.
   - Exclude `node.Record.Kind == "run"` to prevent circular run-to-manifest echo noise.
   - Resolve `Status` as first non-empty of `status`, `laneStatus`, `runStatus`.
   - Resolve `Path` as `node.Record.StringProp("path")` and `URL` as `node.Record.StringProp("url")`.
   - Sort deterministically by `(Kind, ID, Edge, Direction)`.

### 2.4 Atomic `WriteManifest` (`internal/pipeline/artifacts.go`)

- If `dir == ""`, return `""`.
- Ensure `dir` exists (`os.MkdirAll(dir, 0o755)`).
- Set `fullPath := filepath.Join(dir, "manifest.json")`.
- Set `m.ManifestPath = fullPath` and `m.UpdatedAt = time.Now().UTC().Format(time.RFC3339)`.
- Marshal with `json.MarshalIndent(m, "", "  ")` + trailing newline.
- Write to `os.CreateTemp(dir, "manifest-*.tmp")`, `Write`, `Close`, `os.Chmod(tmpName, 0o644)`, `os.Rename(tmpName, fullPath)`. Remove `tmpName` on any error and return `""`.

---

## 3. Prior Stage Handoff Prompt Contract (`Stream B`)

### 3.1 Pure Formatter: `FormatHandoffPrompt` (`internal/pipeline/handoff.go`)

```go
func FormatHandoffPrompt(m RunManifest, manifestPath string, stepIndex int) string
```

- Effective manifest path: `mp := manifestPath`; if `mp == ""` fall back to `m.ManifestPath`.
- If `m.Task == nil && m.TaskID == "" && m.WorktreePath == "" && len(m.AllArtifacts) == 0 && mp == "" && m.ArtifactsDir == ""`: return `""`.
- Always begins with:
  ```text
  Prior Stage Handoff & Disk Artifacts:
  ```
- **Task Info & Details bullets (always emitted first under the header):**
  - **When `m.Task != nil`:**
    1. `- Task: <Title> (<ID>)` + optional bracketed metadata `[status: <Status> · priority: <Priority>]` (include only non-empty metadata fields separated by ` · `; omit brackets if both empty).
    2. If `m.Task.ParentID != ""`:
       - If `m.Task.ParentTitle != ""`: `- Parent task: <ParentTitle> (<ParentID>)`
       - Else: `- Parent task: <ParentID>`
    3. If `m.Task.Cwd != ""`: `- Task cwd: <Cwd>`
    4. If `m.Task.Harness != ""`: `- Task harness: <Harness>`
    5. If `len(m.Task.Tags) > 0`: `- Task tags: <strings.Join(Tags, ", ")>`
    6. If `strings.TrimSpace(m.Task.Notes) != ""`: `- Task notes: <trimmed notes, capped at 600 runes with "…">`
    7. If `m.Task.SubtaskTotal > 0`:
       - `- Subtasks (<SubtaskDone>/<SubtaskTotal> done):`
       - For each subtask `sub` in `m.Task.Subtasks`:
         - Compute relative depth `lvl := sub.Level - baseLevel` (clamped `>= 1`, where `baseLevel = max(1, m.Task.Level)`).
         - Indent = `strings.Repeat("  ", lvl)`.
         - Checkbox: `[x]` if `status == "done"`, `[~]` if `status == "in_progress"`, `[ ]` otherwise.
         - Priority suffix: ` [<Priority>]` if `sub.Priority != ""`.
         - Note suffix: ` — <first-line note capped at 120 runes>` if `strings.TrimSpace(sub.Notes) != ""`.
         - Line: `<indent>- <box> (<sub.ID>) <sub.Title><prioSuffix><noteSuffix>`
    8. If `len(m.Task.Related) > 0`:
       - `- Task context (<len(Related)>):`
       - Up to first 8 entries:
         - `  - [<kind>] <title> (<id>) via <edge>` + optional ` · <path>` + optional ` · <url>`
       - If `len(Related) > 8`:
         - `  - … +<len-8> more in manifest.json`
  - **When `m.Task == nil && m.TaskID != ""`:**
    - If `m.TaskTitle != ""`: `- Task: <TaskTitle> (<TaskID>) (task record unavailable in store)`
    - Else: `- Task: (<TaskID>) (task record unavailable in store)`
  - **When `m.Task == nil && m.TaskID == ""`:**
    - `- Task: (none bound)`
- **Worktree bullet (when `m.WorktreePath != ""`):**
  - `- Active worktree: <WorktreePath> (branch: <Branch>)`
- **Manifest & Artifacts Dir bullets:**
  - If `mp != ""`: `- Run manifest: <mp>`
  - If `m.ArtifactsDir != ""`: `- Save new artifacts in: <ArtifactsDir>`
- **Prior Stage Output bullets (when `stepIndex > 0`):**
  - For each `st` in `m.Steps[:min(stepIndex, len(m.Steps))]` where `st.Status != "pending"`:
    - First-line summary `sum := firstLineCompact(st.Summary, 160)`
    - If `st.OutputPath != ""` and `sum != ""`: `- Prior stage <st.Index> (<st.Name>) [<st.Status>]: <st.OutputPath> — <sum>`
    - Else if `st.OutputPath != ""`: `- Prior stage <st.Index> (<st.Name>) [<st.Status>]: <st.OutputPath>`
    - Else if `sum != ""`: `- Prior stage <st.Index> (<st.Name>) [<st.Status>]: <sum>`
- **Registered Artifacts bullets:**
  - For each `p` in `m.AllArtifacts`: `- Artifact: <p>`

### 3.2 Engine Integration (`internal/pipeline/engine.go`)

1. **Initial Manifest Build (`RunForTask`):**
   - Build `taskSnap := BuildTaskManifest(ctx, e.store, taskID)`.
   - Set `manifest.Task = taskSnap`. If `taskSnap != nil`: sync `taskTitle = taskSnap.Title` and `cwd` (preferring `taskSnap.Cwd` when non-empty).
   - Write initial `manifest.json` via `WriteManifest`.
2. **Pre-Step Live Refresh (before EVERY step `i`):**
   - Reload `freshRun` from `e.store.Get(ctx, runRec.Ref())`.
   - If `freshTaskID := freshRun.StringProp("taskId"); freshTaskID != ""` -> `taskID = freshTaskID`.
   - Recompute `taskSnap := BuildTaskManifest(ctx, e.store, taskID)`.
   - Update `manifest.TaskID = taskID`, `manifest.Task = taskSnap`; if `taskSnap != nil` set `taskTitle = taskSnap.Title`, `manifest.TaskTitle = taskSnap.Title`, and if `effectiveCwd == "" && taskSnap.Cwd != ""` set `effectiveCwd = taskSnap.Cwd`.
   - Update `manifest.Cwd = effectiveCwd`, `manifest.RepoID`, `manifest.WorktreeID`, `manifest.WorktreePath`, `manifest.Branch`, `manifest.AllArtifacts`, and `manifest.Steps[i].Status = "running"`.
   - Call `manifestPath = WriteManifest(artifactsDir, manifest)` BEFORE `executeStep`.
   - Pass `manifest` inside `stepHandoff`.
3. **Post-Step Live Refresh (after EVERY step `i`, covering `passed`, `failed`, and `cancelled`):**
   - Set `manifest.Steps[i].OutputPath = outFile` and `manifest.Steps[i].Summary = truncate(strings.TrimSpace(out), 500)`.
   - Reload `freshRun` (worktree, repo, artifacts, and `taskId` if newly attached) AND refresh `manifest.Task = BuildTaskManifest(ctx, e.store, taskID)`.
   - Set `manifest.Steps[i].Status` (`passed` / `failed` / `cancelled`) and `WriteManifest(artifactsDir, manifest)`.
4. **Template Token Expansion (`expandText` in `executeStep`):**
   - Keep all existing tokens unchanged.
   - Add:
     - `{{taskStatus}}`
     - `{{taskPriority}}`
     - `{{taskNotes}}`
     - `{{taskCwd}}`
     - `{{taskTags}}` (comma-joined `m.Task.Tags`)
     - `{{taskParentId}}`
     - `{{taskParentTitle}}`
   - When `handoff.manifest.Task == nil`, all 7 tokens expand to `""` (never leaving literal `{{...}}` placeholders).
5. **Agent Prompt Assembly (`case "agent":` in `executeStep`):**
   - Replace BOTH the separate `store.FormatTaskTreePrompt(tree)` block AND the old inline `hb` handoff builder with ONE call to `FormatHandoffPrompt(handoff.manifest, handoff.manifestPath, handoff.stepIndex)`:
     ```go
     if block := FormatHandoffPrompt(handoff.manifest, handoff.manifestPath, handoff.stepIndex); block != "" {
         prompt += "\n\n" + block
     }
     ```
   - Preserves Git Worktree Policy (before handoff block on step 0 when `worktreePath == ""`) and Stage identity env vars / `bright pipeline complete_step` footer (after handoff block).

---

## 4. All UI & Runtime States (`empty` / `loading` / `populated` / `error` / `esc`)

| State | Pipeline Manifest & Handoff Runtime (`internal/pipeline`) | Pipelines Page TUI (`[5] Pipelines`, `internal/app/pages_pipe_data_cfg.go`) |
|---|---|---|
| **Empty** | Pipeline run has `taskId == ""` (no task bound): `manifest.json` omits `task` (`omitempty`), sets `steps[]` + `manifestPath` + `artifactsDir`; `FormatHandoffPrompt` emits `- Task: (none bound)` cleanly with zero nil dereferences. | (a) Zero pipelines -> `"No pipelines defined yet."` (b) Pipeline has zero runs -> `"No runs yet — press r to execute deterministically"`. (c) Selected run has `taskId == ""` -> `"Selected Run <title> · no task · <status> · <summary>"` (never empty `()`). |
| **Loading / Running** | Active step `i` has `manifest.Steps[i].Status == "running"` written to `manifest.json` BEFORE the step executes, alongside live refreshed `manifest.Task`, `manifest.WorktreePath`, and prior step entries `0..i-1`. | Selected run shows `running` status in matrix and header (`Selected Run <title> · ◆ <taskTitle> [<status> <priority>] · running · <summary>` + `· manifest` if `manifestPath != ""`); active step row displays animated/amber running glyph and live output tail. |
| **Populated** | Bound task exists with notes, priority, tags, parent, subtasks, and related context: `manifest.json` includes full `task` object (`props`, `subtasks`, `subtaskTotal`, `subtaskDone`, `related`) and completed `steps[].summary` + `outputPath`; downstream stage prompt receives complete `Prior Stage Handoff & Disk Artifacts:` block; mid-run task/subtask mutations refresh into `manifest.json` and subsequent stage prompts. | Matrix lists all runs with bound task titles; selected run header displays `◆ <taskTitle> [<status> <priority>]` from `a.ui.cache.tasks` (zero SQLite/disk I/O) plus `· manifest` when `manifestPath` is present. |
| **Error** | (a) Referenced `taskId` does not exist or was deleted -> `BuildTaskManifest` returns `nil`, run continues cleanly, `FormatHandoffPrompt` emits `(task record unavailable in store)`. (b) Step fails or run is cancelled -> `manifest.json` still refreshes `task`, records `steps[i].status = "failed" | "cancelled"` and `summary` + `outputPath`, written atomically. (c) `artifactsDir == ""` or unwritable -> `WriteManifest` cleans up temp file and returns `""` without panicking. | Run with `status == "failed"` renders rose/error state in matrix and selected-run header with error summary; missing cached task record falls back cleanly to `run.StringProp("taskTitle")` or `taskId` without crashing or showing `()`. |
| **Esc / Cancel** | Cancelling an in-flight run (`Engine.Cancel`) marks active step `cancelled`, refreshes `manifest.Task`, writes `manifest.json` atomically, and leaves no stray `manifest-*.tmp` files in `artifactsDir`. | On `[5] Pipelines`: `tab` toggles focus between Runs Matrix and Steps Rail; pressing `Esc` from any active filter, command palette, picker, or modal returns cleanly to normal mode on `[5] Pipelines` preserving `pipeIdx` and `pipeRunIdx`. |

---

## 5. Complete Wiring Map

| Layer | File | Symbol / Responsibility | Connects To |
|---|---|---|---|
| **Schema** | `internal/store/seed.go` | `defaultNouns()` (`Kind: "run"`) | Adds `artifactsDir` (`PropPath`) and `manifestPath` (`PropPath`) to `run` schema so Show/Table/Inspector display them as typed path properties. |
| **Task Tree & Graph** | `internal/store/store.go`<br>`internal/store/graph.go` | `(*Store).TaskTree(ctx, taskID)`<br>`(*Store).ConnectedGraph(ctx, ref, 1)` | Read-only sources consumed by `BuildTaskManifest`. (`FormatTaskTreePrompt` remains untouched.) |
| **Task Manifest & Handoff Formatter** | `internal/pipeline/handoff.go` *(new)* | `TaskManifest`, `TaskSubtaskEntry`, `TaskRelatedEntry`, `BuildTaskManifest`, `FormatHandoffPrompt` | Called by `Engine.RunForTask` and `Engine.executeStep`; serialized inside `RunManifest` by `WriteManifest`. |
| **Manifest Persistence** | `internal/pipeline/artifacts.go` | `RunManifest` (`Task`, `ManifestPath`), `StepArtifactEntry` (`Summary`), atomic `WriteManifest` | Writes `<artifactsDir>/manifest.json` atomically at run start, before each step, and after each step. |
| **Pipeline Execution** | `internal/pipeline/engine.go` | `Engine.RunForTask`, `stepHandoff`, `Engine.executeStep`, `expandText` | Refreshes `taskId` + `BuildTaskManifest` at every stage boundary, expands `{{taskStatus}}`/`{{taskPriority}}`/`{{taskNotes}}`/`{{taskCwd}}`/`{{taskTags}}`/`{{taskParentId}}`/`{{taskParentTitle}}`, injects `FormatHandoffPrompt` into every `agent` stage prompt. |
| **Pipelines TUI Header** | `internal/app/pages_pipe_data_cfg.go` | `drawPipelinesPage`, `formatSelectedRunHeader` | Reads cached task from `a.ui.cache.tasks` and renders clean selected-run header with task status/priority and `manifest` badge (or `no task`, zero `()`). |

---

## 6. Observable Acceptance Criteria (`AC-1` .. `AC-12`)

Every acceptance criterion is directly testable via compile-safe Red TDD tests in Stage 2:

- **`AC-1` (Manifest includes full task info & details):** Running a pipeline for a task with `title`, `status`, `priority`, `level`, `order`, `parentId`, `harness`, `cwd`, `notes`, `tags`, `starred`, and custom ad-hoc property (e.g. `owner: "alice"`) writes `manifest.json` containing top-level `taskId`, `taskTitle`, `manifestPath`, AND a `task` object with all those fields plus `parentTitle` resolved from the parent task and `props.owner == "alice"` (complete transparency).
- **`AC-2` (Manifest includes deterministic subtask tree & counts):** When the bound task has multi-level subtasks (ordered by `order`, mix of `done`, `in_progress`, `todo`, with subtask notes and tags), `manifest.json` populates `task.subtasks` in depth-first order with each subtask's `id`, `title`, `status`, `priority`, `level`, `parentId`, `notes`, `tags`, `props`, plus accurate `task.subtaskTotal` and `task.subtaskDone`.
- **`AC-3` (Manifest includes related task context, sorted & deduplicated):** When the bound task has directly related records (e.g. a `document` with `path`, a `link` with `url`, a `pr`), `manifest.json` includes them in `task.related` sorted deterministically by `(kind, id, edge, direction)` with `kind`, `id`, `title`, `edge`, `direction`, `status`, `path`, `url`, while excluding child subtasks (already in `task.subtasks`) and `run` records.
- **`AC-4` (Prior Stage Handoff prompt block includes task info & details):** In an agent step prompt (both Stage 1 and Stage 2+), the `Prior Stage Handoff & Disk Artifacts:` section includes the task title, ID, status, priority, parent task, cwd, tags, notes, subtask checklist (`done/total` + per-subtask status box, ID, title, notes), related context items, manifest path, and artifacts dir — without duplicating the subtask list twice in the same prompt.
- **`AC-5` (Prior Stage Handoff prompt includes prior completed stage summaries & outputs):** On Stage 2+ of a multi-stage pipeline, `manifest.json` records `steps[0].status == "passed"`, `steps[0].outputPath`, and non-empty `steps[0].summary`; Stage 2's `Prior Stage Handoff & Disk Artifacts:` block includes `- Prior stage 1 (<Name>) [passed]: <outputPath>` and its summary, plus any registered artifacts.
- **`AC-6` (Live refresh across stage boundaries):** When Stage 1 mutates the task (updates `notes`, changes `status`, or marks a subtask `done`), Stage 2 receives the refreshed task details in BOTH `manifest.json` (updated `task.notes`, `task.status`, `task.subtaskDone`, and `steps[1].status == "running"` written prior to Stage 2 start) AND Stage 2's `Prior Stage Handoff & Disk Artifacts:` prompt block.
- **`AC-7` (Mid-run task attachment refresh):** If a run begins with `taskId == ""` and a task ID is patched onto the `run` record during Stage 1, Stage 2 automatically picks up `taskId`, populates `manifest.task` in `manifest.json`, and includes full task info in Stage 2's handoff prompt.
- **`AC-8` (Empty & missing-task safety):**
  - When `taskId == ""`: `manifest.json` omits `task` (`"task"` key absent), run succeeds cleanly, and agent prompt handoff contains `- Task: (none bound)`.
  - When `taskId` references a nonexistent/deleted task: `manifest.json` omits `task`, run does not fail or panic, and agent prompt handoff contains `(task record unavailable in store)`.
- **`AC-9` (Template token expansion):** Shell/record/agent step templates containing `{{taskStatus}}`, `{{taskPriority}}`, `{{taskNotes}}`, `{{taskCwd}}`, `{{taskTags}}`, `{{taskParentId}}`, `{{taskParentTitle}}` expand to the task's values when bound and to `""` (zero raw `{{...}}` tokens) when unbound.
- **`AC-10` (Atomic manifest writes & failure/cancel persistence):** On passed, failed, or cancelled runs, `manifest.json` is valid parseable JSON on disk with accurate final step status (`passed`/`failed`/`cancelled`), and zero leftover `manifest-*.tmp` files remain in `artifactsDir`.
- **`AC-11` (Run schema & Pipelines TUI header states):**
  - `run` noun schema in `SeedDefaults` declares `artifactsDir` and `manifestPath` as `PropPath`.
  - `[5] Pipelines` renders clean header text across empty (no runs), bound task (shows task title + status/priority + `manifest`), unbound task (`no task`, NEVER `()`), running, failed, and `Esc`/focus toggle states with zero panics.
- **`AC-12` (Architecture, Encapsulation & Hygiene Gates):**
  - `go vet ./...` passes with 0 warnings.
  - `go test -count=1 ./internal/archtest ./internal/keymap ./internal/render ./internal/pipeline ./internal/dispatch ./internal/app` passes 100% green (`TestStrictEncapsulationBoundaries`, `TestSurfaceParity`, `TestNoBindingClashes`, `TestPageSwitchBindingHygiene`).
  - `internal/pipeline/engine.go` stays `<= 960` lines; `internal/pipeline/handoff.go` stays `< 300` lines.

---

## 7. Verification Commands (Stage 3 / Stage 4 / Stage 6)

```bash
cd /Users/unixsuperhero/proj/bright/gemini-neon-run-39cd14b6-manifest-task-handoff
GOWORK=off go vet ./...
GOWORK=off go test -count=1 ./internal/pipeline ./internal/store ./internal/dispatch ./internal/app ./internal/archtest ./internal/keymap ./internal/render
wc -l internal/pipeline/engine.go internal/pipeline/artifacts.go internal/pipeline/handoff.go internal/app/pages_pipe_data_cfg.go
```

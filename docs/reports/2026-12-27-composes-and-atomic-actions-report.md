# Why Bypassing `Composes` Bloated Mabuchii — Diagnosis, Fix, Code Examples & Diagrams

> [!NOTE]
> **Original Questions:**
>
> Please tell me why. Why composes? I think the first paragraph where you say that using composes force this other the imperative stuff. Are you saying composes is imperative? Because compositives should be composing declarative pieces, although the result might be imperative. But do we have atomic actions that are composable? And while we're wrapping them in imperative logic, please explain that to me simply.
>
> Can you write up a report on this and how it is negatively affecting or how the system today is problematic and how this would fix it and give code examples and diagrams.

**Baseline measured on:** Mabuchii `v0.3.135` (`b44d946`, `/Users/unixsuperhero/proj/bright/loc-audit`) — `internal/catalog` (38 files, **4,560 LOC**) + `internal/dispatch` (76 files, **24,050 LOC**).

---

## 1. Executive Summary (Plain English)

**`Composes` is 100% declarative — the problem is that Mabuchii built it and then never used it on a single built-in action.**

Mabuchii already has:
1. **Atomic, composable primitives** (`record.create`, `record.set`, `record.list`, `record.show`, `record.delete`, `relation.add`, `relation.remove`, `pane.spawn`, `pane.run_shell`, etc.).
2. **A declarative composition schema** on every `ActionSpec` (`Composes []CompositionStep` in `internal/catalog/catalog.go:54`).
3. **A working step runner** in `Dispatcher.execute()` (`internal/dispatch/dispatcher.go:217-218`) that already executes `Composes` automatically with `$args`, `$focus`, `$task`, and `$prev` variable substitution (`internal/dispatch/verbs.go:322-415`).

Yet out of **420 built-in `ActionSpec` definitions** (`330` atomic, `65` mid, `24` high), **`0` populate `Composes`**. Every single built-in action falls straight through to `dispatchBuiltin()` and **303 hand-written Go `switch` cases across 76 files (`24,050 LOC`)**. Even worse, those handlers call `d.store` directly **645 times** (`308 Get`, `96 List`, `41 Create`, `76 Patch`, `31 SetProperty`, `104 Relate`) — **bypassing Mabuchii's own rules engine, ref resolution, and invariant hooks on 107 direct mutation sites**.

| Verified Metric (`v0.3.135`) | Current Reality | With Declarative `Composes` |
|---|---|---|
| Built-in `ActionSpec`s using `Composes` | **0 / 420** (0%) | **~150–200 / 420** (all CRUD, toggle, cycle, multi-step workflows) |
| Imperative Go `switch` cases in `internal/dispatch` | **303 cases** across 76 files (**24,050 LOC**) | **~40–60 atomic & I/O cases** (~8,000–9,500 LOC) |
| Direct `d.store.Patch` / `SetProperty` (bypassing rules) | **107 call sites** across 43 file-occurrences | **0** (every mutation flows through atomic `record.*` chokepoint) |
| Rule-checked writes (`setPropertyWithRules` / `patchWithRules`) | **23 call sites** (~18% of writes) | **100%** of record mutations |
| Built-in vs. User verb parity (Constitutional Law #3) | **Split:** users compose JSON; built-ins compile Go | **Unified:** built-ins and user verbs share one data format & runner |

---

## 2. Architecture Today vs. Target Composable Pipeline

### How Actions Actually Execute Today (The Bypass Problem)

Notice how `len(spec.Composes) > 0` sits right on the hot path in `dispatcher.go:217`, yet **zero built-in actions ever take the green path**:

```mermaid
flowchart TD
    IN["Caller: TUI Key / Palette / CLI / MCP / Rule"] --> EXEC["Dispatcher.Execute()<br/>internal/dispatch/dispatcher.go:167"]
    EXEC --> PARAMS["Merge Param Defaults + resolveRefParams()"]
    PARAMS --> DYN{"User Dynamic Verb?<br/>kind='verb'"}
    DYN -- "Yes (User verbs only)" --> STEPS["executeSteps() / pipeline.RunSequence()<br/>Traceable · Variable-bound · Inspectable"]
    DYN -- "No (All 420 built-ins)" --> COMP{"len(spec.Composes) > 0?<br/>dispatcher.go:217"}
    COMP -- "0 / 420 built-ins<br/>(DEAD PATH TODAY)" --> STEPS
    COMP -- "420 / 420 built-ins" --> UI{"28-clause hardcoded<br/>UI action if-chain?"}
    UI -- "Yes" --> WINDOW["askWindow() / handleUIHeadless()"]
    UI -- "No" --> SWITCH["dispatchBuiltin()<br/>303 Go switch cases · 76 files · 24,050 LOC"]

    SWITCH -->|"23 sites"| RULES["setPropertyWithRules()<br/>Rules + Graph Sync + Cascade"]
    SWITCH -->|"107 sites (BYPASS!)"| RAW["d.store.Patch() / d.store.SetProperty()<br/>SKIPS Rules · SKIPS Ref Resolution · DRIFTS"]
    SWITCH -->|"33 sites"| RECURSE["Manual d.Execute() in Go<br/>(imperative hand-coded composition)"]

    RULES --> DB[("SQLite Store")]
    RAW --> DB
    STEPS --> EXEC
```

### How It Works When `Composes` Is Actually Used

Built-in mid/high actions and user-defined verbs collapse into **one declarative data pipeline**. Only genuine **atomic state verbs** (about 10–15) and **external I/O adapters** (PTY, git, GitHub, shell, HTTP) remain as Go code:

```mermaid
flowchart TD
    IN["Caller: TUI Key / Palette / CLI / MCP / Rule"] --> EXEC["Dispatcher.Execute()"]
    EXEC --> DATA{"Declarative Spec?<br/>(Built-in JSON or User kind='verb'<br/>with Composes steps)"}

    DATA -- "Yes (~150-200 mid/high verbs)" --> RUNNER["Unified Step Runner<br/>pipeline.RunSequence()<br/>Cycle guard · $args/$focus/$task/$prev · Audit trace"]
    RUNNER -->|"Invokes atomic verbs"| EXEC

    DATA -- "No (Atomic / I/O primitives only)" --> ATOMIC{"Atomic Kind"}
    ATOMIC -->|"Data Atomics (~12 verbs)"| REC["record.create · record.set · record.cycle<br/>record.toggle · record.list · record.delete<br/>relation.add · relation.remove"]
    ATOMIC -->|"External I/O Atomics"| IO["pane.spawn · pane.run_shell<br/>git.* · gh.* · web.* · mux.*"]

    REC --> GATE["SINGLE Mutation Chokepoint<br/>1. Schema ref & type validation<br/>2. Rules evaluation (100% coverage)<br/>3. Lifecycle hooks (lane/pane sync, cascade)<br/>4. Undo / History / Epoch event"]
    GATE --> DB[("SQLite Store")]
    IO -->|"Records state via record.*"| EXEC
```

---

## 3. Five Ways Today's Imperative Bypass Actively Hurts Mabuchii

### Problem 1: Silent Rule Bypasses (107 Direct Writes vs. 23 Checked Writes)
Mabuchii has a rules engine (`internal/dispatch/rules.go`) designed to react automatically when properties change. Because **`record.set`** (`internal/dispatch/handlers_records.go:106-140`) is the only place guaranteed to run `d.resolveProperties()` + `d.setPropertyWithRules()`, any handler that skips `record.set` and calls `d.store.Patch()` or `d.store.SetProperty()` directly **silently breaks user rules**.

Measured across `internal/dispatch/*.go`:
- **`d.store.Patch()` called directly:** **76 sites** across 27 files
- **`d.store.SetProperty()` called directly:** **31 sites** across 16 files (including `bulk.go:355`, `handlers_panes.go:307/316/332/483`, `handlers_projects.go:396`, `handlers_elements.go:36/144/236`, `handlers_git.go:70/261`)
- **`setPropertyWithRules()` / `patchWithRules()` called:** only **23 sites** across 10 files

**Consequence:** A user writes a rule *"when `status` changes to X, do Y"*. It works if triggered via `record.set`, and **silently fails** if triggered via a bulk action, pane handler, or bespoke noun verb.

### Problem 2: Three-Way Behavioral Drift on the Exact Same Operation
Because imperative handlers duplicate the same business logic instead of composing `record.set`, subtle contradictions have already crept in. Look at setting a task's `status` to `"done"` in `v0.3.135`:

| Entry Point | File & Line | Cascade Subtasks to Done? | Reads Live Schema Options? |
|---|---|---|---|
| `record.set` (`status="done"`) | `handlers_records.go:135-139` | Only if `taskCascadeDoneEnabled` setting is true | Yes (`resolveProperties`) |
| `task.cycle_status` | `handlers_tasks.go:85-107` | Only if `taskCascadeDoneEnabled` setting is true | **No** — hardcodes `{"todo","in_progress","review","done"}` |
| `task.complete` | `handlers_tasks.go:139-157` | **Ignores setting!** Uses `cascadeSubtasks` arg (default `true`) | No |

If you add a new status `"blocked"` to the `task` noun schema (which Constitutional Law #1 & #3 promise works without code changes), `record.set` accepts it immediately, while `task.cycle_status` **ignores it completely** because its Go slice is hardcoded at `handlers_tasks.go:91`.

### Problem 3: Re-Implementing Composition by Hand in Go (33 Manual `d.Execute` Chains)
When a handler *does* need two actions in a row — like `pr.review` spawning a pane and adding a `"reviews"` relation (`handlers_elements.go:47-84`) or `command.run` resolving a record and calling `pane.run_shell` (`handlers_workspace.go:75-106`) — developers hand-wrote Go glue calling `d.Execute(...)` inside a switch case (**33 times across 13 files**).
- None of those multi-step flows are inspectable in the TUI, CLI, or MCP (`mabu action show` cannot show you what steps `pr.review` runs).
- None of them can be customized, reordered, or extended by a user without editing Go and recompiling Mabuchii.
- Every one re-implements its own argument validation, project inheritance (`d.applyInheritedProjects`), and record re-fetch (`if fresh, ferr := d.store.Get(...)`).

### Problem 4: Violates Constitutional Law #3 ("Instances Are Data, Code Is Only the System")
Today Mabuchii maintains **two separate worlds**:
- **User verbs (`kind="verb"`):** Declarative JSON steps executed by `executeSteps()` (`verbs.go:322`). Inspectable, editable live, hot-reloaded, traced per step.
- **Built-in actions (`420` specs):** Hardcoded Go structs in `internal/catalog/*_actions.go` (**4,560 LOC**) paired with hardcoded Go `switch` cases in `internal/dispatch/handlers_*.go` (**24,050 LOC**).

Every time a new noun is added (e.g., `checklist`, `topic`, `queue`, `command`), an agent has to copy-paste 5–10 CRUD/list/set/assign handlers into a new `handlers_<noun>.go` file and a new `<noun>_actions.go` catalog file — directly fueling Mabuchii's 19.2× LOC explosion.

### Problem 5: Fragile Argument Parsing & Inconsistent Empty/Ref Handling
Every imperative handler manually calls `strArg`, `boolArg`, `intArg`, `strings.TrimSpace`, and ad-hoc error checks (`if title == "" { return ... }`). Some handlers trim whitespace (`command.create`), some don't (`task.create`); some call `d.resolveProperties()` (`record.create`, `record.set`), most don't (`command.create`, `task.add_subtask`). Centralizing mutations inside atomic primitives fixes every caller at once.

---

## 4. Concrete Before / After Code Examples (Real Mabuchii Code)

### Example 1: Single-Step Field Mutation — `task.complete`

#### Before (Today — `internal/dispatch/handlers_tasks.go:139-157`, 19 lines of Go + drifts from `record.set`)
```go
case "task.complete":
    id := strArg(args, "id")
    rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
    if err != nil {
        return Result{}, true, err
    }
    updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", "done")
    if err != nil {
        return Result{}, true, err
    }
    cascaded := 0
    if boolArg(args, "cascadeSubtasks", true) { // <-- DRIFT: ignores taskCascadeDoneEnabled setting!
        cascaded = d.cascadeTaskDone(ctx, id)
    }
    msg := fmt.Sprintf("Completed %s", updated.Title())
    if cascaded > 0 {
        msg = fmt.Sprintf("Completed %s (+%d subtask(s))", updated.Title(), cascaded)
    }
    return Result{ActionID: actionID, Message: msg, Done: updated}, true, nil
```

#### After (Declarative `Composes` — 0 lines of Go, 100% consistent with `record.set`)
```json
{
  "id": "task.complete",
  "noun": "task",
  "verb": "complete",
  "title": "Complete Task",
  "tier": "mid",
  "mode": "minor.task",
  "defaultKey": "x",
  "params": [
    { "name": "id", "targetKind": "task", "required": true }
  ],
  "composes": [
    {
      "action": "record.set",
      "args": { "kind": "task", "id": "$args.id", "key": "status", "value": "done" }
    }
  ]
}
```
**Result:** Deletes 19 lines of Go, eliminates the `cascadeSubtasks` vs. `taskCascadeDoneEnabled` drift, guarantees rules fire, and lets a user customize `task.complete` (e.g., adding a second step to archive its lane) purely in data.

---

### Example 2: Multi-Step Create + Relate — `command.create`

#### Before (Today — `internal/dispatch/handlers_workspace.go:18-58`, 41 lines of Go bypassing `record.create`)
```go
case "command.create":
    title := strings.TrimSpace(strArg(args, "title"))
    cmdText := strings.TrimSpace(strArg(args, "command"))
    if title == "" {
        return Result{}, true, errors.New("title is required")
    }
    if cmdText == "" {
        return Result{}, true, errors.New("command is required")
    }
    props := map[string]any{
        "title":   title,
        "command": cmdText,
        "starred": boolArg(args, "starred", false),
    }
    if cwd := strings.TrimSpace(strArg(args, "cwd")); cwd != "" { props["cwd"] = cwd }
    if desc := strings.TrimSpace(strArg(args, "description")); desc != "" { props["description"] = desc }
    taskID := strings.TrimSpace(strArg(args, "taskId"))
    if taskID != "" { props["taskId"] = taskID }
    projectID := strings.TrimSpace(strArg(args, "projectId"))
    if projectID != "" { props["projectId"] = projectID }
    rec, err := d.store.Create(ctx, "command", "", props) // <-- bypasses record.create's resolveProperties!
    if err != nil {
        return Result{}, true, err
    }
    if taskID != "" {
        _, _ = d.store.Relate(ctx, rec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
    }
    d.applyInheritedProjects(ctx, rec, parseStringListArg(projectID), domain.Ref{Kind: "task", ID: taskID})
    if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
        rec = fresh
    }
    return Result{ActionID: actionID, Message: fmt.Sprintf("Saved command %s (%s)", rec.Title(), rec.ID), Done: rec}, true, nil
```

#### After (Declarative `Composes` — 0 lines of Go; `record.create` already handles `resolveProperties`, `applyInheritedProjects`, and `PropRef` edge sync!)
```json
{
  "id": "command.create",
  "noun": "command",
  "verb": "create",
  "title": "Save Command",
  "tier": "mid",
  "params": [
    { "name": "title", "required": true },
    { "name": "command", "required": true },
    { "name": "cwd" },
    { "name": "description" },
    { "name": "starred", "default": false },
    { "name": "taskId", "targetKind": "task" },
    { "name": "projectId", "targetKind": "project" }
  ],
  "composes": [
    {
      "action": "record.create",
      "args": {
        "kind": "command",
        "title": "$args.title",
        "projectId": "$args.projectId",
        "props": {
          "command": "$args.command",
          "cwd": "$args.cwd",
          "description": "$args.description",
          "starred": "$args.starred",
          "taskId": "$args.taskId"
        }
      }
    },
    {
      "action": "relation.add",
      "when": "$args.taskId",
      "args": {
        "fromKind": "command",
        "fromId": "$prev.id",
        "edge": "attached_to",
        "toKind": "task",
        "toId": "$args.taskId"
      }
    }
  ]
}
```
**Result:** Deletes 41 lines of bespoke Go, restores `resolveProperties` validation, and reuses `record.create`'s single project-inheritance path. The exact same pattern eliminates `note.create`, `link.create`, `snippet.create`, `document.create`, `service.create`, and `checklist.create`.

---

### Example 3: Schema-Driven Enum Cycling — `task.cycle_status`

#### Before (Today — `internal/dispatch/handlers_tasks.go:85-107`, 23 lines of Go with hardcoded options)
```go
case "task.cycle_status":
    id := strArg(args, "id")
    rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
    if err != nil {
        return Result{}, true, err
    }
    order := []string{"todo", "in_progress", "review", "done"} // <-- HARDCODED! Ignores noun schema!
    cur := rec.StringProp("status")
    next := order[0]
    for i, st := range order {
        if st == cur {
            next = order[(i+1)%len(order)]
            break
        }
    }
    updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "status", next)
    // ... plus duplicate cascade logic ...
```

#### After (One 20-line atomic `record.cycle` primitive + declarative JSON for EVERY enum across ALL nouns)
```json
{
  "id": "task.cycle_status",
  "noun": "task",
  "verb": "cycle_status",
  "title": "Cycle Task Status",
  "tier": "mid",
  "defaultKey": "s",
  "params": [{ "name": "id", "targetKind": "task", "required": true }],
  "composes": [
    {
      "action": "record.cycle",
      "args": { "kind": "task", "id": "$args.id", "key": "status" }
    }
  ]
}
```
Because `record.cycle` reads `PropertySpec.Options` from the noun's live schema and delegates the write to `record.set`, **every enum cycle verb on every noun** (`task.cycle_status`, `task.cycle_priority`, `lane.cycle_status`, `checklist_item.cycle_state`, and any future user-defined noun) works with **zero Go code** and respects live schema edits automatically.

---

### Example 4: Cross-Subsystem Orchestration — `pr.review`

#### Before (Today — `internal/dispatch/handlers_elements.go:47-70`, Go glue calling `d.Execute` + `d.store.Relate`)
```go
case "pr.review":
    rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
    if err != nil { return Result{}, true, err }
    harness := cmp.Or(strArg(args, "harness"), d.store.DefaultHarness(ctx))
    prompt := fmt.Sprintf("Review PR #%s (%s): %s [%s]",
        rec.StringProp("number"), rec.StringProp("repo"), rec.Title(), rec.StringProp("url"))
    spRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
        "harness": harness,
        "title":   fmt.Sprintf("Review PR #%s", rec.StringProp("number")),
        "taskId":  rec.StringProp("taskId"),
        "prompt":  prompt,
    })
    if err != nil { return Result{}, true, err }
    if pRec, ok := spRes.Data.(domain.Record); ok {
        _, _ = d.store.Relate(ctx, pRec.Ref(), "reviews", rec.Ref(), nil)
    }
    return Result{..., UIEffect: "focus_agents"}, true, nil
```

#### After (Declarative `Composes` — Chains two atomic actions cleanly in data)
```json
{
  "id": "pr.review",
  "noun": "pr",
  "verb": "review",
  "title": "Review PR in Agent Pane",
  "tier": "high",
  "uiEffect": "focus_agents",
  "params": [
    { "name": "id", "targetKind": "pr", "required": true },
    { "name": "harness" }
  ],
  "composes": [
    {
      "action": "record.show",
      "args": { "kind": "pr", "id": "$args.id" }
    },
    {
      "action": "pane.spawn",
      "args": {
        "harness": "$args.harness",
        "title": "Review PR #$prev.record.props.number",
        "taskId": "$prev.record.props.taskId",
        "prompt": "Review PR #$prev.record.props.number ($prev.record.props.repo): $prev.record.props.title [$prev.record.props.url]"
      }
    },
    {
      "action": "relation.add",
      "args": {
        "fromKind": "pane",
        "fromId": "$prev.id",
        "edge": "reviews",
        "toKind": "pr",
        "toId": "$args.id"
      }
    }
  ]
}
```

### Runtime Sequence Comparison (`pr.review`)

```mermaid
sequenceDiagram
    autonumber
    actor User as User / Key / MCP
    participant D as Dispatcher.Execute
    participant R as Step Runner (Composes)
    participant A as Atomic Primitives
    participant G as Rules + Store Gate

    User->>D: Execute("pr.review", {id: "pr-42"})
    D->>D: Validate params & resolve refs
    D->>R: executeSteps(spec.Composes)
    R->>A: Step 1: record.show(kind="pr", id="pr-42")
    A-->>R: $prev = PR #42 record
    R->>A: Step 2: pane.spawn(title="Review PR #42", prompt=...)
    A->>G: record.create(kind="pane") + Rules + Graph Sync
    G-->>A: pane-9a1b
    A-->>R: $prev = pane-9a1b
    R->>A: Step 3: relation.add(pane-9a1b --reviews--> pr-42)
    A->>G: store.Relate + Rules + Epoch Event
    G-->>A: ok
    R-->>D: Unwrapped final result + step trace + UIEffect("focus_agents")
    D-->>User: Result (inspectable, editable, rule-safe)
```

---

## 5. Clear Boundary: What Stays Imperative Go vs. What Becomes Declarative `Composes`

Declarative composition does **not** mean turning JSON into a programming language. The boundary is crisp:

| Category | Lives In | Examples | Why |
|---|---|---|---|
| **Universal Data Atomics (~12 verbs)** | **Go** (1 canonical file) | `record.get`, `record.list`, `record.create`, `record.set`, `record.cycle`, `record.toggle`, `record.delete`, `record.undo`, `relation.add`, `relation.remove`, `relation.list` | These are the *system's* single transactional & rule-checked chokepoints. |
| **External I/O & Domain Mechanics** | **Go** (focused adapters) | `pane.spawn`, `pane.send`, `pane.run_shell`, `git.merge`, `gh.pr_diff`, `task.indent`/`outdent` (tree math), `daemon.upgrade`, `web.open` | Real OS/PTY/subprocess I/O or non-trivial pure algorithms belong in Go. |
| **Noun Convenience & CRUD Verbs (~120+)** | **Data (`Composes` JSON)** | `task.complete`, `task.list`, `task.cycle_status`, `command.create`, `command.list`, `queue.hold`, `project.assign`, `note.*`, `link.*`, `snippet.*`, `checklist.create` | Pure combinations of atomic data verbs with fixed `kind`, `key`, `edge`, or `filters`. |
| **Multi-Step Workflows (~40+)** | **Data (`Composes` JSON)** | `pr.review`, `command.run`, `task.add_subtask`, `lane.start` (create + claim + relate), `question.ask` | Orchestrate 2–4 atomic verbs cleanly; users can inspect or customize every step. |

---

## 6. The 4 Small Engine Upgrades Needed to Unlock Full Adoption

Mabuchii's `executeSteps()` (`internal/dispatch/verbs.go:322`) is already ~80% of the way there. Only **4 small, generic additions** (total ~250 LOC of Go) are needed to delete **~14,000–16,000 LOC** of imperative handlers:

1. **Add 2 missing data atomics:**
   - `record.cycle(kind, id, key)` — cycles through the live `PropertySpec.Options` from the noun schema and writes via `record.set`.
   - `record.toggle(kind, id, key)` — flips any boolean property and writes via `record.set` (replaces `toggle_star`, `toggle_pin`, `hold`, `mute`, `unread`, etc.).
2. **Add `filters` map + `excludeArchived` to `record.list`:**
   - Currently `record.list` (`handlers_records.go:18-29`) lacks generic `filters: map[string]string` (which `d.store.List` already supports!). Passing `filters` through `record.list` immediately eliminates `task.list`, `command.list`, `command.pick`, and ~15 other noun-specific list handlers.
3. **Add optional `when` guard & result unwrapping to `CompositionStep`:**
   - `when: "$args.taskId"` lets optional steps (like attaching a `relation.add` only if `taskId` was provided) skip cleanly without Go `if` blocks.
   - Return the last step's `Data` / `Done` cleanly (preserving exact CLI/MCP JSON contracts!) while keeping the full step trace in `Meta["steps"]`, plus allow `ActionSpec.UIEffect` in data instead of returning hardcoded `UIEffect: "focus_agents"` in Go.
4. **Add an `archtest` ratchet (`TestNoDirectStoreBypassInDispatch`):**
   - Ban `d.store.Patch(` and `d.store.SetProperty(` outside the single atomic `handlers_records.go` chokepoint, guaranteeing **0% rule bypasses** going forward.

---

## 7. Bottom-Line Impact

- **Zero behavioral regression, higher reliability:** Every mutation flows through one validated, rule-checked, undo-tracked chokepoint instead of 107 unguarded `d.store` call sites.
- **Massive LOC reduction:** Moves ~150–200 built-in actions from imperative Go (`handlers_*.go` + `catalog/*_actions.go`) into declarative JSON `Composes` specs — cutting **`internal/dispatch` + `internal/catalog` by ~14,000–16,000 LOC** (over 50% of those two layers alone).
- **True Constitutional Law #3 parity:** Adding a new noun or workflow becomes editing a JSON data file — and users gain the exact same inspectability and composability over built-in actions that they already have over custom `kind="verb"` records.

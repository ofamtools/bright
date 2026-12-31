# LOC audit of Mabuchii (Opus 5.6)

> [!NOTE]
> **Original Prompt (`task-1dbc5f23`):**
>
> do a review of bright to see why the size of the codebase has exploded and what concepts and data can be extracted and what subsystems can be formed and what subsystems or packages can be extracted into separate reusable libraries to enable composition and return the size of bright's codebase back to a managable size (<40,000-60,000 LOC) without sacrificing functionality or behavior. have astra 6.3, opus 5.6, and neon all act as orchestrators to do their own necessary research and provide their own independant reports that include explanatons of intermediate steps, which design principles they would apply, why, before/after and pros/cons. have them use the following skills: `/data-and-contracts` `/data-first-design` `/consolidation-audit` `/principle-foundational-thinking`

Independent report for `task-1dbc5f23`, lane `lane-f5e2a39a`. Measured on `b44d946` (v0.3.135). Read-only: no source file was changed.

**How to read it.** "Fact" means counted by a script or read at the given line. "Estimate" is a judgement and is marked. All sizes are lines of non-test Go, with comments and blank lines, unless it says otherwise.

---

## 1. Verdict and target size

**Mabuchii can get to about 60,000 lines. My estimate is 60,700, with a range of 55,000 to 95,000. I found no evidence for a plan that reaches 40,000 with all functions kept.**

Three results decide the plan:

1. **Copies are not the main cause.** Removing every repeated block of 40 or more tokens would save at most 33,600 lines and leave about 235,000.
2. **Moving code is not shrinking it.** In my budget 148,000 lines move to libraries, 51,000 are replaced by shared engines, and 9,000 become data. Only the last two make the whole system smaller.
3. **You already have the counterexample.** Matomeru uses the ochazuke library (55,513 lines) and is still 205,569 lines itself. A library alone did not keep the app small.

So the order matters: first make pages and actions data, then move subsystems out.

### Budget by layer

The first column is fact and adds up to 268,564. The others are estimates, made per package.

| Layer | Now | To a library | Go literal to data | Replaced by shared engine | Stays in Mabuchii |
|---|--:|--:|--:|--:|--:|
| Pages and `view` | 78,966 | 20,668 | 0 | 39,283 | 19,015 |
| `proto` (prototype gallery) | 33,357 | 33,357 | 0 | 0 | 0 |
| `app` | 31,935 | 16,285 | 0 | 5,650 | 10,000 |
| `dispatch` | 24,050 | 11,450 | 0 | 3,200 | 9,400 |
| `domain` | 18,175 | 12,306 | 0 | 369 | 5,500 |
| `store` | 14,191 | 6,800 | 4,671 | 20 | 2,700 |
| Pipeline, queue, scheduler | 12,635 | 7,071 | 0 | 1,064 | 4,500 |
| Daemon, setup, cmd, misc | 10,565 | 3,837 | 600 | 378 | 5,750 |
| Terminal: vt, render, mux, keymap, textedit | 10,035 | 9,556 | 0 | 59 | 420 |
| Git and GitHub | 9,565 | 7,680 | 0 | 528 | 1,357 |
| `mdweb`, `web` | 8,932 | 8,298 | 0 | 134 | 500 |
| Agent signals and transcripts | 7,096 | 5,773 | 0 | 73 | 1,250 |
| Catalog, CLI, MCP | 5,994 | 1,734 | 3,736 | 224 | 300 |
| System monitor | 3,068 | 3,068 | 0 | 0 | 0 |
| **Total** | **268,564** | **147,883** | **9,007** | **50,982** | **60,692** |

<!-- loc-chart:start -->
> **Graphs (3 views):** [Chart 1 · LOC Budget by Layer](#chart-1-loc-budget-by-layer) — *Full Layer Stack (Mabuchii + Library + Engine + Data) · Stays in Mabuchii vs. To a Library · True Reduction (Shared Engine + Go to Data)*
<!-- loc-chart:end -->


| Case | Mabuchii | What must be true |
|---|--:|---|
| Good | about 55,000 | What stays also shrinks by 10% |
| Base | about 60,700 | The table above |
| Weak | about 95,000 | Conversion gives 60% of the estimate; 85% of the split-up packages can leave |
| Only proto, `mdweb` and the terminal kit leave | about 212,000 | No conversion at all |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 2 · Scenario Sensitivity Analysis](#chart-2-scenario-sensitivity-analysis) — *Good / Base / Weak / Libraries-Only Scenarios*
<!-- loc-chart:end -->


**The biggest unknown is the 39,283 lines of page code.** Phase 3 tests it on three pages before the rest of the plan depends on it.

**The size of the whole system.** Mabuchii plus its libraries would be about 213,000 lines of Go: 60,700 + 147,900 + about 4,000 of new engine code. About 11,500 lines of JSON come on top. That is about 21% less Go, not 77% less.

---

## 2. Why Mabuchii grew

### The growth

| Version | Date | Lines |
|---|---|--:|
| v0.1.0 | Dec 20 | 13,969 |
| v0.3.17 | Dec 22 | 69,068 |
| v0.3.53 | Dec 24 | 94,075 |
| v0.3.89 | Dec 25 | 165,430 |
| v0.3.113 | Dec 26 | 208,171 |
| v0.3.135 | Dec 26 | 268,564 |

<!-- loc-chart:start -->
> **Graphs (4 views):** [Chart 3 · Codebase Growth Over Time](#chart-3-codebase-growth-over-time) — *Proportional Wall-Clock Time + Trend Fits · Growth Velocity (LOC Added per Hour) · Semi-Log Scale (Exponentiality Check) · Evenly-Spaced Sampled Versions*
<!-- loc-chart:end -->


The last 22 versions added 60,393 lines, which is as much as the whole target.

### Cause 1: every feature adds code and none takes code away

- Over the whole history, commits added 319,096 lines and deleted 50,531. That is 6.3 to 1.
- `feat` commits: +177,964 and -22,520.
- `refactor` commits also added more than they removed: +7,786 and -5,735.

### Cause 2: each page is its own program

- The page packages have 74,859 lines. The contract they share (`internal/page/*.go`) has 1,315.
- The shared list cursor has 288 lines (`internal/page/list`).
- Outside `proto`, 49 packages write their own `Draw`, 45 their own `Do`, 42 their own `Facts`, 32 their own `settle`.
- Drawing functions alone are about 14,100 lines in the page packages (by function name).

| Concern | Own version in | Shared part today |
|---|---|---|
| Section headers | 11 packages | None for list pages |
| List and detail split | 18 packages | None |
| Tree and fold | 17 packages | None |
| Columns | 18 packages | `list.FitColumns`, used by 4 |
| Status colour | 18 packages | `render.StatusColor` |
| Search text | 15 packages keep their own field | `searchbox`, used by 11 |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 4 · Duplicated UI Concerns Across Pages](#chart-4-duplicated-ui-concerns-across-pages) — *Packages Reinventing Each Shared Concern*
<!-- loc-chart:end -->


### Cause 3: the good abstraction was built and then not used

- `internal/view` (4,107 lines) draws records from JSON. 19 built-in views exist.
- Only 9 page packages import it, for cards and record pages. **No list page is drawn by it.**
- The spec names what is missing: "`split` and `tabs`; the task row and tree; keys other than enter" (`docs/spec-view-record.md:192`).
- The same holds for actions. `ActionSpec.Composes` can build an action from other actions, and the dispatcher runs it (`dispatch/dispatcher.go:217`). **No built-in action uses it.**

### Cause 4: moving a page into its own package made it bigger

All ten large moves that I measured added code:

| Commit | What moved | Net lines |
|---|---|--:|
| `4bc2e33` | Show page to view records | +1,343 |
| `9acab41` | Feed and composer | +803 |
| `58a4706` | Tasks | +695 |
| `28021c4` | Questions | +465 |
| `6ee13c3` | Data and Config | +340 |
| `e603bcf` | Show page to a package | +271 |
| `7f46272` | Agents | +221 |
| `f18e228` | Form | +218 |
| `f762ce2` | Pipelines | +181 |
| `ea32b25` | Picker | +164 |
| **Sum** | | **+4,701** |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 5 · Subpackage Extraction Overhead (+4,701 LOC)](#chart-5-subpackage-extraction-overhead-4-701-loc) — *Net LOC Added per Extraction Commit*
<!-- loc-chart:end -->


The packages have clean borders now, which is worth something. But the unit that moved was the *procedure*, not the *model*.

### Cause 5: the gates check form, not size

- No non-test file may pass 1,000 lines, except the few on a list. So big things were cut into many files.
- `App` still has **887 methods with 19,061 lines** over its files. `Dispatcher` has 360 methods with 14,328 lines.
- `access_debt.json` still allows 572 outside uses of `uiState` and 139 of `dataCache`.
- No gate asks "does this page need Go at all?"

### Cause 6: every change keeps its old version

- The rule that each UI change needs an opt-out setting is kept in Go branches. There are 236 settings in the running store, 127 of them on/off, and about 193 places that read one.
- The strongest case is two complete old pages: `questions_before` and `pipelines_before` (`app/asks_host.go:12`, `app/pipeline_tabs.go:15`). Their packages have 3,287 lines, though part of `questions` is also used by Feed and the forms.

The rule is fine. It is expensive only because a layout is code. If a layout is a record, the old one costs about 40 lines of JSON.

### Cause 7: things that are not Mabuchii are inside Mabuchii

- **`proto`: 33,357 lines, 12% of the code.** These are prototype templates by four models with made-up data. No real page uses them. Only `app` imports them, for the Prototypes page.
- **`mdweb`: 8,298 lines, a copy.** Matomeru has the same 23 files. About 140 lines differ in total.
- `sysmon`, `transcript`, git access and AI usage limits know nothing about Mabuchii's pages.

### What is not a cause

- **Dead code:** 175 functions, 1,769 lines. Delete them, but it is 0.7%.
- **Exact copies:** about 7,200 lines, in blocks of 40 or more tokens.
- **Comments and blank lines:** 11% (238,766 lines are code).

---

## 3. Principles, and which border each one draws

| Principle | What it says here | Decision it drives |
|---|---|---|
| `/data-and-contracts` | Find the data that drives behaviour, and who may change it | A page is source, rows, columns, keys and empty text. That is a record, so it leaves Go. |
| `/data-first-design` | Model the thing, not the procedure. One instance, many answers | `Page.Draw` and `Dispatcher.dispatchTaskAction` are procedures. `Outline`, `WorkingTree` and `Transcript` are things. |
| `/data-first-design` | Presentation holds no logic | The view engine only places answers. "Is this run left behind?" stays a method in Mabuchii's domain. |
| `/consolidation-audit` | Finish an existing abstraction before you invent one | Widen `view`, `Composes` and `builtin_records`. Do not start a second UI framework. |
| `/consolidation-audit` | Reject likeness that is only chance | See the "Do not merge" list below. |
| `/principle-foundational-thinking` | Shapes first, then logic. Dead code out first | Phase 1 deletes and sets up gates. Phase 2 fixes the shapes. Pages follow. |
| Law: instances are data, code is the system | Nouns, settings, keys, pages and composed verbs are data | 9,007 lines of Go literals go to files that already have a loader. |
| Law: the enabling principle | Never lose a possibility | Old layouts stay as view records. Extension pages get the same engine as built-in ones. |
| Law: strict encapsulation | Only method calls across a border | A library exports values and methods. It never sees `*store.Store` or `App`. |
| Law: universal noun composition | Anything combines with anything | Views never limit which noun they draw. The engine has no list of page kinds. |

**Where I weigh two rules against each other.** "Atomic capabilities stay available" speaks against hiding small functions in an engine. So the engine exports its parts (cursor, outline, columns, split). A page that needs its own drawing uses them directly.

### Do not merge

| Pair | Looks alike because | Keep apart because |
|---|---|---|
| `store.Change`, `buildinfo.Change`, `domain.ChangeSet` | Same word | A saved edit, a line of release notes, and an undo group |
| `SummaryRequest`, `SummaryPromptInput` | Both feed a summary | One says how to run it, the other what the prompt contains |
| Tasks and Checklists | Same outline | Share the `Outline` part. The rules for done and status differ |
| Feed and Activity | Both list turns | Cards grouped by pane, and a time line of events |
| Agents and By pane | Both list panes | Live terminals, and records about panes |
| Retry in pipeline and in queue | Both count tries | Failed attempts of a step, and times an entry was made ready again |

---

## 4. Concepts and data to extract

### 4.1 A page becomes a view record

**Before.** `internal/page/schedules/schedules.go` has 256 lines: a cursor, fixed row heights, hit zones, four section titles in a `switch`, and four `Sprintf` formats.

**After.** I wrote this page as a view to test the ratio: **23 lines, 2.2 KB**. One section of it:

```json
{ "name": "services", "show": "section", "text": "RUNNING BACKGROUND SERVICES",
  "style": { "color": "emerald" }, "each": { "of": "runningServices" }, "parts": [
    { "use": "row.starred" },
    { "text": "[{status|upper}] {url|command} · pane={paneId.title}",
      "style": { "color": "dim", "width": -1 } } ] }
```

It does not run today. The engine needs these additions first:

| Missing in `view` | Which pages need it |
|---|---|
| Shape `page`: a root without an owner record | All |
| Named sources such as `runningServices`, supplied by Mabuchii | Most |
| `split`, `tabs`, `outline` holders | Tasks, Checklists, Nouns, Runs, Branches |
| Any key in `on`, not only enter | All |
| Formats: `clock`, `ago`, `onoff`, `upper` | Most |
| Filters with a list of values, and grouping by a property | Most |

- **For:** a new page needs no Go. The owner can edit any page. Search, mouse and star column work the same everywhere.
- **Against:** errors show up when a view is read, not when it compiles. The existing check for views (`view/check.go`) covers part of that. An engine that wants to express everything turns into a bad programming language.
- **Border:** a view may choose, place, format and filter. Anything that computes is a named source or a method in Go.

### 4.2 Actions that only change a value

**Before.** `task.cycle_status`, `task.pick_status` and `task.complete` can each set a task to done. The first runs the cascade itself with its own message. The second calls the third. All three are hand-written in `dispatch/handlers_tasks.go:85-158`.

**After.**

```json
{ "id": "task.pick_status", "ask": "status",
  "composes": [ { "action": "record.set", "args": { "kind": "task", "id": "$id", "key": "status", "value": "$status" } } ] }
```

The cascade becomes one rule on the transition to `done`. `setPropertyWithRules` already runs rules at that place.

- **Size (estimate):** of 317 action IDs in the dispatcher, up to 112 only write and 82 only read, 3,131 lines together. That is an upper limit. I count 1,900.
- **For:** one path to "done", so the message and cascade cannot differ.
- **Against:** a rule is less visible than code. Show it on the page of the noun.

### 4.3 Where an action runs

**Before.** One `if` with about 30 action IDs decides which actions belong to the screen (`dispatch/dispatcher.go:222`):

```go
if strings.HasPrefix(actionID, "ui.") || actionID == "artifacts.browse" ||
   actionID == "attachment.paste" || actionID == "scope.pick" || ... // and so on
```

**After.** One field on the action: `"runsIn": "window"`.

- **For:** a new action needs no edit of the dispatcher. MCP and help can show it.
- **Against:** none that I found. This is a good first change.

### 4.4 Nouns, settings, actions and keys

**Before.** Three Go functions are mostly literals: `BuiltinActions` (2,368 lines), `defaultNouns` (1,376) and `defaultSettings` (760). The 147 key bindings are JSON inside a Go string (`catalog/bindings.go:60`).

**After.** JSON files, read by the loader that exists: `store/builtin_records.go` already reads `settings` and `nouns` and refuses unknown fields. One file uses it today (`trusted_folders.json`).

- **Computed values:** a few option lists, such as `domain.ProjectColorOptions()`, become a named list.
- **For:** built-in and own nouns use the same path, as the laws ask.
- **Against:** the line count of the JSON is about the same. **This moves 8,400 lines; it does not remove them.**

### 4.5 Page facts

**Before.** One more page needs edits in about ten places in `app`: the ID (`state.go:23`), the list of pages (`page_host.go:72`), label, icon, colour and nouns (`nouns_host.go:63`), scope (`scope.go:405`), history, reply, and more.

**After.** One `page` record: `{ "id": "nouns", "label": "Nouns", "icon": "◈", "kinds": ["noun"], "view": "page.nouns", "sources": ["noun"] }`.

- **For:** custom, extension and built-in pages become the same thing.
- **Against:** the 25 host adapters (3,994 lines) do not all go away. Those that do real work, such as Replay, stay.

### 4.6 Small words

Fact: 11 page packages have their own "2 files" function, and there are 10 formatters for time.

| Case | Queues | Runs | Difference |
|---|---|---|---|
| 72 hours | `72h 00m` | `3 days` | DIFF |
| 90 seconds, in words | `1 minute` | `a minute` | DIFF |
| 90 seconds, short | `1m 30s` | `1m 30s` | SAME |

One `words` value with `Count`, `Took` and `Ago`. It saves only a few hundred lines, but the app then speaks with one voice.

---

## 5. Subsystems to form inside Mabuchii

Do this before any code leaves the repo. A border that does not hold inside will not hold outside.

| Subsystem | Owns | Contract | Made from |
|---|---|---|---|
| **Records** | Record, noun, link, history, undo | `Get, Query, Apply(Change), Watch` | `store`, half of `domain`, generic handlers |
| **Actions** | What can be done, and who may start it | `Specs, Run(id, args)` | `catalog`, `cli`, `mcp`, core of `dispatch` |
| **Pages** | View engine, outline, dialogs, tabs | `Page`, `Snapshot`, `Effect` | `view`, `page`, half of `app` |
| **Terminal** | Cells, keys, editing, panes | `Screen, Terminal, Panes, Keys` | `vt`, `render`, `mux`, `keymap`, `textedit`, copy mode |
| **Git** | What a worktree is and what may happen to it | `WorkingTree, Checkout, Commits` | `gittrack`, `gitwork`, `ghcli`, git parts of `pipeline` |
| **Agents** | What an agent said and did | `Transcript, Turn, Usage, Hook` | `signals`, `transcript`, `turntext`, usage |
| **Flow** | Steps, runs, queue, timers | `Runner.Run(Flow)`, `StepKind` | `pipeline`, `queue`, `scheduler` |
| **Mabuchii** | Tasks, lanes, projects, coordination, decisions | Uses all of the above | What stays |

### Before and after

| Topic | Before | After |
|---|---|---|
| Who may read the store | 15 packages import it | Records, plus thin adapters |
| Who knows `App` | 887 methods share one struct | A loop that hands events to Pages, Terminal and Mabuchii |
| Git commands | 9 places start `git` | 1 runner |
| Program calls in `domain` | `provider_usage.go` starts programs | `domain` has only values and rules |
| Direction of imports | `view` imports `page/filelist` | Pages import the engine, never the reverse |

### Example: Git

Fact: nine places in eight files start `git`, and eleven calls ask for `status --porcelain` with different flags.

| | `gittrack` | `gitwork` | `pipeline` | `dispatch` |
|---|---|---|---|---|
| Time limit | Yes | Yes | None of its own | 20 s, or none in `handlers_worktree.go:144` |
| Repo from the caller's environment | Handled | Handled | **Not cleared** | Cleared in one of two files |
| Stop | Kills git | Asks the whole group, then kills it | Asks the whole group | Kills git |

**One value answers all of them.** `WorkingTree` is read once and then answers `Branch()`, `Files()`, `Untracked()`, `IsClean()`, `AheadBehind()`. This is the "one instance, many answers" rule. Its options say which untracked files count, because those differences are wanted.

- **For subsystems:** each can be tested without the app, and an agent needs to read about 10,000 lines instead of 268,000.
- **Against:** the first step adds adapters, so the count goes up for a short time. The history shows that. The gate in section 7 limits it.

---

## 6. Libraries to extract

### Candidates

| Library | Lines from Mabuchii | Owns | Second user today | Ready |
|---|--:|---|---|---|
| `mdweb` | 8,298 | Markdown and file server, proxy | **Matomeru, as a copy** | Now, no Mabuchii imports |
| `gallery` | 34,397 | Prototype templates and their stage | `o-proto` is a natural home | After `tuikit` |
| `tuikit` | 13,656 | Screen, terminal, panes, keys, editor, copy mode, socket and upgrade | The gallery | `vt` now; the rest needs about 25 `domain` names cut |
| `sysmon` | 4,324 | Processes, disk, memory, clean-up | None yet | After its row types move out of `domain` |
| `records` | 17,334 | Record store, schema, history, undo, actions on CLI and MCP | None yet | After Phase 2 |
| `pagekit` | 25,823 | View engine, outline, form, picker, tabs | None yet | After Phase 4 |
| `gitkit` | 20,162 | Git reads and safe git actions, GitHub, their pages | `o-git` overlaps; fit not checked | After it stops using the store |
| `agentkit` | 14,718 | Transcripts, hooks, usage, headless AI jobs, message queue | Matomeru has its own version | After it stops using the store |
| `flow` | 6,171 | Steps, runs, queue, timer | None yet | Last |
| `replay`, `relnotes` | 3,000 | Two self-contained features | None yet | Any time after `pagekit` |

<!-- loc-chart:start -->
> **Graphs (1 view):** [Chart 6 · Candidate Reusable Libraries](#chart-6-candidate-reusable-libraries) — *LOC Extracted per Candidate Library*
<!-- loc-chart:end -->


### What depends on what

```mermaid
flowchart TD
  bright --> pagekit & gitkit & agentkit & flow & sysmon & gallery & mdweb
  pagekit --> records & tuikit
  gitkit --> pagekit
  sysmon --> pagekit
  gallery --> tuikit
  agentkit --> records
  flow --> records
```

`gitkit` and `sysmon` have a core without UI and a second package with their pages. A command line tool then needs only the core.

### Contracts (proposals)

```go
// pagekit: Mabuchii supplies the named sources, the engine does the rest.
type Sources interface {
    Query(q records.Query) []records.Record
    Named(name string, of records.Ref) ([]records.Record, bool) // "runningServices"
}

// flow: one step kind is one small type. Mabuchii adds "agent" and "commit".
type StepKind interface {
    Kind() string
    Run(ctx context.Context, step Step, given Values) (Outcome, error)
}

// agentkit: it reports, and never writes to a store.
type Sink interface{ Observed(Event) }
```

### What about ochazuke?

I would **not** move Mabuchii onto ochazuke in this plan. It is built on Bubble Tea, and Mabuchii has its own frame loop with a budget test for speed. Changing the UI kernel and the page model together would make any fault hard to place. Compare the two after Phase 6, when `tuikit` has a small public surface.

### For and against separate repositories

| | One repo, several modules | One repo per library |
|---|---|---|
| A change over a border | One commit | Two releases, in order |
| Mabuchii's release queue | Works as it is | Needs a version step |
| Reuse by other tools | Works, by version tag | Works, cleaner |
| Risk of sliding back | Import gate needed | Cannot happen |
| Number of Mabuchii's own lines | Counted by module | Clear |

**My recommendation:** begin with modules inside this repo. Give a library its own repo when a second program really uses it. By that test `mdweb` goes first, and `tuikit` with the gallery next. The other libraries would have one user, and a separate repo would then be only cost.

---

## 7. The way there

Each phase can be released alone. The numbers are Mabuchii's Go after the phase, from the budget; all are estimates.

| Phase | Work | Mabuchii after | Unlocks |
|---|---|--:|---|
| 0 | Safety net and size gate | 268,600 | Every later step |
| 1 | Take out what is not Mabuchii | 225,100 | Less to read and build |
| 2 | Literals to data | 216,100 | One loader for all instances |
| 3 | **Page engine, three pilot pages** | about 217,000 | The decision to go on |
| 4 | Convert the other pages | about 176,000 | `pagekit` |
| 5 | Actions as data, split `App` | about 168,000 | `records`, `tuikit` |
| 6 | Form the subsystems, then move them out | 60,700 | The target |

<!-- loc-chart:start -->
> **Graphs (2 views):** [Chart 7 · Migration Phase Burndown (Phases 0–6)](#chart-7-migration-phase-burndown-phases-0-6) — *Migration Waterfall (Per-Phase Cuts & Pilot) · Step-Down Burndown Curve*
<!-- loc-chart:end -->


### Phase 0: safety net

- **Record screens.** For each page: fixed data, four sizes, and a fixed list of keys. Save the cells and the effects.
- **Record actions.** For each action ID: arguments, resulting records, message.
- **Add a size gate.** Give each package a ceiling that may only fall, as `access_debt.json` does. A feature that needs more must raise it in the open.
- **Gate:** the recordings are the same on two runs.
- **Way back:** nothing to undo.

### Phase 1: take out what is not Mabuchii

- Delete the 1,769 unreachable lines, after a look at each. Some are recent and may be waiting for use.
- `mdweb` becomes a module. Merge the 140 different lines. Matomeru and Mabuchii both use it.
- `proto` becomes a module. The Prototypes page keeps its keys and tabs, through the same `proto.Set` values.
- **Gate:** the tests of the Prototypes page and `mdweb` pass unchanged.
- **Way back:** restore the import path.
- **Catch:** the gallery needs `render`, `vt`, `keymap` and `textedit`. As a module in the same repo this works at once. A repo of its own must wait for `tuikit`.

### Phase 2: literals to data

- Move nouns, settings, modes, themes, actions and keys to JSON. A small program writes the files from the running values.
- **Gate:** the loaded values are equal to the Go values, field by field. Then delete the Go.
- **Way back:** one commit for each noun family.

### Phase 3: page engine and pilot

- Add to `view`: page shape, named sources, `split`, `tabs`, `outline`, keys and formats.
- Convert **Schedules** (simple), **Nouns** (list and detail) and **Checklists** (outline with editing).
- Those three have 5,813 lines today and 1,300 plus shared parts in the budget.
- **Gate:** same screens and same effects as recorded, and the frame budget test passes.
- **Stop rule:** if the three pages do not lose at least half of their lines, stop. Correct the budget before you convert more. The Show page is the warning: its conversion added 1,343 lines.
- **Way back:** a setting picks the Go page or the view until the page is accepted. Then the Go page is deleted in the same release.

### Phase 4: the other pages

- **First:** What's new, Prompts, By pane, Activity, Runs, Topics.
- **Then:** Feed, Queues, Focus, Result, Decisions, Today.
- **Last:** Tasks. It has 11,564 lines and keeps about 4,500.
- **Old layouts:** `questions_before` and `pipelines_before` become views. Their settings stay and pick a view.
- **Stay code:** Agents, Files, Branches, Replay. They use the shared parts.
- **Gate:** every page conversion must reduce the total.

### Phase 5: actions and `App`

- Add `runsIn`. Turn pure writes and reads into composed actions and queries.
- Split `App` along its clusters: copy mode, tabs, dialogs, panes, dots.
- **Gate:** recorded actions are the same. The numbers in `access_debt.json` fall to zero.
- **Way back:** one action family for each commit.

### Phase 6: subsystems, then modules

- **Order:** `tuikit`, `sysmon`, `gitkit`, `agentkit`, `records`, `pagekit`, `flow`.
- For each: import gate inside the repo, then one release, then the module.
- **Gate:** the library's tests run without Mabuchii. Its imports contain no `bright/internal`.
- **Way back:** a module is still a folder in this repo.

### Risks

| Risk | Sign | Answer |
|---|---|---|
| Features grow faster than the work shrinks | The size gate is raised often | Finish Phases 0 to 3 before new pages |
| The view language grows without end | A view needs `if` inside `if` | Add a named source in Go |
| Data mistakes show up late | A view fails when it is opened | Check all views in the build |
| Many agents change the same pages | Clashes in the queue | One lane per page, `App` in one lane only |
| Slower drawing | Frame budget test | Bind on change, not on each frame |
| Lost small behaviour | A recorded screen differs | Treat each difference as a fault until the owner accepts it |

---

## 8. Before and after

| Dimension | Before | After | |
|---|---|---|---|
| Mabuchii, Go lines | 268,564 | about 60,700 | DIFF |
| Whole system, Go lines | 268,564 | about 213,000 | DIFF |
| Built-in data in JSON | 6,715 lines | about 18,000 lines | DIFF |
| What the user can do | All functions | All functions | SAME |
| Look and keys | Now | Recorded and compared | SAME |
| New simple page | A package and about ten edits in `app` | One view and one page record | DIFF |
| New "set a value" action | Spec, handler, sometimes a UI case | One record | DIFF |
| Largest struct | `App`, 887 methods | No struct over about 100 methods | DIFF |
| Places that start `git` | 9 | 1 | DIFF |
| Test lines | 102,865 | Fewer page tests, more engine and recorded tests | DIFF |
| Releases | One program | One program and tagged modules | DIFF |

<!-- loc-chart:start -->
> **Graphs (2 views):** [Chart 8 · Before vs. After Architecture Footprint](#chart-8-before-vs-after-architecture-footprint) — *Code & Data Footprint (Before vs. After) · Structural Metrics (App Methods & Git Runners)*
<!-- loc-chart:end -->


| For | Against |
|---|---|
| An agent can read all of Mabuchii | More places to look: views, modules, Mabuchii |
| A fix in a list helps every page | A fault in the engine hits every page |
| Pages and actions can be changed while Mabuchii runs | No compiler check for data |
| `mdweb` is maintained once, not twice | Versions between modules need care |
| Old layouts cost JSON, not Go | About 4,000 lines of new engine first |

### What I would do first

1. **Phase 0**, above all the size gate. Without it the last day's growth cancels any saving.
2. **`mdweb` and `proto` out.** Low risk, 41,655 lines.
3. **The three pilot pages.** They tell you if 60,000 is real.

### Decisions for you

- **Does code in libraries count?** I read the target as Mabuchii's own code. If you mean the whole system, 60,000 is not reachable with all functions kept.
- **May features pause during Phases 0 to 3?** I recommend it for new pages only.
- **Is 60,000 fine as the goal, in place of 40,000?** For 40,000, features such as Replay, Sandbox or Branches would have to become extension programs.

---

## How this was measured

- **Size:** `git ls-files '*.go'` without `_test.go`, counted per folder. The total matches the 268,564 of the task.
- **Copies:** token windows of 40, 60 and 100 tokens with names and values made equal, with the first copy kept. At 40 tokens: 40,457 lines, or 33,566 without `proto`. This also counts code that only has the same shape, so it is an upper limit.
- **Unreachable code:** the Go team's `deadcode` tool, from `cmd/bright`. Tests do not count as use.
- **Growth and commits:** `git archive` of eight tags, and `git log --numstat` without merges.
- **Research:** four read-only agents covered pages, `app`, actions and data, and the outer packages. I checked their main claims again, and dropped or corrected those that did not hold. Two examples are in "Do not merge".
- **Not checked:** I ran no tests and built no pilot. The view for Schedules is written but not run. I did not compare the API of `o-git` with `gitkit`. The counts of "own version" per page (cause 2, the second table) come from function names and may be off by a few.

<!-- loc-charts-appendix:start -->
---

## Appendix · Charts & Visual Analysis

All charts below are generated directly from the exact figures in the tables above (with exact `git` commit timestamps for wall-clock growth curves). Every multi-view section shows the primary chart inline plus switchable alternate views.

- [Chart 1 · LOC Budget by Layer](#chart-1-loc-budget-by-layer) (3 views)
- [Chart 2 · Scenario Sensitivity Analysis](#chart-2-scenario-sensitivity-analysis) (1 view)
- [Chart 3 · Codebase Growth Over Time](#chart-3-codebase-growth-over-time) (4 views)
- [Chart 4 · Duplicated UI Concerns Across Pages](#chart-4-duplicated-ui-concerns-across-pages) (1 view)
- [Chart 5 · Subpackage Extraction Overhead (+4,701 LOC)](#chart-5-subpackage-extraction-overhead-4-701-loc) (1 view)
- [Chart 6 · Candidate Reusable Libraries](#chart-6-candidate-reusable-libraries) (1 view)
- [Chart 7 · Migration Phase Burndown (Phases 0–6)](#chart-7-migration-phase-burndown-phases-0-6) (2 views)
- [Chart 8 · Before vs. After Architecture Footprint](#chart-8-before-vs-after-architecture-footprint) (2 views)

### Chart 1 · LOC Budget by Layer

*Source table:* [Budget by layer](#budget-by-layer)

![Opus 5.6 LOC Budget by Layer](charts/opus/t1-budget-stacked.svg)

<details><summary>Switch graph view: Stays in Mabuchii vs. To a Library</summary>

![Opus 5.6 Stays vs Library](charts/opus/t1-stays-vs-library.svg)

</details>

<details><summary>Switch graph view: True Reduction (Shared Engine + Go to Data)</summary>

![Opus 5.6 True Reduction](charts/opus/t1-real-cuts.svg)

</details>

### Chart 2 · Scenario Sensitivity Analysis

*Source table:* [Budget by layer](#budget-by-layer)

![Opus 5.6 Scenario Sensitivity](charts/opus/t2-cases.svg)

### Chart 3 · Codebase Growth Over Time

*Source table:* [The growth](#the-growth)

![Opus 5.6 Wall-Clock Growth](charts/opus/t3-growth-wallclock.svg)

<details><summary>Switch graph view: Growth Velocity (LOC Added per Hour)</summary>

![Opus 5.6 Growth Velocity](charts/opus/t3-growth-velocity.svg)

</details>

<details><summary>Switch graph view: Semi-Log Scale (Exponentiality Check)</summary>

![Opus 5.6 Semi-Log Growth](charts/opus/t3-growth-semilog.svg)

</details>

<details><summary>Switch graph view: Evenly-Spaced Sampled Versions</summary>

![Opus 5.6 Growth Curve](charts/opus/t3-growth-curve.svg)

</details>

### Chart 4 · Duplicated UI Concerns Across Pages

*Source table:* [Cause 2: each page is its own program](#cause-2-each-page-is-its-own-program)

![Opus 5.6 Duplicated Page Concerns](charts/opus/t4-duplicated-concerns.svg)

### Chart 5 · Subpackage Extraction Overhead (+4,701 LOC)

*Source table:* [Cause 4: moving a page into its own package made it bigger](#cause-4-moving-a-page-into-its-own-package-made-it-bigger)

![Opus 5.6 Subpackage Extraction Overhead](charts/opus/t5-move-overhead.svg)

### Chart 6 · Candidate Reusable Libraries

*Source table:* [Candidates](#candidates)

![Opus 5.6 Library Candidates](charts/opus/t13-library-candidates.svg)

### Chart 7 · Migration Phase Burndown (Phases 0–6)

*Source table:* [7. The way there](#7-the-way-there)

![Opus 5.6 Migration Waterfall](charts/opus/t15-migration-waterfall.svg)

<details><summary>Switch graph view: Step-Down Burndown Curve</summary>

![Opus 5.6 Phase Burndown](charts/opus/t15-migration-burndown.svg)

</details>

### Chart 8 · Before vs. After Architecture Footprint

*Source table:* [8. Before and after](#8-before-and-after)

![Opus 5.6 Before vs After Footprint](charts/opus/t17-before-after.svg)

<details><summary>Switch graph view: Structural Metrics (App Methods & Git Runners)</summary>

![Opus 5.6 Structural Metrics](charts/opus/t17-structural-metrics.svg)

</details>

<!-- loc-charts-appendix:end -->

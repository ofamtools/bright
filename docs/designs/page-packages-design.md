# Bright UI design: one package per page

**Status:** step 1 is built: `internal/page`, `internal/page/list` and `internal/page/questions`. Step 2 is complete for all pages: Today, Schedules, Focus, Custom, Diff, Data, Config, Pipelines, Agents, Feed (with `internal/page/composer`), Show, Tasks, and the Today, Tasks, summary and expanded card modals have moved, and a page can be shown as a modal. About/upgrade, copy mode and terminal viewports are encapsulated in private structs on `App`. Step 3 has moved the shared dialogs into `internal/page/confirm`, `internal/page/input`, `internal/page/picker` and `internal/page/form` on the modal dialog stack (`dialogStack`). Only Prototypes stays in `internal/app`.

**In short:** data flows one way, and each page owns its own state. A page never touches the store, the screen loop or another page. The Go compiler enforces that, because each page is its own package.

## Why

All of the UI is one Go package, `internal/app`. Go only hides private fields from *other* packages, so any code in there can use any field.

| Measure | Before step 1 |
|---|---|
| Outside uses of private state | 2,656 |
| Of those, in `uiState` | 2,004 |
| `uiState` fields | 126 |
| Fields used in 1–3 files | 81 |
| Fields used in 4–6 files | 36 |
| Fields used in 7+ files | 9 |

The first two rows come from the encapsulation gate. The rest come from a text count of `a.ui.*` in non-test files, so treat them as close estimates.

Most fields already belong to one page or dialog. They just live in a shared struct.

## Data flow

```text
store ──▶ Snapshot ──▶ Page ──▶ Effects ──▶ Shell ──▶ store
           read       private    plain      carries
           only       state      data       them out
```

## The four pieces

| Piece | Its data | Replaces |
|---|---|---|
| **Snapshot** | Read-only records | `dataCache` |
| **Page** | Its own private state | Most of `uiState` |
| **Effect** | A request, as plain data | Direct `App` calls |
| **Shell** | Page, modal stack, mode | The rest of `App` |

## The page interface

```go
type Page interface {
    Facts(s Snapshot) Facts             // what is true now
    Do(in Intent, s Snapshot) []Effect  // change my state, ask for work
    Draw(c Canvas, s Snapshot)          // paint, change nothing
}
```

- **Only `Do` changes state.** `Facts` and `Draw` just read.
- **`Snapshot` has read methods only.** Pages can't edit the shared data.
- **The shell knows pages only through this interface.**

### Intents: keys stay data

1. A key arrives at the shell.
2. The shell matches it against the page's own keys, then the bindings.
3. The page gets an intent, such as `Command{"submit"}` or `Select{3}`.

Pages never see raw keys. Typed text arrives as `Type{rune}`.

A page's own keys are a small table with the same `when` guards as the bindings, over the page's `Facts.Extra`. They aren't catalog bindings yet, because every binding row also shows in the help and the bottom bar.

### Effects: requests as data

| Effect | Asks the shell to |
|---|---|
| `Run{action, args}` | Run a catalog action |
| `Mode{insert}` | Switch between insert and normal |
| `Status{text, isErr}` | Show a status message |
| `Open{ref, missing}` | Go to a record, creating it first if needed |
| `GoTo{page}` | Go to a page |
| `Form{record}` | Open a record for editing |
| `Pick{choices, action, …}` | Open a picker, then run an action |
| `Ask{action, args}` | Open the form of a catalog action |
| `Close{}` | Close the modal |
| `Undo{ref, seq, field, all}` | Undo one field, or all of a change set; answers `Undone` |
| `Reapply{change, values, focus}` | Open the edit form with old values |
| `Back{else}` | Go back in the history |
| `UseProfile{id}` | Run new prompts with a model profile |
| `Result{value}` | Deliver a dialog's plain-data answer to the shell |

An effect is added when the first page needs it.

### Search boxes

Most pages share the shell's `/` text and read it with `Snapshot.Search()`. A page that keeps its own holds a `searchbox.Box` and puts it in `Facts.Search`. The shell then draws that box, and sends each edit back as a `Search` intent. Data and Config do this.

### Modals are pages too

A modal is a `page.Page` too, registered in `newPageHost` under its overlay kind. `ui.overlay` still says which overlay is open.

- **Opening:** `openModal(kind, page.Show{Record})` sends the record to start on, or none. Use it to reset the cursor or scroll position.
- **Keys:** the open modal gets every key. A key that isn't in its table does nothing.
- **Drawing:** the shell picks the box, sends `Settle` with its size, and passes it as `Canvas.Area`. The page draws the border.
- **Opening from a page:** the page returns `OpenModal{Kind, Record}`.
- **Closing:** the page returns `Close{}`, before any effect that shows something else. It can also do that on `Settle`, when its record is gone; the shell then skips `Draw`.
- **Linked dots:** the shell owns the dot focus. The page reads `Dots` and `FocusedDot`, and returns `StepDots` or `OpenDot`.
- **Sharing state:** a page and its modal can share a private value. In `today`, `Specs()` returns both.

Dialogs (`confirm`, `input`, `picker`, `form`, `form.Dropdown`) run on `dialogStack` in `internal/app/dialogs.go`, supporting typed text, insert mode, Vim motions and nesting while keeping all callbacks in the shell.

## Shared parts

Each is a small value with its own private state. Pages hold them as fields.

| Part | Owns | Replaces |
|---|---|---|
| `List` | Cursor, scroll, limits | `taskIdx`, `pipeIdx`, `qItemIdx`, … |
| `searchbox.Box` | A page's own `/` text | `dataSearchBuf`, `cfgSearchBuf` |
| `Input` | Text, cursor, vim motions | Separate edit buffers |
| `Picker` | Filter, items, drill-down | `pickerDialog` |
| `Form` | Fields, focus, drafts | `recordForm` |
| `composer.Box` | Prompt text, target, task, profile, history, drafts | `composer*` fields in `uiState` |
| `reply.Box` | Thread being answered, drafts, slide. The app holds one | The reply modal |

### Insets

The shell can show something inside a page's list, right below one record's row: today the reply box. The page gets it as `Canvas.Inset` and doesn't know what it is.

- **Drawing:** below its cursor's row, the page calls `Inset.Draw(ref, rect)` and moves down by the lines it returns. For any other record that is 0.
- **Scrolling:** in `Draw`, fit a copy of the `List` to the space without `Inset.Height`. The page's own scroll position stays, so the list goes back afterwards.
- **Selecting:** set `Facts.Insets`, and handle `Show` by moving the cursor to that record if it is listed. The shell sends it when a refresh moved the record.
- **Other pages:** without `Facts.Insets`, the shell shows the box below the page.

## Worked example: Questions

**Today:** nine `q*` fields sit in `uiState`. `app.go` and `motions.go` use them as well as the page's own file. The shared motion code has a special case that resets the question when the group changes.

**After:**

```go
package questions

type Page struct {
    groups, items list.List
    filter        Filter
    drafts        map[string]string
    editor        textinput.Input
}
```

What happens when you submit a group:

1. The page's key table turns `S` into `Command{"submit"}`.
2. `Do` collects the drafts and returns `Run{"question.answer_batch", args}`.
3. The shell runs the action.
4. The shell sends back `Finished{action, err}`.
5. With no error, the page clears the drafts it sent. With an error, it keeps them.

Moving to another group resets the item inside `Do`. No other package can reach `drafts`.

## Hard parts

- **Results:** a page can't check for success right after asking. That is why `Finished` exists.
- **Live terminals:** Agents and Feed show real panes. A page asks for one with `Canvas.Terminal`: a pane, a rectangle and whether it has the focus. The shell decides which view sets the pane's size and which one is attached, and keeps the scrollback and copy mode. `Facts.Pane` tells it which terminal is selected.
- **Drawing that changes state:** nine draw functions do this today, for example to correct a scroll position. That moves into `Do`. The shell sends `Settle{w, h}` before each draw, because the data can change as well as the size.
- **Fields used in 4–6 files:** 36 fields need a decision one by one: a page, a shared part or the shell.
- **`uiState` can't get methods yet.** A locked contract test allows no outside access to a type with methods, so the shell's own reads stay in `App` until that state is split out.
- **Tests:** tests that read `a.ui` directly are rewritten as each page moves.

## Pages as data (`ViewNode`)

The family rules want pages described as data, not drawn by code. This move doesn't get there by itself.

I'd keep `Draw` as code during the move, then convert one page at a time. Changing the structure and the renderer together makes a regression hard to trace.

## Pages held in place by locked tests

A page can't move while a locked contract test reads or sets its private fields. Checked with the type checker on 2026-12-23, against the lists in `docs/locked-files-*.json`:

| Page | Locked tests use | Can move |
|---|---|---|
| Today, Schedules, Focus | nothing | Moved |
| Custom, Diff | nothing | Moved |
| Prototypes | nothing | Stays: already encapsulated, needs raw keys and a tick |
| Data, Config | nothing, since the owner allowed new lookups in `pickers_forms_test.go` | Moved |
| Pipelines | `pipeIdx`, `pipeRunIdx`, `cache.pipelines` | Moved, with a copy left behind |
| Feed | nothing, since the owner allowed new lookups in `dots_ui_contract_test.go` | Moved |
| Tasks | nothing, since the owner allowed new lookups in `tasks_hub_contract_test.go` and `dots_ui_contract_test.go` | Moved |
| Agents | nothing, since the owner allowed new lookups. `App.visibleWorkspacePanes` and `muxLayout` stay in the shell | Moved |
| Show | nothing, since the owner allowed new lookups in `dots_ui_contract_test.go` and `tasks_hub_contract_test.go` | Moved |
| Input, Picker, Form | `encapsulation_contract_test.go` checks `recordForm`, `formDropdown`, `formDraft` declarations | Moved (`internal/page/{input,picker,form}`), leaving 3 empty struct stubs |

The dialogs leave three empty struct stubs (`recordForm` and `formDropdown` in `internal/app/form.go`, `formDraft` in `internal/app/forms.go`) with zero uses and zero access debt so the locked `internal/archtest/encapsulation_contract_test.go` still finds their declarations. Delete them once that contract test updates.

Pipelines leaves two things in `internal/app` for `pipelines_manifest_contract_test.go`, which is locked:

- **A copy of two cursors:** the test reads `ui.pipeIdx` and `ui.pipeRunIdx`. `copyPipelineCursor` writes them, and nothing else reads them. Delete all three once the test may ask the page instead.
- **`pages_pipe_data_cfg.go`:** the test wants `formatSelectedRunHeader` in that file. It now holds what the shell reads for the page, and the page gets the header from `Snapshot.Run`.

The form, the picker and the input dialog have moved now that state lookups in `pickers_forms_test.go` and `dropdown_boundary_test.go` may change.

Changing a locked test is the owner's decision.

## How to move a page

1. Make `internal/page/<name>` with a private `Page` struct, `Spec()` and the page's key table. Set `KeysFirst` if its keys must win over counts, chords and esc. Copy the shape of `questions`.
2. Give each cursor and scroll position a `list.List`. Fit them in `Do(Settle)`, never in `Draw`.
3. Read data with `Snapshot.Records(kind)`. If the noun is missing, add one `case` in `cachedRecords` (`internal/app/page_host.go`). For one record, use `Record(ref)`; for the latest few of any noun, `Latest(kind, limit)`. Add a new `Snapshot` method only for something else. For the nouns themselves or a search of the store, use `Schemas()` and `Find(kind, search)`.
4. Turn each call into `App` into an `Effect`. Add the effect to `effect.go` and its one case to `App.do`.
5. Register the page in `newPageHost`. Delete its cases in `app.go`, `motions.go` and `state.go`, its `uiState` fields and its old file.
6. Set `Cursor.InHistory` if going back or forward should restore the cursor. The shell then does it with `Select`.
7. Send outside uses through an intent, with `openHostedPage`.
8. Test with plain data: a snapshot and intents in, effects out.
9. Compare frames with the old code, register the struct in `stateful_structs.go`, and lower `access_debt.json`.

## Order of work

| Step | What | Can run in parallel |
|---|---|---|
| 1 | Interface, shell, `Snapshot`, `List`, Questions | No |
| 2 | The pages no locked test holds, one agent each | Mostly |
| 2b | The held pages, once their locked tests can change | Mostly |
| 3 | Dialogs into the modal stack | Mostly |
| 4 | Delete `access_debt.json` | No |

- **Step 1 runs alone.** It changes `app.go` and `state.go`, so other UI work should pause until it lands.
- **Old pages keep working** beside Questions until they move.
- **The gate tracks progress.** Each move lowers the numbers in `access_debt.json`.

## What you gain, what it costs

| Gain | Cost |
|---|---|
| Compiler enforces boundaries | A large move across the UI |
| New page: one package, one registration | Page tests rewritten |
| Pages tested with plain data | UI work pauses for step 1 |
| Agents work without colliding | `ViewNode` still to come |

## Decisions made

1. **Shape:** `Facts` / `Do` / `Draw`.
2. **`ViewNode`:** after the move, one page at a time.
3. **First page:** Questions.

## Related

- Gate fix: branch `fix/encapsulation-gate`, https://github.com/ofamtools/bright/tree/fix/encapsulation-gate
- Existing component contract: [internal/proto/component.go](https://github.com/ofamtools/bright/blob/main/internal/proto/component.go)
- Questions page before the move: [internal/app/pages_questions.go](https://github.com/ofamtools/bright/blob/9154068/internal/app/pages_questions.go)
- Current state struct: [internal/app/state.go](https://github.com/ofamtools/bright/blob/main/internal/app/state.go)

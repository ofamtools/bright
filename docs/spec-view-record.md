# The view record

A `view` is a record that says which value goes in which spot. One renderer
(`internal/view`) draws every view. Built-in views and yours are the same kind of record:
edit, copy or swap any of them without changing code.

Step 1 and Step 2 are built: the record, the renderer, the record page (`g o`),
record dot strips (`dots`), and Tasks row lane squares (`lanes`).
Design: `docs/designs/view-record-design.html`.

## The record

| Property | What it says |
|---|---|
| `title` | Its name in pickers. |
| `noun` | The noun it was made for. It sorts pickers; it is never a limit. Any view draws any record. |
| `shape` | Where it is meant to go: `show` (a record page), `dots` (which linked records become dots), `lanes` (lane squares under a row), `part` (a piece for `use`), `card` (a closed card of Tasks > Turns), `open` (the same record in an open card), `feed`, `line`, `answer` and `title` (see Where a turn is shown), or your own word. |
| `template` | For the shape `show`: `stack` (one column, the default) or `nav` (its sections in a list on the left, the content beside it, as on the Prototypes page). |
| `layout` | One node. Everything else is nodes inside it. |
| `builtin`, `seeded`, `nounDefault` | Set on built-ins. A built-in you have not edited is refreshed when Mabuchii changes it; one you have edited is never overwritten. |

Which view draws a record: the place's own `use`, then `noun.views[shape]`, then
`record.<shape>` if that view exists (e.g. `record.dots` for `dots`), or `record.show`.
Set a noun's view with `mabu view use --kind task --view record.show` (add `--shape dots`
or `--shape lanes` for other shapes; MCP `view.use`), or `g V` on a record page. Choosing
`record.show` is the way back to the plain page.

Built-ins: `record.show` (= `record.hero` + `record.details`), `record.nav` (the same with the template `nav`), `task.show`, `record.dots`,
`task.dots`, `task.lanes`, `repo.show`, `worktree.show`, `turn.card`, `turn.open`, `turn.feed`, `turn.line`, `turn.answer`, `turn.title`, `turn.show`, and `view.show` (the page of a view).

## Change one slot

A node is a slot. You change one without writing the layout again:

```bash
mabu view list                                   # every view, where it is used, changed or not
mabu view open --kind turn --shape card          # the view of a noun; g E opens the one in front of you
mabu view slots repo.show                        # its slots, and what they show
mabu view slots repo.show --slot title           # one slot, and all it could show
mabu view set repo.show title=path               # a property
mabu view set repo.show --slot title --value "title|path"
mabu view set repo.show --slot path --text "{path} on {defaultBranch}" --when defaultBranch
mabu view set repo.show --slot path --parts '[{"value":"path"},{"value":"remote"}]'
mabu view add_slot repo.show --after path --value remote --style "color=muted"
mabu view move_slot repo.show --slot turn --before title
mabu view remove_slot repo.show --slot release
mabu view reset repo.show --slot title           # or the whole view
mabu view edit repo.show                         # in $VISUAL or $EDITOR
mabu view export repo.show > v.json; mabu view apply --file v.json
```

`g E` works on a record page, a turn in Tasks, Feed and Activity, a report about a turn in Focus and
Activity, and the lane squares of a task. In the modals of Feed and Focus the key is `E`. A page
says which view it draws with in `page.Facts.View`.

MCP has the same actions (`view.set` and so on). On screen, enter on a slot of a view's record
page opens the same choices, `/` leaves only the rows that match, and TRY IT ON shows a real record with the view.

**Address.** The name of the slot, when only one has it. Else with the name of a slot around it:
`worktrees.branch`. Without a name it is its place: `worktrees.1`, or `2.3` for the third part of
the second part. The outermost node is `layout`. Slots of a view that is drawn with `use` are
listed with that view's ID and are changed there.

**What goes.** A slot that gets a value, a text, parts or a view loses what it said before. Its
name, `when` and style stay (a used view has no style). A section keeps its rows when its title changes.

**The check.** Every write of a view is checked, also `record.set` and the form. Unknown keys,
components, properties, views, sources, colours and actions are refused with what is possible,
and so are a text with an open `{`, a `when` that cannot be read, and views that use each other
in a circle. A property that no noun declares, but records have, is allowed with a note. A view
that is already wrong stays, and can be changed as long as it gets no new problem. Undo is not checked.

**At the same time.** An export has a `mark`. When the view changed since, `view.apply` and
`view.edit` overwrite nothing and say so.

## A node

Every key is optional.

| Key | What it says |
|---|---|
| `show` | Holders: `line`, `stack`, `section` (rows under a title and a rule). Values: `text`, `badge`, `glyph`, `count`, `spots`, `markdown`, `rule`, `dots`, `file` (one changed file, as every list of files draws it; for the items of `dirty`). |
| `value` | A property: `"status"`. Dots follow references: `"projectId.title"`. A list is the first that is not empty. `id` and `kind` work too. |
| `text` | A literal text. `{path}` is filled in, and `{a\|b}` is the first that is not empty: `"{icon\|@icon} {kind}"`. A `'quoted'` path is itself. |
| `each` | Repeat the node. A query in the store's own form, with `$id` and `$prop` of the record being drawn: `{"kind":"question","filters":{"taskId":"$id","status":"open"}}`. `sortBy` compares numbers as numbers and `createdAt`/`updatedAt` as times; records without the value (empty or 0) come last, and ties go by creation time, then ID. Or what the record already has: `{"of":"properties"}`, `linked` (grouped by noun), `nearby` (two hops), `history`, `tags`, `projects`, `links` (dot-ordered links), `lanes` (lane trees and runs in fixed `LaneForest` order, grouped by root), `slots` (of a view record), `samples` (the newest records of a view's noun), `dirty` (the files of its worktrees that are in no commit, grouped by worktree), `subagents` (the subagents of a pane, or of its newest turn, most urgent first; see `pane.subagents`), `release` (in which release its work went out, or why it is not out yet: the answer, the tries before, and its branches; enter goes to the release). |
| `parts` | The nodes inside, in order. On `spots`, `parts` select each square's glyph and colour per item with `when`. |
| `use` | Draw another view here: `{"use":"record.details"}`. A view that uses itself is an error. |
| `when` | Show it only if this holds. The key bindings' grammar (`a && !b && c==x && d!=y`); names are the record's properties, `@names`, `focused`, and the app's facts. `{path}` is filled in first (including on the left of `==`/`!=`, e.g. `{@live\|kind}!=pane`). With `each`, it is asked of every item. |
| `style` | `color` (a palette name, `noun`, `status` = the colour of what the spot says, `spot` = that colour as the squares of a `spots` have it, or a `{path}`), `width` (a column; negative = all but that many), `max` (the most a value without a column takes), `align` (`right`), `lines` (the most lines of a `markdown`), `tight` (a `markdown` without blank lines, whose cut ends the last line with `…`), `gap` (between a line's parts or a `spots`'s groups), `bold`, `dim`, `italic`, `upper`. The focus colour cannot be named: it belongs to focus. |
| `on` | Key to action, for this spot: `{"enter":"task.cycle_status"}` or `{"enter":{"action":"record.show","args":{"id":"$id"}}}`. Only `enter` so far. Without it, enter opens the spot's change set, the record it leads to, or the form of its record. |
| `name` | What to call the spot. Error messages use it. |

`@names` are what a record or an `each` item offers besides its properties:

- any record: `@answer` (the last part of its `response`: of an answer in several parts, the outcome), `@label` (its name in lists), `@icon` and `@color` (its noun's), `@linked` and `@nearby` (counts), `@dirty` (how many files of its worktrees are in no commit, or nothing), `@release` (the release that its work went out in, or how that goes on, in a few words; nothing when no branch was handed in for it)
- `properties`: `@name`, `@text`, `@link`
- `linked`: `@edge`; in the section title `@plural`, `@icon`, `@color`
- `links`: `@edge`, `@live` (`"true"` for a pane alive in the mux), `@owner` (the owning record's ID), `@dotbar` (`"true"` when the linked record's noun says in `showInDotBar` that it is a dot: `always`, `live` or `never`)
- `subagents`: `@state` (`needs_input`, `failed`, `running`, `background`, `unknown`, `done`), `@name`, `@since`, `@source`, `@below`; `style.fill` on a spot fills its cell with its colour
- `lanes`: `@own` (`"true"` when the lane belongs to the record), `@root` (root lane or run ID), `@depth` (`"0"`, `"1"`, …)
- `nearby`: `@via` · `history`: `@seq`, `@time`, `@event`, `@fields`, `@undone` · `tags`: `@name`, `@color`
- `slots`: `@slot` (its address), `@row` (indented), `@show`, `@now`, `@when`, `@style`, `@says` (for a real record), `@view`, `@used`
- `samples`: `@view`
- `dirty`: `@path`, `@source` (the list the file is in, as the action `ui.files.diff` takes it); in the section title `@total`, `@lines`, `@branch`, `@leftOut`
- `release`: `@main` (`"true"` for the answer itself), `@sign`, `@tone` (a colour), `@name`, `@says`, `@when`; in the section title `@title`
- a section title or a `count`: `@count`
- a turn whose text could not be read from the agent's file: `@note` says why, and that the answer is the text Mabuchii had saved (and when that is cut short). The views that show a whole turn put it after the answer; the views of one line leave it out
- a turn with a summary: `@summary` is the summary without the question that Mabuchii put in front
- a turn with several replies: its `response` is the last reply, the answer (`domain.LastReply`). `@earlier` says how many replies came before and the key that opens them in place (`Z`, the action `turn.toggle_replies`). The setting `turns.all_replies` shows all replies joined, as before
- the closed card of a thread with several turns: `@thread` is what happened in the last ones, a line each, and `@turns` how many there are. The setting `ui.thread_card_summary` turns both off
- what the place offers: a card of a turn offers `@tail`, the last lines on the screen of its pane, for the newest turn of that pane

## How a page is laid out

The root is a `stack`. Rows before the first `section` are the head, which stays put.
Every row in a section is a spot: the cursor stops there, it carries its record and
property, and the sections scroll under the head. A section with no rows is left out. A
section with `each` makes one section per group (`linked` gives one per noun).

A layout that cannot be drawn (unknown component, bad JSON, a missing `use`) never leaves
the page blank: `record.show` is drawn, under a line that names the node that is wrong.

## Where a turn is shown

What a place says of a turn is a view record. Only the page of a turn (`turn.show`) shows the
summary: whole, with the question first. A card shows the prompt itself, so take `@summary` there:
the summary without the question.

| View | Shape | Where |
|---|---|---|
| `turn.card` | `card` | a closed card in Tasks > Turns |
| `turn.open` | `open` | each turn of an open card; the modal from Focus; the first view of Feed's modal; the detail in Activity |
| `turn.feed` | `feed` | a card in Feed (the slot `prompt` is drawn bold, the others as the answer) |
| `turn.line` | `line` | the line of a turn in Activity |
| `turn.answer` | `answer` | Agents, noise free: a turn that has no answer of its own |
| `turn.title` | `title` | the row of a report in Focus and in Activity: the newest turn the report is about |

By default they show the prompt, then the agent's answer, then the pane's last lines
(`@tail`), then "no answer yet". To show another text, change the record, for example the
summary in place of the answer on the cards of Tasks:

```bash
mabu view slots turn.card                         # its slots, and what they show
mabu view set turn.card --slot answer --text '{@summary|@answer|@tail}'
mabu view reset turn.card                         # back to the built-in
```

The place follows at once: no build, no restart. A Markdown table in a text is drawn as
columns, without pipes.

## An example to copy

A page for questions: the question and its answer, then everything else.

```bash
mabu record create --kind view --id question.show --props '{
  "title": "Question page", "noun": "question", "shape": "show",
  "layout": { "show": "stack", "parts": [
    { "show": "line", "style": { "gap": 2 }, "parts": [
      { "show": "badge", "value": "status", "style": { "color": "status", "bold": true } },
      { "show": "text", "value": "title", "style": { "bold": true } },
      { "show": "badge", "value": "taskId.title", "style": { "color": "cyan" } }
    ]},
    { "show": "section", "text": "ANSWER", "when": "answer", "parts": [
      { "show": "markdown", "value": "answer" }
    ]},
    { "show": "section", "text": "ASKED IN THE SAME TASK ({@count})", "each": { "kind": "question", "filters": { "taskId": "$taskId" } }, "parts": [
      { "show": "line", "parts": [
        { "show": "glyph" },
        { "show": "text", "value": "status", "style": { "color": "status", "width": 10 } },
        { "show": "text", "value": "title", "style": { "width": -1 } }
      ]}
    ]},
    { "use": "record.details" }
  ]}
}'
mabu view use --kind question --view question.show
```

## In the code

| Call | Does |
|---|---|
| `view.Parse(rec)` | Record to View. An error names the bad node. |
| `View.Bind(rec, src, facts)` | Fills in values, queries and `when` from a `view.Source` (a `page.Snapshot` is one). |
| `view.For(src, rec, shape, use, facts)` | Chooses, binds, and falls back to `record.<shape>` (or `record.show`) with `Bound.Problem()`. |
| `view.ReadLayout(raw)` | A layout to change slot by slot: `Set`, `Add`, `Move`, `Remove`, `Restore`. |
| `view.Slots`, `view.Options` | The slots of a view, and what one could show. |
| `view.Check(rec, lib)` | What is wrong or odd in a layout. `store.GuardWrites` asks it before each write. |
| `view.Cache` | Parses each view at most once per store epoch so lists bind without re-parsing. |
| `Bound.Spots()` | The focusable spots in order, each with its record and property. |
| `Bound.Dots()` | The linked records kept by a `dots` view, in order. |
| `Bound.Draw(frame)` / `Bound.DrawInline(...)` | Draws. It has no Source: it reads no data. |
| `view.Shaped(src, rec, shape, fallback, facts)` | Binds a record with its noun's view for a shape of a place (`card`, `line`); `view.Tail` makes the facts that offer `@tail`. |
| `Bound.Lines(w)` | The view as lines, for a place that lays them out itself (a card that scrolls line by line). |

A page binds when the store epoch or live panes change, never per frame.

## Later steps

`split` and `tabs`; the task row and tree; keys other than enter in `on`.

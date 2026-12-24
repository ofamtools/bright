# The view record

A `view` is a record that says which value goes in which spot. One renderer
(`internal/view`) draws every view. Built-in views and yours are the same kind of record:
edit, copy or swap any of them without changing code.

Step 1 is built: the record, the renderer, and the whole record page (`g o`) drawn from it.
Design: `docs/designs/view-record-design.html`.

## The record

| Property | What it says |
|---|---|
| `title` | Its name in pickers. |
| `noun` | The noun it was made for. It sorts pickers; it is never a limit. Any view draws any record. |
| `shape` | Where it is meant to go: `show` (a record page), `part` (a piece for `use`), or your own word. |
| `layout` | One node. Everything else is nodes inside it. |
| `builtin`, `seeded`, `nounDefault` | Set on built-ins. A built-in you have not edited is refreshed when bright changes it; one you have edited is never overwritten. |

Which view draws a record: the place's own `use`, then `noun.views[shape]`, then
`record.show`, which works for every noun. Set a noun's view with
`bright view use --kind task --view record.show` (MCP `view.use`), or `g V` on a record
page. Choosing `record.show` is the way back to the plain page.

Built-in: `record.show` (= `record.hero` + `record.details`) and `task.show`.

## A node

Every key is optional.

| Key | What it says |
|---|---|
| `show` | Holders: `line`, `stack`, `section` (rows under a title and a rule). Values: `text`, `badge`, `glyph`, `count`, `spots`, `markdown`, `rule`, `dots`. |
| `value` | A property: `"status"`. Dots follow references: `"projectId.title"`. A list is the first that is not empty. `id` and `kind` work too. |
| `text` | A literal text. `{path}` is filled in, and `{a\|b}` is the first that is not empty: `"{icon\|@icon} {kind}"`. A `'quoted'` path is itself. |
| `each` | Repeat the node. A query in the store's own form, with `$id` and `$prop` of the record being drawn: `{"kind":"question","filters":{"taskId":"$id","status":"open"}}`. `sortBy` compares numbers as numbers and `createdAt`/`updatedAt` as times; records without the value (empty or 0) come last, and ties go by creation time, then ID. Or what the record already has: `{"of":"properties"}`, `linked` (grouped by noun), `nearby` (two hops), `history`, `tags`, `projects`. |
| `parts` | The nodes inside, in order. |
| `use` | Draw another view here: `{"use":"record.details"}`. A view that uses itself is an error. |
| `when` | Show it only if this holds. The key bindings' grammar (`a && !b && c==x && d!=y`); names are the record's properties, `@names`, `focused`, and the app's facts. `{path}` is filled in first. With `each`, it is asked of every item. |
| `style` | `color` (a palette name, `noun`, `status` = the colour of what the spot says, `spot` = that colour as the squares of a `spots` have it, or a `{path}`), `width` (a column; negative = all but that many), `max` (the most a value without a column takes), `align` (`right`), `lines`, `gap` (between a line's parts), `bold`, `dim`, `italic`, `upper`. The focus colour cannot be named: it belongs to focus. |
| `on` | Key to action, for this spot: `{"enter":"task.cycle_status"}` or `{"enter":{"action":"record.show","args":{"id":"$id"}}}`. Only `enter` so far. Without it, enter opens the spot's change set, the record it leads to, or the form of its record. |
| `name` | What to call the spot. Error messages use it. |

`@names` are what a record or an `each` item offers besides its properties:

- any record: `@label` (its name in lists), `@icon` and `@color` (its noun's), `@linked` and `@nearby` (counts)
- `properties`: `@name`, `@text`, `@link`
- `linked`: `@edge`; in the section title `@plural`, `@icon`, `@color`
- `nearby`: `@via` · `history`: `@seq`, `@time`, `@event`, `@fields`, `@undone` · `tags`: `@name`, `@color`
- a section title or a `count`: `@count`

## How a page is laid out

The root is a `stack`. Rows before the first `section` are the head, which stays put.
Every row in a section is a spot: the cursor stops there, it carries its record and
property, and the sections scroll under the head. A section with no rows is left out. A
section with `each` makes one section per group (`linked` gives one per noun).

A layout that cannot be drawn (unknown component, bad JSON, a missing `use`) never leaves
the page blank: `record.show` is drawn, under a line that names the node that is wrong.

## An example to copy

A page for questions: the question and its answer, then everything else.

```bash
bright record create --kind view --id question.show --props '{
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
bright view use --kind question --view question.show
```

## In the code

| Call | Does |
|---|---|
| `view.Parse(rec)` | Record to View. An error names the bad node. |
| `View.Bind(rec, src, facts)` | Fills in values, queries and `when` from a `view.Source` (a `page.Snapshot` is one). |
| `view.For(src, rec, shape, use, facts)` | Chooses, binds, and falls back to `record.show` with `Bound.Problem()`. |
| `Bound.Spots()` | The focusable spots in order, each with its record and property. |
| `Bound.Draw(frame)` | Draws. It has no Source: it reads no data. |

A page binds when the store epoch or its record changes, never per frame.

## Later steps

`split` and `tabs`; dots and lane spots as small views; the task row and tree; keys other
than enter in `on`.

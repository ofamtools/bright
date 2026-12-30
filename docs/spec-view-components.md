# Declarative View Components (`internal/page/declarative`)

Mabuchii's declarative page host (`internal/page/declarative`) expands reusable view
components into primitive `o-tui` `ViewPart` nodes before compiling any `view.json`.

## `heading` (alias: `header`)

Universal section heading component with built-in surrounding whitespace so every section
heading breathes consistently across pages.

### Universal default

By default — **without passing any spacing props** — `heading` renders:

- **1 blank row before** (`spaceBefore = 1`)
- **1 heading row**
- **1 blank row after** (`spaceAfter = 1`)
- Total default height: **`3` rows** (`declarative.DefaultHeadingHeight`).

Use `"tracks": ["auto", "*"]` in the enclosing `"rows"` container so the heading claims its
own exact height automatically.

#### Default usage (do not pass spacing props unless removing whitespace is required)

```json
{"use": "heading", "args": {"text": "TOPICS", "metaProp": "useCount", "padLeft": 2}}
```

Dynamic heading title from a bound prop:

```json
{"use": "heading", "args": {"prop": "sectionTitle", "metaProp": "docCount", "padLeft": 2}}
```

Custom heading row children (for example overlaying a scroll badge canvas or inline pills):

```json
{
  "use": "heading",
  "children": [
    {"use": "text", "args": {"prop": "talkHead"}},
    {"use": "canvas", "args": {"name": "talkScroll"}}
  ]
}
```

### Properties reference

| Prop | Type | Default | Description |
| --- | --- | --- | --- |
| `text` | string | `""` | Static heading text. |
| `prop` | string | `""` | Bound field name for dynamic heading text or `declarative.Words`. |
| `meta` | string | `""` | Static muted secondary text shown beside the heading. |
| `metaProp` | string | `""` | Bound field name for muted secondary text / count beside the heading. |
| `tone` | string | `"cyan"` | Semantic palette token for the primary heading text. |
| `weight` | string | `"bold"` | Font weight for the primary heading text. |
| `cut` | bool | `true` | Truncate heading text cleanly without wrapping. |
| `padLeft` | int | `0` | Left horizontal padding in cells. |
| `gap` | int | `3` | Horizontal gap in cells between the primary heading and `meta`/`metaProp`. |
| `hit` / `hitID` / `fill` | string | `""` | Forwarded to the heading row `box`. |
| `children` | `[]ViewPart` | `nil` | Replaces the default `text`/`line` inside the heading row while keeping universal spacing. |

### Removing or adjusting surrounding whitespace (opt-out props)

Leave spacing props **omitted** in standard views. Only add these when a specific layout
explicitly needs tighter spacing:

| Prop | Type | Default | Effect |
| --- | --- | --- | --- |
| `spaceBefore` | int | `1` | Blank rows above the heading. Set `0` to remove top whitespace. |
| `spaceAfter` | int | `1` | Blank rows below the heading. Set `0` to remove bottom whitespace. |
| `space` | int | — | Shorthand setting both `spaceBefore` and `spaceAfter` (individual props override it). Set `0` to remove whitespace on both sides. |

#### Examples of opt-out overrides

Remove only top whitespace:
```json
{"use": "heading", "args": {"text": "DETAILS", "spaceBefore": 0}}
```

Remove only bottom whitespace:
```json
{"use": "heading", "args": {"text": "DETAILS", "spaceAfter": 0}}
```

Remove whitespace on both sides:
```json
{"use": "heading", "args": {"text": "DETAILS", "space": 0}}
```

# Container Focus & Dot Semantics

> Design contract for `task-a1cfdb29`, `task-f97f1276`, `task-ff4c97e3`, `task-e81c2001` and `task-a8338544`.

## Core Idea

Humans navigate interfaces by **direction** (`j`/`k`/`h`/`l` and arrow keys), not by memorizing dedicated shortcut keys for every sub-widget.

A high-level composite component — such as a **dot bar** (`DotStrip`), a **filter chip bar**, or a **tab strip** — is a **focus container** with **two universal actions**:

- **`enter`** — move focus **inside** the container to browse its children.
- **`esc`** — **leave** one focus level back out (children -> outer container -> parent region).

Existing direct shortcuts (`,`/`.` for dot stepping, `f` for cycling Focus filters) stay intact as power-user accelerators; directional container focus makes every container discoverable without memorizing them.

## Container Focus Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Parent
    Parent --> ContainerFocused : Directional motion at boundary (j/k/up/down)
    ContainerFocused --> Parent : esc or directional motion back
    ContainerFocused --> ChildFocused : enter
    ChildFocused --> ChildFocused : h/l, left/right, or ,/.
    ChildFocused --> ContainerFocused : esc (leave inside)
    ChildFocused --> Parent : enter (activate child) or row change
```

### Transition Rules

1. **Reach container by direction:** Moving past a boundary (e.g. `k`/`up` at row 0 of Focus -> Filter Bar; `j`/`down` at the bottom of Preview body -> Linked Items dot bar) places outer focus on the container without activating or selecting a child.
2. **Enter moves inside:** Pressing `enter` on a container-focused bar moves focus to its first (or current) child.
3. **Navigate children with direction:** Inside a horizontal container, `h`/`l` and `left`/`right` (plus `,`/`.` on dot bars) step across children.
4. **Act on a child with `enter`:** Pressing `enter` on a focused child activates it (opens the linked dot, applies the selected filter chip) and returns cleanly.
5. **Leave one level per `esc`:**
   - Child-focused (entered from container) + `esc` -> returns to outer container-focused.
   - Outer container-focused + `esc` -> returns to parent region (never closes an enclosing modal on the first `esc`).
   - Direct `,`/`.` stepping (bypassing container focus) + `esc` -> drops dot focus in one step, preserving existing contract behavior.

## Visual Highlight Rules (`pal.Focus` Exclusivity)

`pal.Focus` and `pal.FocusBg` are reserved exclusively for active keyboard focus:

- **One active focus at a time:** While a container or its child holds focus, the parent list row loses live focus highlight.
- **Outer container-focused:** The container renders a `pal.Focus` left bar (`▌`), `pal.FocusBg` strip background, and container hint (`enter browse · esc leave`). Unfocused children inside keep their own noun/status colors and **never** use `pal.Focus`.
- **Child-focused:** The active child (dot block or filter chip) takes `pal.Focus` background with `pal.Bg` bold foreground; sibling children keep their own semantic colors.

## Dot Semantics: Noun Glyphs, Active State Overrides & Exclusion

### 1. Noun Schema Glyph + Color (`ui.dot_noun_glyphs`, default `true`)

- Every linked dot renders with its **noun schema's `Icon` (glyph) and `Color`** by default.
- Color is overridden **only when the linked record conveys meaningful state beyond a plain link**:
  - Active / alert states: `open`, `running`, `working`, `needs_input`, `in_progress`, `review`, `blocked`, `failed`, `failing`, `exited`, `queued`.
  - Unread summary reports (`summary_report` with `read == false`) surface as `needs_input` alert.
  - Completed linked tasks (`task` with `status == "done"`) retain completion state.
- Passive/resting statuses (`captured`, `draft`, `final`, `fetched`, `saved`, `summarized`, `answered`, `dismissed`, `ready`, `idle`, `stopped`, `todo`, `merged`, `closed`, `passed`, `approved`) do not repaint the noun's color.
- Setting `ui.dot_noun_glyphs` to `false` opts out and restores raw status-precedence coloring.

### 2. How a dot is decided

1. **Links:** the record's reference properties in the order of `ui.dot_props`, then its relations, then live panes of a task.
2. **`ui.dot_excluded_kinds`** (default empty) takes nouns out everywhere, also from `dot.list`.
3. **The view** of shape `dots` (`record.dots`, `task.dots`, or the one in `noun.views.dots`) keeps the links for which its `when` holds. The built-in ones ask `{@dotbar}`: what the noun of the linked record says in **`showInDotBar`**.
4. **Look:** the glyph and colour of the noun, and the colour of a state only when the state says more than "linked" (section 1).

| `showInDotBar` | Dot | Nouns that come with it |
| --- | --- | --- |
| `always` (or not set) | yes | tasks, documents, pages, links, PRs, lanes, runs, repos, ... |
| `live` | while it runs | none; meant for `pane` |
| `never` | no | `pane`, `harness`, `turn`, files, settings and other parts of Bright |

Nothing is hidden: the record page and `dot.list` have every link, and `dot.list` names the nouns that are not always dots.

```bash
bright record set --kind noun --id pane --key showInDotBar --value live   # running panes are dots again
```

Bright sets these values once. A value that you set stays. A view that you edited keeps its own `when`.

### 3. Opt-Out Settings Summary

| Setting | Type | Default | Purpose |
| --- | --- | --- | --- |
| `ui.dot_container_focus` | `bool` | `true` | Enable directional focus into containers (`enter` to enter, `esc` to leave). |
| `ui.dot_noun_glyphs` | `bool` | `true` | Render plain dot links with noun schema glyph + color; override only on active/alert state. |
| `ui.dot_excluded_kinds` | `string` | `""` | Comma-separated noun kinds excluded from dot bars and `dot.list`, on top of `showInDotBar` of each noun. |

## Reference Implementations

- **`DotStrip` (`internal/app/dots.go`):** Owns `FocusContainer()`, `ContainerFocused()`, `HasBarFocus()`, `Enter()`, `Leave()`, `ClearFocus()`, `Summary()`, and `drawRecordDotStrip()` outer `pal.Focus` chrome.
- **`focus.Page` (`internal/page/focus/focus.go`, `draw.go`):** Filter chip bar container reachable via `k`/`up` at row 0 (or empty list), with `enter` to browse chips (`h`/`l`), `enter` to apply, and `esc` to unwind.
- **`focus.Preview` (`internal/page/focus/preview.go`):** Linked Items dot bar container reachable via `j`/`down` at the bottom of the preview body, with `enter` to enter child dots (`h`/`l`), `enter` to open, and `esc` to unwind inside -> container -> modal body -> close.
- **Panes filter of Tasks > Threads (`internal/page/tasks/filter_scope.go`):** `k`/`up` at the top row reaches the "Panes" dropdown.
- **`show.Page` (`internal/page/show/containers.go`):** `k`/`up` at the first spot reaches the dots in the head. `enter` goes in, `h`/`l` step, `enter` opens, `esc` goes one level back, `j` leaves.
- **`navstage.Rail` (`internal/page/navstage`):** the list of sections of the template `nav`, on record pages and custom pages. `j`/`k` choose a section, `enter` or `l` goes into the content, `esc` or `h` comes back.

## Where a link goes, and the templates

- **`noun.showPage`** is the page that shows a record when a dot is opened: `show`, `self`, `custom:ID`, or names of pages (the first that lists the record). **`noun.showPages`** overrides it for links on one page: `{"tasks": "show"}`. `opensOn` stays what enter does on the record itself, and `showView` which layout the record page has.
- **`template`** on a custom page or a view is `stack` or `nav`. `bright page cycle_template --id PAGE` goes to the next one. For the record pages of a noun choose `record.nav` with `g V`, or `bright view use --kind task --view record.nav`.

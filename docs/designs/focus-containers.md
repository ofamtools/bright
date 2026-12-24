# Directional Focus Containers & Dot Semantics

> Design contract for `task-a1cfdb29`, `task-f97f1276`, `task-ff4c97e3`, and `task-e81c2001`.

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

### 2. Declarative Kind Exclusion (`ui.dot_excluded_kinds`, default `""`)

- `ui.dot_excluded_kinds` accepts a comma- or space-separated list of noun kinds (case-insensitive), e.g. `"pane,harness,turn"`.
- Both the TUI dot pipeline (`internal/app/dots.go`) and headless `dot.list` (`internal/dispatch/handlers_dots.go`) filter out configured kinds.
- The default value is `""` so view definitions (`record.dots`, `task.dots`) remain the baseline until the user excludes additional kinds.
- Configure via CLI or Settings:
  ```bash
  bright record set --kind setting --id ui.dot_excluded_kinds --key value --value "pane,harness,turn"
  ```

### 3. Opt-Out Settings Summary

| Setting | Type | Default | Purpose |
| --- | --- | --- | --- |
| `ui.dot_container_focus` | `bool` | `true` | Enable directional focus into containers (`enter` to enter, `esc` to leave). |
| `ui.dot_noun_glyphs` | `bool` | `true` | Render plain dot links with noun schema glyph + color; override only on active/alert state. |
| `ui.dot_excluded_kinds` | `string` | `""` | Comma-separated noun kinds excluded from dot bars and `dot.list` (e.g. `pane,harness,turn`). |

## Reference Implementations

- **`DotStrip` (`internal/app/dots.go`):** Owns `FocusContainer()`, `ContainerFocused()`, `HasBarFocus()`, `Enter()`, `Leave()`, `ClearFocus()`, `Summary()`, and `drawRecordDotStrip()` outer `pal.Focus` chrome.
- **`focus.Page` (`internal/page/focus/focus.go`, `draw.go`):** Filter chip bar container reachable via `k`/`up` at row 0 (or empty list), with `enter` to browse chips (`h`/`l`), `enter` to apply, and `esc` to unwind.
- **`focus.Preview` (`internal/page/focus/preview.go`):** Linked Items dot bar container reachable via `j`/`down` at the bottom of the preview body, with `enter` to enter child dots (`h`/`l`), `enter` to open, and `esc` to unwind inside -> container -> modal body -> close.

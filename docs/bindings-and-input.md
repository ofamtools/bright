# Bright — Bindings & Input Handling Architecture

A deep dive into how `bright` decodes raw terminal bytes, routes Vim major modes, evaluates stackable Emacs minor modes, handles GNU Readline editing, and dispatches through a single data-driven action catalog.

---

## 1. End-to-End Input Pipeline

Every keypress travels off-thread from `os.Stdin` through five layers before triggering a single-syscall Mode-2026 screen diff:

```mermaid
flowchart TD
    STDIN["os.Stdin (raw mode, 4KB reader goroutine)"] --> DECODE["keymap.DecodeKeys -> []Key (Name, Rune, Raw)"]
    DECODE --> CH["keyCh (buffered channel)"]
    CH --> ROUTER["App.handleKey(k)"]

    ROUTER -->|"majorMode == terminal"| TERM["handleTerminalKey (PTY passthrough + ctrl+a leader)"]
    ROUTER -->|"overlay != none"| OVERLAY["handleOverlayKey (Palette / Actions / Help / Dialog)"]
    ROUTER -->|"searchEditing or insert"| RL["textedit.Buffer.HandleReadline (GNU Readline)"]
    ROUTER -->|"normal mode"| NORM["handleNormalKey (Vim count + motions)"]

    TERM -->|"ctrl+a <outside key>"| NORM
    NORM -->|"falls through"| RESOLVER["keymap.Resolver.Feed(key, Facts)"]
    RESOLVER -->|"Pending (chord)"| WAIT["Wait for next key (e.g. g t, g N, g L)"]
    RESOLVER -->|"Matched"| EXEC["executeBoundAction -> Dispatcher.Execute"]
    EXEC -->|"Single source of truth"| ACTION["Store / Mux / Pipeline / UI Effect"]
```

### Source Map

| Layer | File | Responsibility |
|---|---|---|
| Raw Decoder | `internal/keymap/key.go` | Decodes UTF-8, Ctrl, Alt, CSI, and SS3 into immutable `Key` structs while keeping exact `Raw []byte` |
| Binding Engine | `internal/keymap/keymap.go` | Priority-sorted table (user overrides `100` > minor modes `60` > normal `10`), chord state, `when` guard evaluator |
| Action Definitions | `internal/catalog/builtins.go` | Single source of truth for Keybindings, Palette, Help, CLI, and MCP |
| Text / Readline | `internal/textedit/buffer.go` | GNU Readline insert editing + kill ring + horizontal Vim normal-mode motions |
| Mode Router | `internal/app/app.go` | Non-blocking reader loop, `handleKey`, `handleTerminalKey`, `handleNormalKey` |

---

## 2. Raw Terminal Byte Decoding (`internal/keymap/key.go`)

Because `bright` is also a terminal multiplexer, the decoder preserves the exact raw bytes (`Key.Raw`) alongside the canonical key name (`Key.Name`). When attached to a live agent PTY (`claude`, `codex`, `agy`, `omp`), `Key.Raw` is written straight to the PTY master fd with zero re-encoding overhead.

```go
// Key is an immutable decoded terminal key event.
type Key struct {
	Name string // canonical name: "a", "enter", "esc", "ctrl+a", "up", "tab", "backtab", etc.
	Rune rune   // non-zero for printable character input
	Raw  []byte // exact raw bytes for zero-latency PTY passthrough
}
```

### CSI, Alt, and Control Decoding

```go
if b == 0x1b {
	if i+1 >= len(buf) {
		out = append(out, Key{Name: "esc", Raw: []byte{0x1b}})
		i++
		continue
	}
	next := buf[i+1]
	if next == '[' {
		// CSI sequence: ESC [ <params> <final 0x40..0x7E>
		end := i + 2
		for end < len(buf) && (buf[end] < 0x40 || buf[end] > 0x7e) {
			end++
		}
		if end < len(buf) {
			out = append(out, decodeCSI(buf[i:end+1]))
			i = end + 1
			continue
		}
	}
	// Alt + backspace (\x1b\x7f / \x1b\x08) or Alt + rune
	if next == 0x7f || next == 0x08 {
		out = append(out, Key{Name: "alt+backspace", Raw: []byte{0x1b, next}})
		i += 2
		continue
	}
	r, sz := utf8.DecodeRune(buf[i+1:])
	raw := append([]byte(nil), buf[i:i+1+sz]...)
	out = append(out, Key{Name: fmt.Sprintf("alt+%c", r), Raw: raw})
	i += 1 + sz
	continue
}
```

CSI modifier sequences (`1;5C` -> `ctrl+right`, `1;5D` -> `ctrl+left`, `1;3C` -> `alt+right`, `1;3D` -> `alt+left`) are decoded in `decodeCSI` so Readline word jumps work natively across Ghostty, Kitty, iTerm2, and Terminal.app.

### Example: Raw Bytes to `[]Key`

| Input Bytes | Decoded `[]keymap.Key` |
|---|---|
| `0x01` | `Key{Name: "ctrl+a", Raw: [0x01]}` |
| `0x1b '[' '1' ';' '3' 'D'` | `Key{Name: "alt+left", Raw: ...}` |
| `0x1b 0x7f` | `Key{Name: "alt+backspace", Raw: [0x1b, 0x7f]}` |
| `0x1b 'b'` | `Key{Name: "alt+b", Raw: [0x1b, 'b']}` |
| `'g' '2'` | `[Key{Name: "g", Rune: 'g'}, Key{Name: "2", Rune: '2'}]` |

---

## 3. Data-Driven Binding Resolver & Emacs Minor Modes (`internal/keymap/keymap.go`)

Every binding is pure data (`Binding`), rebuilt dynamically whenever the store's `binding` records change:

```go
type Binding struct {
	Key      string         `json:"key"`
	Mode     string         `json:"mode"`
	Action   string         `json:"action"`
	Label    string         `json:"label"`
	When     string         `json:"when,omitempty"`
	Args     map[string]any `json:"args,omitempty"`
	Priority int            `json:"priority"`
}
```

### Priority Stack (`Reload`)

Bindings are merged and sorted descending by priority so user database overrides always beat minor modes, and minor modes always beat global `normal` defaults:

```go
// 1. Catalog defaults: normal = 10, minor.* = 60
for _, spec := range cat.All() {
	if strings.TrimSpace(spec.DefaultKey) == "" {
		continue
	}
	prio := 10
	if strings.HasPrefix(spec.Mode, "minor.") {
		prio = 60
	}
	list = append(list, Binding{
		Key:      normalizeSeq(spec.DefaultKey),
		Mode:     spec.Mode,
		Action:   spec.ID,
		Label:    spec.ShortLabel,
		When:     spec.When,
		Priority: prio,
	})
}

// 2. Custom `binding` records from SQLite: priority = 100 (always wins)
for _, rec := range customRecords {
	list = append(list, Binding{
		Key:      normalizeSeq(rec.StringProp("key")),
		Mode:     mode,
		Action:   act,
		Label:    label,
		When:     rec.StringProp("when"),
		Priority: 100,
	})
}
```

### Chord Resolution & `when` Guard Evaluation (`Feed` + `EvalWhen`)

`Resolver.Feed` filters active bindings against read-only `domain.Facts`, resolves multi-key prefixes (`g t`, `g N`, `g L`), and returns either `Pending: true` or `Matched: true`:

```go
func (r *Resolver) activeLocked(facts domain.Facts) []Binding {
	seenKey := map[string]struct{}{}
	var out []Binding
	for _, b := range r.bindings {
		if !modeMatches(b.Mode, facts) {
			continue
		}
		if !EvalWhen(b.When, facts) {
			continue
		}
		if _, dup := seenKey[b.Key]; dup {
			continue
		}
		seenKey[b.Key] = struct{}{}
		out = append(out, b)
	}
	return out
}

func modeMatches(mode string, facts domain.Facts) bool {
	if mode == "" || mode == "global" {
		return true
	}
	if mode == facts.MajorMode {
		return true
	}
	if strings.HasPrefix(mode, "minor.") {
		return facts.MajorMode == "normal" && facts.HasMinorMode(mode)
	}
	return false
}
```

The **exact same** `ActiveBindings(facts)` slice drives:
1. Live key execution (`Resolver.Feed`)
2. Right-hand Inspector **TOP ACTIONS**
3. Bottom contextual key-hint bar
4. Interactive **`?` Help** overlay

---

## 4. Worked Example: One Key (`r`), Four Contexts

Because Emacs minor modes activate automatically from the focused record's `kind` (`currentFacts()` in `internal/app/state.go`), the same single keystroke dispatches a tailored action without any `\` prefix:

```go
// internal/catalog/builtins.go
{ID: "pr.review",    Mode: "minor.pr",            DefaultKey: "r", When: "focusedKind==pr"}
{ID: "slack.reply",  Mode: "minor.slack_message", DefaultKey: "r", When: "focusedKind==slack_message"}
{ID: "turn.reply",   Mode: "minor.turn",          DefaultKey: "r", When: "focusedKind==turn"}
{ID: "pipeline.run", Mode: "minor.pipeline",      DefaultKey: "r", When: "focusedKind==pipeline"}
```

| Focused Element | Active Minor Mode (`Facts.MinorModes`) | Pressing `r` Executes |
|---|---|---|
| `pr:pr-142` | `["minor.pr"]` | `pr.review` — launches an agent pane to review PR #142 |
| `slack_message:slk-801` | `["minor.slack_message"]` | `slack.reply` — replies and marks thread read |
| `turn:turn-01` | `["minor.turn"]` | `turn.reply` — opens the reply box below the thread; enter sends to the linked agent PTY |
| `pipeline:pipe-verify` | `["minor.pipeline"]` | `pipeline.run` — executes deterministic + AI steps off-thread |

The reply box (`internal/page/reply`) opens in insert mode right below the thread, on every page that lists threads and in the expanded card. `enter` sends, `alt+enter` adds a line, `esc` closes and keeps the draft for the next `r` on that thread. Set `ui.reply_slide` to false to open it without the slide.

### Example: Adding a Live User Override in SQLite (Zero Code Changes)

Any user or MCP agent can override or add a binding on the fly — the store fires a change event, `refreshCacheIfNeeded()` calls `a.keymap.Reload(...)`, and the new key takes priority `100` immediately:

```bash
# Bind `R` in minor.pr to review using codex
./bright record create --kind binding --title "Codex PR review" \
  --props '{"key":"R","mode":"minor.pr","action":"pr.review","when":"focusedKind==pr","label":"codex review"}'
```

---

## 5. Mode Routing & Live PTY Leader Fallback (`internal/app/app.go`)

### Top-Level Router (`handleKey`)

```go
func (a *App) handleKey(k keymap.Key) {
	a.refreshCacheIfNeeded()

	// 1. Live PTY passthrough mode (with universal ctrl+a leader mirroring outside keys)
	if a.ui.majorMode == "terminal" {
		a.handleTerminalKey(k)
		return
	}

	// 2. Universal modal overlay (Palette, Actions, Help, Input Dialog)
	if a.ui.overlay != overlayNone {
		a.handleOverlayKey(k)
		return
	}

	// 3. Inline search filter bar (full GNU Readline)
	if a.ui.searchEditing {
		switch k.Name {
		case "esc":
			a.ui.searchEditing = false
			a.ui.searchBuf.Clear()
		case "enter":
			a.ui.searchEditing = false
		default:
			a.ui.searchBuf.HandleReadline(k)
		}
		return
	}

	// 4. Feed Prompt Composer Vim INSERT mode (full GNU Readline)
	if a.ui.majorMode == "insert" && a.ui.page == pageFeed {
		switch k.Name {
		case "esc":
			a.ui.majorMode = "normal"
			a.ui.composerBuf.ClampNormal()
		case "enter", "ctrl+s":
			a.submitFeedPrompt()
			a.ui.majorMode = "normal"
		default:
			a.ui.composerBuf.HandleReadline(k)
		}
		return
	}

	// 5. Normal mode Vim motions + data-driven keymap resolver
	a.handleNormalKey(k)
}
```

### Universal Leader Mirroring Inside Live PTY (`handleTerminalKey`)

Inside live PTY mode, every keystroke goes straight to the running agent (`claude`, `codex`, `agy`, `omp`) via `a.mux.Write(pane.ID, k.Raw)`. Pressing `ctrl+a` sets `leaderPending` and mirrors **every** outside key through one general fallthrough — never per-key duplicate tables:

```go
if a.ui.leaderPending {
	a.ui.leaderPending = false
	switch k.Name {
	case "d", "esc":
		a.ui.majorMode = "normal"
		a.setStatus("Detached from "+pane.Title, false)
		return
	case "ctrl+a":
		// Double-tap ctrl+a sends literal 0x01 to the underlying PTY/Readline
		_ = a.mux.Write(pane.ID, []byte{0x01})
		return
	default:
		// One general mechanism: evaluate any outside normal/minor-mode key
		a.ui.majorMode = "normal"
		a.handleNormalKey(k)
		return
	}
}
```

**Examples while attached to a live `claude` pane:**
- `ctrl+a d` -> detach back to `NORMAL` mode
- `ctrl+a ctrl+a` -> send literal `Ctrl-A` (beginning of line) to Claude's prompt
- `ctrl+a ]` -> jump to next page (`Tasks`) without manually detaching first
- `ctrl+a T` -> open the Tasks drawer beside the live agent
- `ctrl+a :` -> open the Command Palette

---

## 6. GNU Readline + Vim Motions (`internal/textedit/buffer.go`)

Every text input surface (Feed composer, `/` Search, `:` Palette, `;` Actions, and Input Dialogs) shares one strictly encapsulated `textedit.Buffer` with a kill ring:

```go
func (b *Buffer) HandleReadline(k keymap.Key) bool {
	switch k.Name {
	case "ctrl+a", "home":                  b.cursor = 0
	case "ctrl+e", "end":                   b.cursor = len(b.runes)
	case "ctrl+b", "left":                  if b.cursor > 0 { b.cursor-- }
	case "ctrl+f", "right":                 if b.cursor < len(b.runes) { b.cursor++ }
	case "alt+b", "ctrl+left", "alt+left":  b.cursor = b.prevWordPos(b.cursor)
	case "alt+f", "ctrl+right", "alt+right":b.cursor = b.nextWordEndPos(b.cursor)
	case "ctrl+w", "alt+backspace":         // kill previous word -> b.killRing
	case "alt+d":                           // kill next word     -> b.killRing
	case "ctrl+u":                          // kill to start      -> b.killRing
	case "ctrl+k":                          // kill to end        -> b.killRing
	case "ctrl+y":                          // yank b.killRing at cursor
	case "ctrl+t":                          // transpose previous two runes
	}
	...
}
```

Outside insert mode (`NORMAL`), `Buffer.HandleVimMotion(keyName, count)` provides word & line motions (`h`, `l`, `w`, `b`, `e`, `0`, `^`, `$`, `x`, `D`, `C`, `i`, `a`, `A`) while `handleNormalKey` provides vertical count-prefixed motions across all 7 pages:

| Sequence | Effect |
|---|---|
| `5j` / `3k` | Move cursor down 5 / up 3 items |
| `gg` / `12gg` | Jump to top / 1-based row 12 |
| `G` / `4G` | Jump to bottom / 1-based row 4 |
| `H` / `M` / `L` | Jump to top / middle / bottom of current list |
| `ctrl+d` / `ctrl+u` | Half-page down / up (10 rows, count-multiplied) |
| `ctrl+f` / `ctrl+b` | Full-page down / up (20 rows, count-multiplied) |
| `0 w C` (on Feed) | Jump to start of composer, advance 1 word, kill to EOL & enter INSERT |

---

## 7. Known Rough Edge & Clean Refactor Path

Right now in `internal/app/app.go`, `handleNormalKey` intercepts Vim motions (`j`, `k`, `G`, `H`, `M`, `L`, `ctrl+d/u`, `w`, `b`) and a few page-local keys (`tab`, `m`, `t`, `E`, `enter`) in Go `switch` blocks **before** calling `a.keymap.Feed(k.Name, facts)`.

### Why That Matters
1. **Remappability:** Those motion/page keys cannot yet be rebound via `binding` records in SQLite without touching Go code.
2. **Shadowing:** A custom `minor.*` binding on `t` or `m` is shadowed on `pageFeed` because the Go `switch` catches it first.
3. **Discoverability:** Hardcoded `switch` keys do not automatically show up in `?` Help, `:`, or `bright help`.

### Target Pure-Data Shape (Zero Hardcoded Switches)
Move every motion and page-local action into `Catalog` as atomic verbs (`nav.down`, `nav.up`, `nav.top`, `nav.bottom`, `nav.half_down`, `feed.cycle_target`, `feed.cycle_harness`, `feed.expand_all`) with `when` guards (`page==feed`, `!overlayOpen`) and pass `count` in `args["count"]`:

```go
// Entire handleNormalKey collapses to:
func (a *App) handleNormalKey(k keymap.Key) {
	if a.accumulateVimCount(k) {
		return
	}
	res := a.keymap.Feed(k.Name, a.currentFacts())
	if res.Matched {
		args := withCount(res.Binding.Args, a.takeVimCount(1))
		a.executeBoundAction(res.Binding.Action, args)
	}
}
```

That eliminates **every** hardcoded key branch in `app.go` and puts 100% of navigation, motions, minor modes, and user overrides through the exact same `Catalog` + `Resolver` + `Dispatcher` pipeline.

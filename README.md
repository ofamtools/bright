# bright

Zero-lag terminal multiplexer, multi-agent CLI orchestrator, extensible schema-free admin dashboard, deterministic+AI pipeline engine, and unified CLI/MCP catalog — built in pure Go with zero Bubble Tea.

## Architecture Highlights

- **Zero-Lag Terminal Rendering (`internal/render`, `internal/vt`, `internal/mux`):**
  - Double-buffered flat `[]vt.Cell` framebuffer with minimal run-length ANSI/SGR diffing wrapped in DEC Mode 2026 Synchronized Output (`\x1b[?2026h` ... `\x1b[?2026l`) flushed in one `write(2)` syscall per frame.
  - Real per-pane VT100/ANSI emulator (`internal/vt`) with 256/TrueColor, alternate screen buffer, and bounded scrollback.
  - Dedicated per-pane PTY reader goroutines drain 32KB chunks off the UI thread and wake a 60Hz coalesced render tick; keypresses flush immediately in sub-millisecond time.
- **Extensible On-the-Fly Data Store (`internal/store`):**
  - Zero-migration SQLite WAL store (`records`, `relations`, `events`) where `noun`, `task`, `pane`, `turn`, `pipeline`, `run`, `pr`, `slack_message`, `video`, `link`, `mode`, `binding`, `theme`, `setting`, and `harness` are all first-class inspectable, editable records.
  - Create new nouns (`g N` or `bright noun define`) and arbitrary properties (`e` or `bright record set`) at runtime without migrations.
- **Vim Major Modes + Emacs Stackable Minor Modes (`internal/keymap`):**
  - Major modes: `NORMAL`, `INSERT` (Feed composer, reply box below a thread), `LIVE PTY` (terminal passthrough with universal `ctrl+a` leader fallback), `SEARCH` (`/`), overlays.
  - Context-activated minor modes (`minor.pr`, `minor.slack_message`, `minor.video`, `minor.link`, `minor.task`, `minor.pane`, `minor.turn`, `minor.pipeline`) dynamically swap chords (`\ r`, `\ d`, `\ t`, `\ x`, etc.), Inspector Top Actions, and footer hints based on the focused element.
- **100% Surface Parity (`internal/catalog`, `internal/dispatch`, `internal/cli`, `internal/mcp`):**
  - One data-driven `ActionSpec` catalog drives Keybindings, Command Palette (`:`), Contextual Help (`?`), CLI subcommands (`bright <noun> <verb>`), and JSON-RPC 2.0 MCP tools (`bright mcp serve`).
- **4 First-Class Agent Harnesses:**
  - `claude` (Claude Code), `codex` (OpenAI Codex), `antigravity` (`agy`), and `omp` (Oh My Pi), plus `shell` (`zsh`).
- **Strict Encapsulation:**
  - Verified statically by `TestStrictEncapsulationBoundaries` — zero exported fields on any stateful engine, store, emulator, multiplexer, renderer, or UI controller.

## Quick Start

```bash
# Build binary
go build -o ./bright ./cmd/bright

# Launch interactive zero-lag TUI with seeded demo workspace & live PTYs
./bright --demo

# Launch persistent TUI (~/.local/share/bright/bright.db)
./bright

# Catalog-driven CLI parity
./bright help
./bright task create --title "Ship v1" --harness claude
./bright noun define --kind deployment --icon "🚀"
./bright pipeline run --id pipe-verify --demo

# JSON-RPC 2.0 MCP Server (100% catalog parity)
./bright mcp list
./bright mcp call task.create '{"title":"From MCP"}'
./bright mcp serve
```

## Keybindings

| Key | Action |
|---|---|
| `g 1`–`g 9` / `alt+1`–`9` / `[` `]` | Switch pages: the number is the place in the list of pages, from the top |
| `g \` then `J` `K` / `N` / `-` / `+` / `u` | In the list of pages: move a page / start a group / hide / show what is hidden / take back |
| `<count>j` `k` / `g g` / `G` / `H` `M` `L` | Full Vim motions outside insert mode (`ctrl+d`/`u`, `ctrl+f`/`b`, `w`/`b`/`e`/`0`/`^`/`$`) |
| `ctrl+a`/`e`, `ctrl+w`/`u`/`k`/`y`, `alt+b`/`f`/`d` | Full GNU Readline editing in every insert/input mode (Composer, Search, Palette, Dialogs) |
| `t t` / `t s` / `t v` / `t f` | Next page / subtab / view / flip the card, on every page (`t T`, `t S`, `t V`, `t F` go back) |
| `:` / `;` / `?` | Command Palette / Contextual Minor-Mode Actions / Live Help |
| `I` / `T` / `g t` | Toggle Inspector / Toggle Tasks Drawer / Cycle live Theme |
| `g L` | Cycle multi-agent mux layout (`grid` / `columns` / `stack` / `focus`) |
| `enter` (on Agents) | Attach live PTY passthrough (`ctrl+a d` detaches; `ctrl+a <key>` mirrors outside keys) |
| `i` / `a` / `A` / `C` (on Feed) | Enter Vim INSERT mode with Readline (`m` profile, `t p` target, `esc` returns to NORMAL) |
| `n` / `e` / `d` / `u` | Create / Edit property / Delete / Undo |
| `g N` | Define a brand-new noun on the fly (zero migrations) |
| `r` `a` `s` `p` `o` `x` `f` `t …` | Context-sensitive single-key Emacs minor-mode actions (tailored to PR, Slack, Video, Link, Task, Pane, Turn, Pipeline) |
| `ctrl+q` | Quit cleanly |

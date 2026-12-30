<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/logo-animated-dark.svg">
    <img alt="mabuchii" src="assets/logo-animated-light.svg" width="340">
  </picture>
  <br>
  <a href="https://github.com/ofamtools/mabuchii/releases"><img alt="Latest release" src="https://img.shields.io/github/v/release/ofamtools/mabuchii"></a>
  <a href="https://pkg.go.dev/ofam.dev/mabuchii"><img alt="Go Reference" src="https://pkg.go.dev/badge/ofam.dev/mabuchii.svg"></a>
  <a href="go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/ofamtools/mabuchii"></a>
  <a href="https://ofam.dev/mabuchii/"><img alt="ofam.dev" src="https://img.shields.io/badge/ofam.dev-mabuchii-ffb43a?labelColor=2a1a12"></a>
</p>

<p align="center">
  <strong>mabuchii</strong> (眩しい — <em>dazzlingly bright</em>): a keyboard-first terminal workspace, multi-agent multiplexer, extensible SQLite data graph, pipeline engine, and unified CLI/MCP catalog in pure Go.
</p>

Mabuchii (`mabu`) keeps everything you and your coding agents are doing in one place — live agent panes, tasks, lanes, decisions, questions, pipelines, git worktrees, and custom pages — so it is effortless to find things later and act on them immediately.

Module `ofam.dev/mabuchii` · requires Go 1.27 or newer.

## Install

```sh
# Homebrew (macOS & Linux — installs `mabu` with `mab` symlink)
brew install ofamtools/tap/mabu

# Go install the short CLI binary (`mabu`)
go install ofam.dev/mabuchii/cmd/mabu@latest

# Or install as `mabuchii`
go install ofam.dev/mabuchii@latest
```

## Quick Start

```sh
# Launch interactive TUI with a seeded demo workspace & live PTYs
mabu --demo

# Launch your persistent workspace (detached daemon keeps panes alive across restarts)
mabu

# Open the live local Web UI or any Markdown / Mermaid file in the browser
mabu web

# Full catalog-driven CLI parity
mabu help
mabu task create --title "Ship v1" --harness claude
mabu noun define --kind deployment --icon "🚀"
mabu pipeline run --id pipe-verify --demo

# JSON-RPC 2.0 MCP gateway (100% parity with CLI & keybindings)
mabu mcp list
mabu mcp call task.create '{"title":"From MCP"}'
mabu mcp serve
```

## Highlights

- **Double-Buffered Terminal Rendering & Multiplexing:** Double-buffered `[]vt.Cell` framebuffer with run-length ANSI/SGR diffing wrapped in DEC Mode 2026 synchronized output (`ofam.dev/o-tui/screen`, `ofam.dev/o-term/vt`), real per-pane VT100/TrueColor emulators, and a detached background daemon so restarting or upgrading the UI (`g U`) never kills live agent panes.
- **First-Class Multi-Agent Harnesses:** Run **Claude Code** (`claude`), **OpenAI Codex** (`codex`), **Antigravity** (`agy`), **Oh My Pi** (`omp`), and interactive shells (`zsh`) side by side with transcript capture, turn summaries, lifecycle hooks, and live PTY passthrough (`ctrl+a d` to detach).
- **Single-Rail Nested Navigation:** Traverse pages with `j`/`k` to preview without clearing unread badges; press `l`/`enter` to select or drill into live pane lists on **Agents** and **By Pane**, and `h` to step back.
- **Extensible Zero-Migration SQLite Graph:** Every concept — `noun`, `page`, `task`, `lane`, `pane`, `turn`, `decision`, `question`, `pipeline`, `run`, `mode`, `binding`, `theme`, `setting`, `harness` — is a first-class inspectable, editable record. Define new nouns (`g N`) and arbitrary properties at runtime with zero migrations.
- **Vim Major Modes + Emacs Minor Modes:** `NORMAL`, `INSERT` (full GNU Readline), `LIVE PTY`, and `SEARCH` major modes paired with stackable context-activated minor modes (`minor.task`, `minor.pane`, `minor.turn`, `minor.pipeline`, `minor.pr`, etc.) and live clash/gap auditing.
- **100% Surface Parity:** One data-driven `ActionSpec` catalog drives keybindings, Command Palette (`:`), Contextual Actions (`;`), Help (`?`), CLI subcommands (`mabu <noun> <verb>`), and JSON-RPC 2.0 MCP tools (`mabu mcp serve`).
- **Deterministic + AI Pipelines & Self-Release Queue:** Chain shell checks, agent steps, human approval gates, and git worktree operations into reproducible workflows.
- **Custom Lantern Badge & Local Web UI:** Renders the glowing chōchin lantern icon natively via Kitty Graphics Protocol on Ghostty, Kitty, and WezTerm (`ui.brand_icon`, with automatic `🏮` fallback), plus an embedded local Web UI (`mabu web`).

## Keybindings

| Key | Action |
| --- | --- |
| `g 1`–`g 9` / `alt+1`–`9` / `[` `]` | Switch pages by position in the navigation rail |
| `g \` then `j`/`k` / `l`/`enter` / `h` | Focus left rail: preview without clearing unread / select or drill in / step back |
| `g \` then `J` `K` / `N` / `-` / `+` / `u` | Reorder pages / start a group / hide / show hidden / undo |
| `<count>j` `k` / `g g` / `G` / `H` `M` `L` | Vim motions outside insert mode (`ctrl+d`/`u`, `ctrl+f`/`b`, `w`/`b`/`e`/`0`/`^`/`$`) |
| `ctrl+a`/`e`, `ctrl+w`/`u`/`k`/`y`, `alt+b`/`f`/`d` | GNU Readline editing in every input, composer, search bar, and dialog |
| `t t` / `t s` / `t v` / `t f` | Cycle page / subtab / view / flip card (`t T`, `t S`, `t V`, `t F` reverse) |
| `:` / `;` / `?` | Command Palette / Contextual Minor-Mode Actions / Live Help |
| `I` / `T` / `g t` | Toggle Inspector / Toggle Tasks Drawer / Cycle live Theme |
| `g L` | Cycle multi-agent mux layout (`grid` / `columns` / `stack` / `focus`) |
| `enter` (on Agents) | Attach live PTY passthrough (`ctrl+a d` detaches; `ctrl+a <key>` runs shell chords) |
| `n` / `e` / `d` / `u` | Create / Edit property / Delete / Undo |
| `g N` / `g U` | Define a new noun on the fly / Hot-reload window into newly installed version |
| `ctrl+q` | Detach TUI cleanly (daemon & live agent panes stay running) |

## Built on the `ofam.dev` Stack

Mabuchii composes standalone, reusable Go libraries from the o-family:

| Module | Role |
| --- | --- |
| [`ofam.dev/o-tui`](https://ofam.dev/o-tui/) | Double-buffered cell screen, framebuffer, keyboard decoder, keymap, presenter, and declarative views |
| [`ofam.dev/o-term`](https://ofam.dev/o-term/) | VT100/ANSI/TrueColor terminal emulator and OSC 8 hyperlinks |
| [`ofam.dev/o-edit`](https://ofam.dev/o-edit/) | Modal text editor, structural document editing, and Readline inputs |
| [`ofam.dev/o-agentkit`](https://ofam.dev/o-agentkit/) | Agent harnesses, transcripts, provider usage, secret scanning, and git bisect |
| [`ofam.dev/o-hostkit`](https://ofam.dev/o-hostkit/) | System stats meters, audio/dictation hooks, RPC pipes, and macOS shortcuts |
| [`ofam.dev/o-archtest`](https://ofam.dev/o-archtest/) | Static architecture, encapsulation, and boundary contract tests |

## Environment & Data Paths

- **Database:** `~/.local/share/mabuchii/mabuchii.db` on fresh installs (automatically preserves an existing `~/.local/share/bright/bright.db` on upgrade).
- **Environment variables:** `MAB_DB`, `MAB_SOCKET`, `MAB_PANE_ID`, `MAB_TASK_ID`, `MAB_LANE_ID`, `MAB_PROJECT_ID` (with full backward-compatible fallback to `BRIGHT_*`).

## In the o-family

Part of the [o-family](https://ofam.dev/) of keyboard-first modal Go terminal tools and libraries — alongside [ochazuke](https://ofam.dev/ochazuke/), [oden](https://ofam.dev/oden/), [o-json](https://ofam.dev/o-json/), [o-csv](https://ofam.dev/o-csv/), and [o-mermaid](https://ofam.dev/o-mermaid/).

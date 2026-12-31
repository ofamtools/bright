# mabuchii — Agent Instructions

## What Mabuchii Is For

**Mabuchii keeps track of everything, so that it is easy to find things out later and easy to act on them.** Read `docs/purpose.md` before designing a feature: record it, link it, make it findable without knowing an ID, make it actionable where it is shown, let Mabuchii do by itself what it can see, and keep the history.

## Where Work Belongs — The o-family Package Ecosystem (`ofam.dev/*`)

**Do NOT default to putting every change into `~/proj/mabuchii/`.** Mabuchii is a thin application built on a vast set of reusable `ofam.dev/*` and `ofamtools/*` modules (~52 local `~/proj/o-*` modules). Before adding or modifying reusable code in `mabuchii/internal/`, check which o-family library owns that capability:

| Module | Local Repo | Owns | Do NOT Put in `mabuchii/internal/` (Belongs Here) |
|---|---|---|---|
| `ofam.dev/o-tui` | `~/proj/o-tui` | Screen, framebuffer, keyboard, **input modes (e.g. `mode:paste`)**, keymap (`when` eval, chord continuations), presenter, declarative views, reusable TUI widgets (`pill`, `notice`, `confirm`, `searchbox`, `composer`, `input`, `reader`, `grid`, `editor`, `colorpick`, `themepick`, `value`, reusable tree/accordion widgets) | New reusable TUI widgets (trees, accordions, pills, inputs, modals), generic input modes (`mode:paste`), keymap `when` evaluators, chord continuation engines, framebuffer/presenter primitives |
| `ofam.dev/o-term` | `~/proj/o-term` | VT100/TrueColor terminal emulator, PTY mux, **dirty-notification coalescing**, Kitty graphics, hyperlinks | PTY lifecycle/muxing, VT escape/graphics/hyperlink parsing, terminal dirty-notification coalescing or render-throttle mechanics |
| `ofam.dev/o-edit` | `~/proj/o-edit` | Modal text editor, structural editing, Readline buffers, paste/edit buffer mechanics | Modal editing key engines, Readline/text-buffer editing primitives, paste-buffer or structural-edit mechanics |
| `ofam.dev/o-agentkit` | `~/proj/o-agentkit` | Agent harnesses (`claude`/`codex`/`gemini`/`antigravity`/`omp`/`pi`), transcripts (`Exchange.Finals`), **CLI tool hook extension/JSON generators & raw hook payload parsers**, provider usage, GitHub helpers, secret scanning, bisect, runlayer | Per-harness detection/launch logic, transcript readers (`Exchange.Finals`), CLI tool hook extension/JSON generators, raw hook payload parsers, provider usage/quota fetchers, secret scanners |
| `ofam.dev/o-hostkit` | `~/proj/o-hostkit` | Audio/STT (`phonon`/`whisper.cpp`), system stats & process monitor (`sysmon`, `sysstats`), **`termkeys` reserved terminal key catalog & live probing**, dedup, rpcpipe, shortcuts | Reserved terminal key catalogs or live key probing (`termkeys`), audio/STT pipelines, host process/CPU/memory monitors, OS shortcut/dedup/RPC pipe helpers |
| `github.com/ofamtools/o-gitkit` | `~/proj/o-gitkit` | Git operations & worktree management | Reusable git command wrappers, branch/diff/status parsers, worktree lifecycle helpers |
| `github.com/ofamtools/o-mdweb` | `~/proj/o-mdweb` | Local Markdown/Mermaid web viewer, **`webauth` (browser token/cookie auth & loopback URL retargeting)**, `webtls` | Markdown/Mermaid HTTP viewer code, browser token/cookie auth, loopback URL retargeting (`webauth`), local TLS setup (`webtls`) |
| `ofam.dev/o-archtest` | `~/proj/o-archtest` | Static architecture, encapsulation, boundary, **AND generic Go AST performance contract tests (`NoRegexCompileInFunctions`, `NoHotPathIOOrJSONInDraw`, etc.)** | Reusable Go AST checks (encapsulation, boundaries, generic perf guards like `NoRegexCompileInFunctions` or `NoHotPathIOOrJSONInDraw`) — `mabuchii/internal/archtest` should only wire config/calls into `o-archtest` |
| Broader o-family | `~/proj/o-*` | ~44 additional `ofam.dev/*` shared CLIs and libraries | Any shared CLI/library capability already owned by a sibling `~/proj/o-*` module |

- **Library first, app bump second:** When a feature, widget, protocol, or fix belongs in an `o-*` library, implement, test, and tag it in that `~/proj/o-*` repo FIRST, then bump the dependency in `mabuchii/go.mod`.
- **Never duplicate `o-*` capabilities in `mabuchii/internal/`:** Do not fork, shadow, or re-implement logic that already belongs in an o-family library.
- **Zero principle exemptions for libraries:** Every Constitutional Law and architectural principle below applies with equal force across **ALL** o-family repositories—never treat an extracted `o-*` library as exempt from transparency, data-from-behavior, encapsulation, or the 3-Bucket Rule.

## Web-Page Visual Standard & Complete Functionality Mandate (NON-NEGOTIABLE)

**Read this before building or modifying ANY page, view, or noun. Violations will be rejected.**

### 1. Build Web Pages in the Terminal — NOT Endless Plain Tables
- **The whole point of Mabuchii is NOT a barebones TUI that just dumps information in tables.** Every page must look and feel like a **rich, interactive web page**: multi-column **bordered card grids**, **wrapped keycap / tag / status pills**, **inline tab strips**, **metric tiles**, **visual boards & canvases**, **split detail/inspector panels**, and **direct manipulation** (mouse click + keyboard navigation on every card, pill, and control).
- **NEVER downgrade a web mockup or visual layout into a flat list or table.** If a mockup, HTML report, or owner screenshot shows a multi-column grid of bordered boxes containing wrapped keycap pills (e.g., `Prefix Budgets & Open Gaps`), build that exact multi-column bordered card grid with navigable, clickable pills inside each box — never flatten it into table rows.
- **Plain tables are the exception, not the default.** Use tables only when the data is inherently tabular/spreadsheet-like (or as an explicit opt-out/compact mode), never as the lazy default for dashboards, auditors, boards, config surfaces, or overviews.

### 2. Every Noun and Every Page MUST Have Complete Functionality (Zero Display-Only Stubs)
Never ship a "hey, here is some info to look at" page or a half-wired noun. Whenever you create or upgrade a noun or page, ship **all four** pillars by default:
1. **Full CRUD:** create (`n`), inspect/show (`enter` / `g o`), edit every property (`e`), duplicate, delete/archive (`d`), restore, undo (`u`), plus domain-specific mutations (e.g., bind/unbind/reset on Bindings, start/retry/cancel on Pipelines).
2. **Full Live Search (`/`):** wire live search across titles, keys, labels, properties, bodies, descriptions, and related context — never leave a page unsearchable.
3. **Full Multi-Facet Filtering & Sorting:** every page must let the owner slice and filter **everything** cleanly (clickable/keyboard filter chips, status/category/kind/mode/tag/scope facets, sort modes, `f` quick filters) — never dump an unfilterable wall of records.
4. **Direct Actionability Where Shown:** every card, pill, badge, keycap, and row must be directly focusable, clickable, and actionable right where it is rendered (keyboard `h`/`j`/`k`/`l` + mouse click + `enter` + 1-key domain actions + multi-mark bulk actions).

## Build, Test & Hand In

Mabuchii tests, releases and installs itself. You build, test what you changed, commit, and hand in your branch.

### Hand in your branch

```bash
mabu queue add --title "What is new, in one short line" --text "What the owner can do now, and with which keys" --handoff handoff.md
```

- Run it in the folder of your branch, with everything committed. Leave no other files there. Keep the handoff outside the repo, or give it as a text: what was done, what is open or not tested, what to look at, and which locked file you changed with whose okay.
- **Never merge into main, push main, tag, sign or install by yourself.** You are done when the branch is handed in. More work on it later: commit, and hand it in again.
- What happens then, all on the Queues tab of Work:
  1. Does it clash with main? Then main is brought in, and a new agent resolves the marked places.
  2. Another agent reviews it. The first "revise" goes to a new agent, which repairs it. After the second one a third agent decides. What was accepted is not reviewed again: later commits get a short look at only what is new.
  3. 2 minutes after the last hand-in, and when the reviews that still run are done too, all that is ready goes out as one version, at the latest 10 minutes after the first one was ready: merged together, news for the changelog, the full test once, build, signature, one push of main and the tag, install. The daemon follows when no pipeline is at work. The owner loads a window with `g U`. While a release runs, `g U` loads the window only, and the daemon follows right after that release (`daemon.wait_for_release`); `mabu daemon upgrade` waits the same way, unless it has `--force`.
  4. If the test finds a **real problem**, Mabuchii finds out with which branch. That one goes back and a new agent repairs it. The others go out. A minor failure or a crossed limit stops nothing (see "Releases move forward" below). If only the commit with the news makes it fail, no branch goes back: the news are written again once, and then the owner is asked. Until the push begins, `b` on the Queues tab gives a branch back, and the release begins again without it.
  5. Once it is out, the branch and its folder are removed.
- The branch belongs to the work and not to an agent. So whoever is sent to it reads the handoffs first and leaves one.

### Releases move forward

Owner's rule (2026-12-30): only a real problem sends a branch back. Everything else goes out, is reported, and is repaired in a later release.

| | What it is | What happens |
|---|---|---|
| **Real problem** | no build, vet or gofmt; a crash; no disk space; damaged data, a race or a lock; a way around the Store, or a frame that reads tables or waits for the daemon (`critical_gate`); anything unclear | the branch goes back (no disk space: the run fails) |
| **Minor** | a small test that fails (`minor_test_failure`), or a crossed ceiling, budget or debt (`limit_crossed`) | it goes out, a page says what failed and where, and an agent repairs it on `repair/<tag>` |

- `scripts/release/classify-failure.sh` decides, by the names in `scripts/release/failure-rules.json`. `queue.forward_moving_release` off: every failure gives the branch back.
- **A repair names the release that it repairs.** Put `Repairs vX.Y.Z` on a line of its own in the commit message and the handoff, and hand in with `--repairOf vX.Y.Z`. The changelog and the news commit then say it too.
- **The third attempt alerts the owner.** Mabuchii counts the repairs for the first release of a chain. From `queue.repair_alert_threshold` (3) on it asks the owner, with the whole chain. The release goes on meanwhile. At that point look for the cause and do not patch again.
- Never raise a limit or add to `known-failures.txt` to get a repair through.

### Who tests what, and when

Owner's rules (2026-12-25 / 2026-12-27 / **2026-12-29**):
- **Targeted tests only locally — GitHub Actions runs the full gate (2026-12-29).** Never run the full `go test ./...` or `gate.sh`/`app-tests.sh` suite on the local laptop. Local release verification (`scripts/release/test.sh`) runs `gofmt`, `go build ./...`, `go vet`, and `go test` **only on packages touched by the diff plus `./internal/archtest`**, and `TestFramesReadNoTables` when what a frame draws can be another. Full test gates run on GitHub Actions after push — if GitHub CI fails after release, fix forward in a follow-up commit.
- **When Mabuchii is running, agents and orchestrators do NOT run test suites or releases** — hand off to Mabuchii as soon as code is done (`mabu queue add --handoff FILE`), and let Mabuchii handle final code review, targeted release testing, and releasing. Agents only run a targeted test if Mabuchii sends the branch back with a specific failure. (Reviewing diffs is fine; running test suites is not.)

| | While building | When code is done | Full test |
|---|---|---|---|
| **Agent that builds or repairs** | compile/vet only (no test suites) | `gofmt`, read own diff, commit, and hand off to Mabuchii (`mabu queue add`) | never locally |
| **Agent that reviews** | nothing | reads the diff (no test suites) | never locally |
| **Orchestrator** | nothing | reviews diffs if helpful, merges wave branches if batching, and hands off to Mabuchii (`mabu queue add`) — **no testing, no releasing** | never locally |
| **Mabuchii** | nothing | runs final review, **targeted tests only** (changed packages + `archtest`), and releases/installs | GitHub Actions after push |

- While building: `go build` and `go vet` of the packages you edit — **no test suites while coding**.
- When code is done: `gofmt` touched Go files, read your diff once with fresh eyes, commit, and immediately hand off to Mabuchii via `mabu queue add --handoff FILE`. Only run a targeted test if Mabuchii hands the branch back with a specific failure.
- If a repo has no Mabuchii queue and multiple branches finish together, merge them into one combined test branch and run the suite **once** (offloading to `vps2` if available), isolating per branch only on failure.
- Put all checks of one step into **one** `heavy` call. Each call waits for its own turn, so four calls wait four times:
  ```bash
  gofmt -l $(git diff --name-only --diff-filter=d origin/main -- '*.go')   # must print nothing
  GOWORK=off GOFLAGS=-trimpath ~/bin/heavy bash -c 'go vet <packages> && go test <packages> ./internal/archtest'
  ```
- Add `-race` for packages with concurrent work: `internal/daemon`, `internal/mux`, `internal/vt`, `internal/pipeline`, `internal/signals`, `internal/store`.
- Do not test main to compare. The tests that already fail there are in `scripts/known-failures.txt`. Keep that list true: take out what is fixed. Never add a test to get a change through.
- For changes to saving, deleting or locking, say so in the handoff, so that the review looks at that first.
- `scripts/branch-clashes.sh BRANCH...` shows which branches clash. It merges in memory only.
- The frame budget test (`TestTasksPageWithManyLanesStaysInsideTheFrameBudget`) says little on a busy machine: run it alone, next to the same test of the last release.
- GitHub Actions runs the full suite after each push, on Linux, with `scripts/app-tests.sh`. It is red only for failures that are not in the list.
- Orchestrators put these rules into every brief that they write for an agent.

### The scripts of a release

The pipelines and the queue stand in `scripts/release/pipelines.json`. `scripts/release/set-up.sh` reads them into Mabuchii, once for each Mabuchii. After that the ones in Mabuchii count: change them on the Pipelines page. The scripts are taken from the last release, so a branch never judges itself, and a change to them counts from the release after the one it is in.

### By hand, when Mabuchii cannot do it

Only when the owner asks for it. Hold the queue first (`mabu queue hold --id mabuchii-goes-out`), and let it go on at the end (`--on false`). Each script says at its top what it does; doing one twice does no harm.

```bash
R=$PWD/scripts/release; TAG=vX.Y.Z; W=/tmp/release-$TAG             # in the repo
git fetch origin; git worktree add --detach $W origin/main; git -C $W merge --no-ff BRANCH
$R/put-news.sh NEWS.json $TAG $W $(git -C $W rev-parse HEAD)        # changelog, comparison, commit
$R/test.sh $W                                                      # the full test
$R/build.sh $W $(git -C $W rev-parse HEAD) $TAG                     # prints the program
$R/sign.sh ~/.cache/mabuchii-release/programs/mabu-$TAG
git -C $W tag -a $TAG -m "$TAG: SUMMARY"; git -C $W push --atomic origin HEAD:main $TAG
$R/check-program.sh $TAG && mabu file replace --path ~/bin/mabu --with ~/.cache/mabuchii-release/programs/mabu-$TAG
~/bin/mabu daemon upgrade; $R/check-running.sh                      # keeps all panes
```

## Repo Invariants & Gotchas

- **Strict encapsulation (`internal/archtest`):** Zero exported fields and zero struct embedding on registered stateful structs; zero cross-receiver private field access within a package. Registered structs, and any local struct they hold in a field, count as state even with no methods. `internal/archtest/access_debt.json` records the outside accesses that already existed: never raise a number; when you move access behind methods, lower it (the gate fails until you do).
- **UI & catalog gates (`internal/archtest`):** Keep `pal.Focus` exclusive to focus chrome (never reuse it for semantic or starred tokens); preserve 100% parity across Catalog, CLI, MCP, and Keymap bindings; keep zero keybinding clashes across modes.
- **Pages in packages:** A page under `internal/page/` implements `page.Page` and is registered in `newPageHost` (`internal/app/page_host.go`). It reads a `Snapshot`, changes state only in `Do`, and asks for everything else with an `Effect`. Build new pages this way; see `docs/designs/page-packages-design.md`.
- **File size caps:** Name Go files after their domain module; keep `internal/app/pages_pipe_data_cfg.go` under 650 lines and all non-test files well under 1,000 lines.
- **List star gutter:** Every list surface reserves the fixed 2-cell left star gutter (`drawStarGutter`: `"★ "` vs `"  "`) so starred and unstarred rows stay column-aligned.
- **Task `title` vs `body`:** Long/multi-line task text lives in `body` while `title` holds the ellipsized single-line label; unfocused/compact slots render `title`, focused/detail views and agent prompts use `TaskBody()`.
- **Never change existing keybindings without approval:** Do not change, override, or repurpose any existing keybinding (in `internal/catalog/bindings.go`, `internal/catalog/builtins.go`, `internal/page/*` `Keys`, or seeded `binding` records) without explicit owner discussion and approval first.
- **Motion keys never switch major mode:** Motion keys (`h`, `j`, `k`, `l`, `left`, `right`, `up`, `down`, `g g`, `G`, `ctrl+d`, `ctrl+u`, `pgup`, `pgdn`, `{`, `}`) in `normal` or any `minor.*` mode must NEVER bind to an action that switches major mode (e.g., `normal` -> `terminal` or `normal` -> `insert`). Enforced by `TestMotionKeysNeverSwitchMajorMode`.
- **Keep insert mode & task-tree inline editing untouched by default:** Normal-mode features must stay strictly scoped to normal mode. Never modify insert-mode behavior or Tasks outliner inline editing (`enter`, `o`/`O`, `tab`/`backtab`, `esc`, `backspace`) unless the owner explicitly asks for an insert-mode change.

## Constitutional Laws & Single-System Model

**Top priority across ALL o-family repositories (`mabuchii` and every `~/proj/o-*` / `ofam.dev/*` module). Breaking these laws or principles is never acceptable.**

1. **Complete Transparency:** Zero hidden concepts, zero hidden fields, zero hidden behavior. Every concept (`noun`, `page`, `verb`, `binding`, `setting`, `mode`, `field`) is a first-class inspectable record. Never introduce hiding or omission props (`FormHidden`, `Hidden`, `OmitFrom*`, `HideIn*`, `SkipIn*`, `InternalOnly`).
2. **The Enabling Principle:** Expose and enable possibilities; never impose arbitrary restrictions, read gates, or artificial read-only/immutable flags out of CRUD priors.
3. **Instances Are Data, Code Is Only the System (No Special Cases):** Keep Go code focused on generic engines, renderers, traits, and atomic actions. Express noun schemas, pages, views, bindings, themes, and settings as data loaded through one universal pipeline—built-in and user/MCP instances must follow the exact same path.
4. **Stop Looking for Limitations (Stop-and-Document Protocol):** If you think you hit a limitation, impossibility, or reason for a read-only/special-case exception, stop and document it for the owner instead of inventing a workaround or parallel bridge.
- **Single-System Mental Model & Universal `Property` Pipeline:** Every value on a record (including `id`, `kind`, timestamps, status flags, declared fields, extra fields, and relations) is an ordinary editable `Property` presented through one shared pipeline across Show, Edit forms, Index tables, and Settings. Never keep a frozen legacy renderer beside a new one.
- **Zero Special-Case Modal Wrappers:** Compose modals and overlays through the single reusable modal/view container rather than adding bespoke per-feature `*_modal.go` wrappers.
- **Opt-Out Settings for UI/Layout Changes:** Every UI or layout change must provide an opt-out setting in configuration (changing layout geometry or styling inside one shared renderer) rather than hardcoded branches.
- **No Magic Policy Numbers or Magic UI Strings (3-Bucket Rule, 2026-12-29):**
  1. **Policy numbers & behavioral knobs -> Settings or owning Noun Properties:** Never hardcode retry limits, concurrency caps, batch sizes, timeouts, polling intervals, or thresholds as Go constants without backing them by a `setting` or owning noun property (e.g., `queue.maxReady`, `queue.maxBatch`, `queue.maxRetries`, `queue.clashLimit`); Go holds only the fallback default.
  2. **Key hints, noun labels, icons, statuses -> Live Keymap / Catalog / Schema lookups:** Never hardcode key strings (`^r`, `ctrl+m`, `g ;`) or noun labels in UI rendering (`TestNoNewHardcodedUIKeyHints` enforces this statically).
  3. **Human UI copy & labels -> Data-driven Copy / Translations table (not Settings):** Keep `Settings` strictly for behavioral knobs; route user-facing prose/labels into data files rather than bloating Settings.

## Reviewer Mandate — Constitutional Laws, Principles & Package Ownership

Every reviewer—**release queue, PR review, arch review, bug-fix verdict, feature spec review, and multi-model review arena**—MUST actively audit every diff or spec for the violations below and emit **`REVISE`** (blocking) whenever any violation is found:

1. **Constitutional Laws (all 4):** Flag any hidden/omitted props (`Hidden`, `OmitFrom*`, `HideIn*`, `SkipIn*`, `InternalOnly`), artificial read-only/immutable CRUD restrictions, Go special cases for built-in instances that belong in data, or silent workarounds around perceived limitations instead of stopping to document them.
2. **Single-System, Data-From-Behavior & 3-Bucket Rule:** Flag parallel renderers, bespoke `*_modal.go` wrappers, behavioral policy hardcoded in Go instead of data/bindings/schemas, magic policy numbers lacking a backing `setting`/noun property, hardcoded UI key hints or noun labels, and UI/layout changes missing an opt-out setting.
3. **Strict Encapsulation & Dependency Boundaries:** Flag exported fields or struct embedding on stateful structs, cross-receiver private field access, raised `access_debt.json` counts, `pal.Focus` misuse, or boundary violations (`internal/archtest`).
4. **o-family Package Ownership — Blocking `REVISE` (Mandatory Pre-Approval Ownership Audit):** Every reviewer (release queue, PR review, arch review, bug-fix verdict, feature spec review, and multi-model review arena) MUST run this ownership check on **every** diff before approving:
   - Does the diff add or duplicate any of the following inside `mabuchii/internal/`?
     - Reusable TUI widgets (including tree/accordion), input modes (`mode:paste`), keymap (`when` eval, chord continuations), or presenter primitives -> belongs in **`ofam.dev/o-tui`** (`~/proj/o-tui`)
     - PTY muxing, VT100/TrueColor rendering, Kitty graphics/hyperlinks, or dirty-notification coalescing -> belongs in **`ofam.dev/o-term`** (`~/proj/o-term`)
     - Modal editing, Readline buffers, or paste/edit buffer mechanics -> belongs in **`ofam.dev/o-edit`** (`~/proj/o-edit`)
     - Agent harnesses (`claude`/`codex`/`gemini`/`antigravity`/`omp`/`pi`), transcripts (`Exchange.Finals`), CLI tool hook extension/JSON generators, or raw hook payload parsers -> belongs in **`ofam.dev/o-agentkit`** (`~/proj/o-agentkit`)
     - `termkeys` reserved terminal key catalog/live probing, audio/STT, sysmon/sysstats, dedup, rpcpipe, or shortcuts -> belongs in **`ofam.dev/o-hostkit`** (`~/proj/o-hostkit`)
     - Git operations or worktree helpers -> belongs in **`github.com/ofamtools/o-gitkit`** (`~/proj/o-gitkit`)
     - `webauth` (browser token/cookie auth & loopback URL retargeting), `webtls`, or Markdown/Mermaid web viewer fixes -> belongs in **`github.com/ofamtools/o-mdweb`** (`~/proj/o-mdweb`)
     - Generic Go AST architecture, encapsulation, boundary, or performance contract tests (`NoRegexCompileInFunctions`, `NoHotPathIOOrJSONInDraw`, etc.) -> belongs in **`ofam.dev/o-archtest`** (`~/proj/o-archtest`)
   - **If YES -> emit `REVISE` immediately** (blocking) and instruct the author to implement, test, and tag the change in the owning `~/proj/o-*` repo first (following all Constitutional Laws & principles), then bump the dependency in `mabuchii/go.mod`.

## UI & Data Hygiene

- **Zero raw JSON or internal IDs on user surfaces:** Never dump raw JSON blobs, unformatted maps, or opaque internal IDs onto TUI surfaces; render human-readable titles, typed values, badges, and formatted links instead.
- **Typed schema-driven forms:** Drive form fields, pickers, toggles, and validation from noun `Schema` property definitions (`bool` -> toggle badge, `enum` -> picker, `ref` -> record picker/link) rather than hand-coded per-kind form branches.
- **God-file gate (`TestNoGodFiles`):** `internal/archtest/architecture_test.go` enforces `< 1,000` lines for every non-test `.go` file under `cmd/` and `internal/`, with a zero-slack shrinking ceiling map for the few pre-existing files not yet split. Keep new and refactored files well under 900 lines and remove entries once split below 1,000.

## Agent & Q&A Logging Rules

- **Lane & pane graph wiring:** When creating or orchestrating lanes and spawning worker panes, always wire `lane.orchestratorPaneId`, `lane.paneId`, and `pane.laneId` (or pass `--lane-id` to `mabu pane spawn`) so root lanes, child lanes, and panes stay bidirectionally connected in the data graph.
- **Log informational owner Q&As:** Whenever the owner asks an informational question (wants an explanation/answer rather than code execution), record the Q&A pair under **My Questions** (`questionKind="my_question"`, `direction="from_user"`) via `mabu question ask` or `mabu record create --kind question` with a structured Markdown answer—this keeps Q&As searchable without triggering unread decision badges.

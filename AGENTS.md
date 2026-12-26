# bright — Agent Instructions

## What Bright Is For

**Bright keeps track of everything, so that it is easy to find things out later and easy to act on them.** Read `docs/purpose.md` before designing a feature: record it, link it, make it findable without knowing an ID, make it actionable where it is shown, let Bright do by itself what it can see, and keep the history.

## Build, Tag, Install & Release

Ship every completed code change in `bright` through the checks below, then the release steps, without leaving uncommitted or uninstalled work behind.

### Who tests what, and when

Owner's rule (2026-12-25): **no test suites until the feature is done. Finished features are merged into one test branch and tested together, once.** `~/bin/heavy` lets only a few checks run at a time, so each run that is not needed makes everybody wait.

| | While building | When you think it is done | Full gate |
|---|---|---|---|
| **Agent that builds** | compile, vet, the one test you are writing | tests of the packages you changed, once | never |
| **Orchestrator** | nothing | read the diff | once, on the test branch |

**If you build a feature:**
- While building: `go build` and `go vet` of the packages you edit, and `go test -run NAME` for the test you are writing.
- When done: one run, then read your own diff once with fresh eyes, commit and report. Do not merge, push, tag or install.
- Put all checks of one step into **one** `heavy` call. Each call waits for its own turn, so four calls wait four times:
  ```bash
  gofmt -l $(git diff --name-only --diff-filter=d origin/main -- '*.go')   # must print nothing
  GOWORK=off GOFLAGS=-trimpath ~/bin/heavy bash -c 'go vet <packages> && go test <packages> ./internal/archtest'
  ```
- Add `-race` for packages with concurrent work: `internal/daemon`, `internal/mux`, `internal/vt`, `internal/pipeline`, `internal/signals`, `internal/store`.
- Do not test main to compare. The tests that already fail there are in `scripts/known-failures.txt`.

**If you orchestrate:**
1. Read each finished diff. For changes to saving, deleting or locking, let a second agent read it too. Reading finds bad design and missed cases; only tests find that something far away broke. One does not replace the other.
2. `scripts/branch-clashes.sh BRANCH...` shows which branches clash. It merges in memory only.
3. Merge the finished branches into one test branch on the newest `origin/main` and run the full gate once: `scripts/gate.sh WORKTREE LOGDIR` (about 1 minute; it takes the heavy lock itself). It runs every test and lists only new failures, single tests over 10 seconds, and actions without a test.
4. If it fails, take one feature out and run it again until you know which one it was. Release the others together, as one version.
5. Keep `scripts/known-failures.txt` true: take out what is fixed. Never add a test to get a change through.
6. Put these rules into every brief that you write for an agent.

- A failure of the frame budget test (`TestTasksPageWithManyLanesStaysInsideTheFrameBudget`) on a busy machine says little: run it alone, next to the same test of the last release.
- GitHub Actions runs the full suite after each push, on Linux. The tests of `internal/app` run in 4 jobs beside the others, with the script of the gate (`scripts/app-tests.sh`), and one more job checks that every test ran once. It names the failures that are in the list and is red only for others.

### Release steps

1. **Checks:** as above.
2. **Update changelog & commit with explicit paths:** Prepend a concise entry (summary + 2–3 short 1-line bullets using `[[Key Term]]`, `` `setting.id` ``, and keybindings so important concepts pop like reference links) to `internal/buildinfo/changelog.json` for user-visible releases, then commit with explicit paths (`git add <files>`, never `git add -A`) and a concise commit message.
3. **Tag and push** using the next patch/minor semver tag (`git tag --sort=-v:refname | head -n 5`):
   ```bash
   git tag -a vX.Y.Z -m "vX.Y.Z: <concise summary>"
   git push origin main vX.Y.Z
   ```
4. **Build, Developer ID sign, verify, and atomically install** into `~/bin/bright` (from a clean detached worktree if the primary tree has unrelated WIP):
   ```bash
   VER="vX.Y.Z"
   COMMIT="$(git rev-parse --short HEAD)"
   BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
   CODESIGN_ID="$(security find-identity -v -p codesigning | awk -F'"' '/Developer ID Application:/ {print $2; exit}')"
   test -n "$CODESIGN_ID"
   STAGE="$HOME/bin/.bright.new.$$"
   HEAVY_CPUS=2 GOWORK=off GOFLAGS=-trimpath ~/bin/heavy go build \
     -ldflags "-s -w -X bright/internal/buildinfo.Version=$VER -X bright/internal/buildinfo.Commit=$COMMIT -X bright/internal/buildinfo.BuildDate=$BUILD_DATE" \
     -o "$STAGE" ./cmd/bright
   codesign --force --options runtime --timestamp --sign "$CODESIGN_ID" "$STAGE"
   codesign --verify --deep --strict --verbose=2 "$STAGE"
   mv -f "$STAGE" "$HOME/bin/bright"
   "$HOME/bin/bright" version --json
   ```
   (Done only when `~/bin/bright version --json` reports the new `vX.Y.Z` + commit SHA and `codesign --verify` passes.)
5. **Daemon & TUI reload:**
   - Never kill live panes during an upgrade. `bright daemon upgrade` performs a zero-loss in-place `syscall.Exec` handoff on `v0.3.7+` daemons (and refuses to stop older daemons that still have live panes).
   - Let the owner reload the TUI with `g U`.

## Repo Invariants & Gotchas

- **Strict encapsulation (`internal/archtest`):** Zero exported fields and zero struct embedding on registered stateful structs; zero cross-receiver private field access within a package. Registered structs, and any local struct they hold in a field, count as state even with no methods. `internal/archtest/access_debt.json` records the outside accesses that already existed: never raise a number; when you move access behind methods, lower it (the gate fails until you do).
- **UI & catalog gates (`internal/archtest`):** Keep `pal.Focus` exclusive to focus chrome (never reuse it for semantic or starred tokens); preserve 100% parity across Catalog, CLI, MCP, and Keymap bindings; keep zero keybinding clashes across modes.
- **Pages in packages:** A page under `internal/page/` implements `page.Page` and is registered in `newPageHost` (`internal/app/page_host.go`). It reads a `Snapshot`, changes state only in `Do`, and asks for everything else with an `Effect`. Build new pages this way; see `docs/designs/page-packages-design.md`.
- **File size caps:** Name Go files after their domain module; keep `internal/app/pages_pipe_data_cfg.go` under 650 lines and all non-test files well under 1,000 lines.
- **List star gutter:** Every list surface reserves the fixed 2-cell left star gutter (`drawStarGutter`: `"★ "` vs `"  "`) so starred and unstarred rows stay column-aligned.
- **Task `title` vs `body`:** Long/multi-line task text lives in `body` while `title` holds the ellipsized single-line label; unfocused/compact slots render `title`, focused/detail views and agent prompts use `TaskBody()`.
- **Never change existing keybindings without approval:** Do not change, override, or repurpose any existing keybinding (in `internal/catalog/bindings.go`, `internal/catalog/builtins.go`, `internal/page/*` `Keys`, or seeded `binding` records) without explicit owner discussion and approval first.
- **Keep insert mode & task-tree inline editing untouched by default:** Normal-mode features must stay strictly scoped to normal mode. Never modify insert-mode behavior or Tasks outliner inline editing (`enter`, `o`/`O`, `tab`/`backtab`, `esc`, `backspace`) unless the owner explicitly asks for an insert-mode change.

## Constitutional Laws & Single-System Model

- **Complete Transparency:** Zero hidden concepts, zero hidden fields, zero hidden behavior. Every concept (`noun`, `page`, `verb`, `binding`, `setting`, `mode`, `field`) is a first-class inspectable record. Never introduce hiding or omission props (`FormHidden`, `Hidden`, `OmitFrom*`, `HideIn*`, `SkipIn*`, `InternalOnly`).
- **Enabling Principle:** Expose and enable possibilities; never impose arbitrary restrictions, read gates, or artificial read-only/immutable flags out of CRUD priors. If you hit an apparent limitation, stop and document it for the owner instead of inventing a workaround.
- **Separate Data from Behavior:** Keep Go code focused on generic engines, renderers, and atomic actions. Express noun schemas, pages, views, bindings, themes, and settings as data loaded through one universal pipeline—built-in and user/MCP instances must follow the exact same path.
- **Universal `Property` Pipeline:** Every value on a record (including `id`, `kind`, timestamps, status flags, declared fields, extra fields, and relations) is an ordinary editable `Property` presented through one shared pipeline across Show, Edit forms, Index tables, and Settings.
- **Zero Special-Case Modal Wrappers:** Compose modals and overlays through the single reusable modal/view container rather than adding bespoke per-feature `*_modal.go` wrappers.

## UI & Data Hygiene

- **Zero raw JSON or internal IDs on user surfaces:** Never dump raw JSON blobs, unformatted maps, or opaque internal IDs onto TUI surfaces; render human-readable titles, typed values, badges, and formatted links instead.
- **Typed schema-driven forms:** Drive form fields, pickers, toggles, and validation from noun `Schema` property definitions (`bool` -> toggle badge, `enum` -> picker, `ref` -> record picker/link) rather than hand-coded per-kind form branches.
- **God-file gate (`TestNoGodFiles`):** `internal/archtest/architecture_test.go` enforces `< 1,000` lines for every non-test `.go` file under `cmd/` and `internal/`, with a zero-slack shrinking ceiling map for the few pre-existing files not yet split. Keep new and refactored files well under 900 lines and remove entries once split below 1,000.

## Agent & Q&A Logging Rules

- **Lane & pane graph wiring:** When creating or orchestrating lanes and spawning worker panes, always wire `lane.orchestratorPaneId`, `lane.paneId`, and `pane.laneId` (or pass `--lane-id` to `bright pane spawn`) so root lanes, child lanes, and panes stay bidirectionally connected in the data graph.
- **Log informational owner Q&As:** Whenever the owner asks an informational question (wants an explanation/answer rather than code execution), record the Q&A pair under **My Questions** (`questionKind="my_question"`, `direction="from_user"`) via `bright question ask` or `bright record create --kind question` with a structured Markdown answer—this keeps Q&As searchable without triggering unread decision badges.

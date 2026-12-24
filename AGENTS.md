# bright — Agent Instructions

## Build, Tag, Install & Release

Ship every completed code change in `bright` through the full release sequence without leaving uncommitted or uninstalled work behind:

1. **Verify serially** via `~/bin/heavy` with `GOWORK=off GOFLAGS=-trimpath`:
   ```bash
   git ls-files '*.go' | xargs -r gofmt -l   # must print nothing
   GOWORK=off GOFLAGS=-trimpath ~/bin/heavy go vet ./...
   GOWORK=off GOFLAGS=-trimpath ~/bin/heavy go test ./...
   ```
   Run `go test -race` on any modified concurrent packages (`internal/daemon`, `internal/mux`, `internal/vt`, `internal/pipeline`).
2. **Update changelog & commit with explicit paths:** Prepend a concise entry (summary + 2–4 plain bullets) to `internal/buildinfo/changelog.json` for user-visible releases, then commit with explicit paths (`git add <files>`, never `git add -A`) and a concise commit message.
3. **Tag and push** using the next patch/minor semver tag (`git tag --sort=-v:refname | head -n 5`):
   ```bash
   git tag -a vX.Y.Z -m "vX.Y.Z: <concise summary>"
   git push origin main vX.Y.Z
   ```
4. **Build, Developer ID sign, verify, and atomically install** into `~/bin/bright`:
   ```bash
   VER="vX.Y.Z"
   COMMIT="$(git rev-parse --short HEAD)"
   BUILD_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
   CODESIGN_ID="$(security find-identity -v -p codesigning | awk -F'"' '/Developer ID Application:/ {print $2; exit}')"
   test -n "$CODESIGN_ID"
   STAGE="$HOME/bin/.bright.new.$$"
   GOWORK=off GOFLAGS=-trimpath ~/bin/heavy go build \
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

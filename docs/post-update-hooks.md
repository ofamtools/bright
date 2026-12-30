# Automatic Versioned Post-Update Hooks & Pipeline Sync

When the Mabuchii daemon starts or completes an in-place upgrade (`mabu daemon upgrade`), it runs a non-blocking post-update pass in the background whenever the `daemon.post_update_hooks` setting is enabled (default: `true`).

## 1. Versioned Post-Update Hooks

### Hook Directories

The daemon scans up to three optional directories (missing directories are ignored cleanly):

1. `<repoRoot>/scripts/release/post-update/` (detected from stored `repo` records matching Mabuchii's remote, or walking upward from the working directory)
2. `~/.config/mabuchii/post-update/`
3. `~/.config/bright/post-update/` (compatibility fallback)

### Naming & Ordering Convention

Place executable files or `.sh` scripts whose filenames begin with a semantic version tag `vMAJOR.MINOR.PATCH`:

- `v0.3.228.sh`
- `v0.3.228-sync-pipelines.sh`
- `v0.3.229-migrate-index` (any executable file)

Rules:

- Scripts with `scriptVersion <= runningVersion` are eligible. On `"dev"` builds, versioned hooks are skipped unless explicitly forced in code/tests.
- Eligible scripts execute in deterministic `(semver, filename)` order, so jumping across multiple releases (for example `v0.3.225` to `v0.3.230`) applies every unapplied hook in sequence.
- `.sh` scripts run via `/bin/bash <path>`; other executable files run directly.
- Each script runs with a 60-second timeout and clean environment variables:
  - `MAB_VERSION` — running daemon version
  - `MAB_PREV_VERSION` — last daemon version recorded in the store (empty on first boot)
  - `MAB_DB` — active SQLite database path
  - `MAB_SOCKET` — active daemon Unix socket path
  - `MAB_REPO` — detected Mabuchii repo root (if any)

### Idempotent, Inspectable Tracking

Every executed hook is recorded transparently in SQLite as a first-class `context` record:

- **ID:** `post-update-hook-<sanitized-filename>`
- **Kind:** `context` with `contextKind: "post_update_hook"`
- **Tracked properties:** `hookName`, `version`, `appliedVersion`, `sha256`, `status` (`"passed"` or `"failed"`), `exitCode`, `output`, `ranAt`, `path`

If a hook already succeeded with the same `(hookName, sha256)`, subsequent startups skip it. If the script content changes (new SHA-256) or a previous run failed, it runs again. Failed hooks are recorded without crashing the daemon.

## 2. Automatic Hash-Gated `pipelines.json` Sync

When `<repoRoot>/scripts/release/pipelines.json` is present, the daemon computes its SHA-256 and compares it against `context:post-update-pipelines-sync`.

- If the hash matches the last passed sync, it is skipped.
- If the file is new or changed, the daemon runs the same non-destructive hash-gated sync as `mabu pipeline read_file --path scripts/release/pipelines.json --sync`:
  - Missing pipelines, steps, queues, nouns, and tags are added.
  - Unmodified records update to match the file.
  - Any hand-edited pipeline, step, or queue stays untouched.
  - Empty pipeline `cwd` and queue `repoId` fields are filled from the detected repo.

## 3. Post-Update Event Emission

When a daemon version change is detected, hooks run, or `pipelines.json` syncs, the daemon emits a `daemon.post_update` event to the SQLite event ledger (`events` table / `Store.Subscribe`) and broadcasts `daemon.post_update` to connected daemon subscribers.

## 4. Opt-Out Setting

Toggle **`Auto-Run Versioned Post-Update Hooks & Pipeline Sync`** (`daemon.post_update_hooks`, default `true`, category `pipelines`, shown on System and Releases pages) to `false` to disable both automatic versioned hooks and automatic `pipelines.json` sync.

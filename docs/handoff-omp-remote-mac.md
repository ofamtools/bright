# Handoff: Set Up `bright` with `omp` for Everything on Another Mac

Paste this entire handoff into `omp` on the target Mac (or run the commands directly in `zsh`).

---

## Goal
Install the signed `bright` binary on `$PATH`, verify `omp` + `git` + `gh`, configure all built-in `bright` pipelines and defaults to use `omp` (zero `agy`/`claude`/`codex` required), and verify the detached daemon + pipeline runner work end-to-end.

---

## Step 1 — Install `bright` on `$PATH`
1. Copy the signed `darwin/arm64` `bright` binary to `~/bin/bright` (or `/usr/local/bin/bright`):
   ```sh
   mkdir -p ~/bin
   cp /path/to/bright ~/bin/bright
   chmod +x ~/bin/bright
   # Only needed if transferred via browser/AirDrop (macOS quarantine):
   xattr -d com.apple.quarantine ~/bin/bright 2>/dev/null || true
   ```
2. Confirm `bright` is on `$PATH` (required because pipeline agent steps invoke `bright pipeline complete_step`, `bright worktree register`, and `bright pipeline report_artifact`):
   ```sh
   which bright
   bright version
   ```
   If `~/bin` is not in `$PATH`, add `export PATH="$HOME/bin:$PATH"` to `~/.zshrc` and reload.

---

## Step 2 — Verify Prerequisites (`omp`, `git`, `gh`)
Run:
```sh
which omp git gh
omp --version
gh auth status
bright about --json
```
Check that:
- `bright about --json` lists `"id": "omp"` with `"installed": true`.
- `omp` is authenticated and can answer a quick prompt (`omp -p "reply with OK"`).
- `gh auth status` is logged in (only needed if you attach `step-pr-create` / `step-pr-babysit`).

---

## Step 3 — Switch Every `bright` Pipeline Step & Default to `omp`
First run seeds `~/.local/share/bright/bright.db` automatically. Run these commands to point every built-in agent step and the default harness to `omp`:

```sh
# 1. Default harness setting
bright record set --kind setting --id agent.default_harness --key value --value omp

# 2. Switch all 4 agent steps in the 7-Step TDD pipeline to omp
bright record set --kind step --id step-tdd-s1-spec   --key harness --value omp
bright record set --kind step --id step-tdd-s2-tdd    --key harness --value omp
bright record set --kind step --id step-tdd-s3-impl   --key harness --value omp
bright record set --kind step --id step-tdd-s6-review --key harness --value omp

# 3. Switch the Quick Delegate pipeline agent step to omp
bright record set --kind step --id step-del-d2-agent  --key harness --value omp
```

### Optional: Adapt `s4-gate` Shell Step for Non-Go Repos
By default, `step-tdd-s4-gate` runs `go vet ./... && go test -count=1 ./internal/archtest ./internal/keymap ./internal/render`.
If this Mac works on a different stack (Node/TS/Python/Rust/etc.), update its command:
```sh
bright record set --kind step --id step-tdd-s4-gate --key command --value "<your test command, e.g. npm test>"
```

---

## Step 4 — Verify Daemon & Pipeline Wiring
```sh
# Start detached daemon (keeps panes & pipelines alive across TUI restarts)
bright daemon start
bright daemon status

# Confirm all pipeline steps now point to omp
bright record list --kind step --json | jq '.data[] | select(.props.stepKind=="agent") | {id, name: .props.name, harness: .props.harness}'
```
Expected: every `agent` step shows `"harness": "omp"`.

---

## Step 5 — Launch `bright` & First Pipeline Run
1. Launch the TUI:
   ```sh
   bright
   ```
   With `agent.default_harness=omp`, the Feed composer automatically defaults to `omp-auto`, and new tasks, panes, turns, PR reviews, schedules, and empty-harness pipeline steps all default to `omp`.
2. **Create a task with repo `cwd`:**
   ```sh
   bright task create --title "Smoke test omp pipeline" --cwd /path/to/your/repo
   ```
3. **Run a pipeline:** On `[4] Tasks`, focus the task and press `p` → select **`Delegate to Agent (Quick)`** or **`OFAM 7-Step TDD & Hill-Climbing Pipeline`**.
   - Press `v` on `[5] Pipelines` to jump into the live `omp` pane.
   - Press `a` on `[5] Pipelines` to approve QA gates (`s5-qa`) or advance manually.
   - Press `ctrl+q` to detach the TUI without killing running `omp` panes or pipelines.

---

## Optional: Per-Stage `omp` Models / Presets
Pipeline steps load full `harness` records from SQLite (including `interactiveArgs`), so you can create specialized `omp` harnesses and assign them to individual steps:
```sh
bright record create --kind harness --id omp-plan --title "OMP Plan" --props '{"binary":"omp","interactiveArgs":"--preset plan"}'
bright record set --kind step --id step-tdd-s1-spec --key harness --value omp-plan
```

---

## Notes
- **Zero `agy` / `claude` / `codex` required:** Once Step 3 runs, every default and every built-in pipeline step uses `omp`.
- **Safe delete & confirmation:** Pressing `d` opens a confirmation dialog (`Cancel` focused by default, `y` to confirm) and **archives** records instead of hard-deleting them (press `u` to undo or `:record.restore` anytime).

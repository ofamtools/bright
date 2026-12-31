// Package ciwatch periodically inspects GitHub Actions CI runs and spawns
// idempotent auto-fix lanes and agent panes when the latest completed run fails.
package ciwatch

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// Setting IDs and built-in schedule ID backed by internal/store/builtin_records/ci_watchdog.json.
const (
	SettingEnabled        = "ci.watchdog_enabled"
	SettingAutoFix        = "ci.watchdog_auto_fix"
	SettingWorkflow       = "ci.watchdog_workflow"
	SettingIntervalSec    = "ci.watchdog_interval_sec"
	SettingMaxActiveFixes = "ci.watchdog_max_active_fixes"
	SettingHarness        = "ci.watchdog_harness"
	ScheduleID            = "sched-ci-watchdog"

	defaultWorkflow       = "CI"
	defaultIntervalSec    = 900
	defaultMaxActiveFixes = 1
	defaultRunListLimit   = 25
	maxFailureLogLines    = 60
	maxFailureLogChars    = 4000
)

// GHRunner executes a gh CLI invocation inside dir and returns stdout.
type GHRunner interface {
	Run(ctx context.Context, dir string, args ...string) ([]byte, error)
}

// GHRunnerFunc adapts a plain function to GHRunner.
type GHRunnerFunc func(ctx context.Context, dir string, args ...string) ([]byte, error)

// Run invokes the wrapped function.
func (f GHRunnerFunc) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return f(ctx, dir, args...)
}

// SpawnFunc invokes pane.spawn (via Dispatcher) and returns the spawned pane record.
type SpawnFunc func(ctx context.Context, args map[string]any) (domain.Record, error)

// CheckOptions configures a single CI watchdog check (methodless DTO).
type CheckOptions struct {
	RepoID   string
	Workflow string
	DryRun   bool
}

// WorkflowRun models one GitHub Actions workflow run from `gh run list --json`.
type WorkflowRun struct {
	DatabaseID   int64  `json:"databaseId"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	HeadBranch   string `json:"headBranch"`
	HeadSHA      string `json:"headSha"`
	DisplayTitle string `json:"displayTitle"`
	CreatedAt    string `json:"createdAt"`
	URL          string `json:"url"`
}

// FailedJob summarizes a single failed GitHub Actions job and its failing steps.
type FailedJob struct {
	Name        string   `json:"name"`
	Conclusion  string   `json:"conclusion"`
	URL         string   `json:"url,omitempty"`
	FailedSteps []string `json:"failedSteps,omitempty"`
}

// CheckResult reports the outcome of one CI watchdog check (methodless DTO).
type CheckResult struct {
	Status      string       `json:"status"`
	RepoID      string       `json:"repoId,omitempty"`
	RepoDir     string       `json:"repoDir,omitempty"`
	Workflow    string       `json:"workflow"`
	Run         *WorkflowRun `json:"run,omitempty"`
	FailedJobs  []FailedJob  `json:"failedJobs,omitempty"`
	FailureTail string       `json:"failureTail,omitempty"`
	Spawned     bool         `json:"spawned"`
	Skipped     bool         `json:"skipped,omitempty"`
	SkipReason  string       `json:"skipReason,omitempty"`
	LaneID      string       `json:"laneId,omitempty"`
	PaneID      string       `json:"paneId,omitempty"`
	ActiveFixes int          `json:"activeFixes,omitempty"`
}

// Watcher inspects GitHub Actions CI status and spawns idempotent auto-fix agents.
// Strictly encapsulated: zero exported fields.
type Watcher struct {
	mu    sync.Mutex
	store *store.Store
	mux   mux.Backend
	gh    GHRunner
	spawn SpawnFunc
}

// NewWatcher creates a strictly encapsulated CI Watcher.
func NewWatcher(st *store.Store, m mux.Backend, gh GHRunner, spawn SpawnFunc) *Watcher {
	return &Watcher{store: st, mux: m, gh: gh, spawn: spawn}
}

// SetGHRunner swaps the gh runner implementation (useful for deterministic tests).
func (w *Watcher) SetGHRunner(gh GHRunner) {
	w.mu.Lock()
	w.gh = gh
	w.mu.Unlock()
}

// Check inspects the latest completed non-cancelled GitHub Actions run for the
// configured workflow and spawns an idempotent auto-fix lane and agent pane if failing.
func (w *Watcher) Check(ctx context.Context, opts CheckOptions) (CheckResult, error) {
	if w.store == nil {
		return CheckResult{}, fmt.Errorf("ci watchdog: store is nil")
	}
	autoCtx := store.Automatic(ctx)
	w.syncScheduleInterval(autoCtx)

	workflow := cmp.Or(
		strings.TrimSpace(opts.Workflow),
		strings.TrimSpace(w.store.SettingString(autoCtx, SettingWorkflow, defaultWorkflow)),
		defaultWorkflow,
	)
	if !opts.DryRun && !w.store.SettingBool(autoCtx, SettingEnabled, true) {
		return CheckResult{Status: "disabled: ci.watchdog_enabled is false", Workflow: workflow, Skipped: true, SkipReason: "disabled"}, nil
	}

	repoRec, repoDir, defaultBranch, projectID, err := w.resolveRepo(autoCtx, strings.TrimSpace(opts.RepoID))
	if err != nil {
		return CheckResult{Workflow: workflow}, err
	}
	res := CheckResult{RepoID: repoRec.ID, RepoDir: repoDir, Workflow: workflow}

	runs, err := w.listRuns(ctx, repoDir, workflow)
	if err != nil {
		return res, err
	}
	latest, ok := selectLatestCompletedRun(runs, defaultBranch)
	if !ok {
		res.Status = fmt.Sprintf("ok: no completed %s runs found", workflow)
		return res, nil
	}
	runCopy := latest
	res.Run = &runCopy
	shortSHA := shortCommit(latest.HeadSHA)

	if strings.EqualFold(latest.Conclusion, "success") {
		res.Status = fmt.Sprintf("ok: CI green (%s %s)", latest.HeadBranch, shortSHA)
		return res, nil
	}
	if !isFailingConclusion(latest.Conclusion) {
		res.Status = fmt.Sprintf("ok: CI %s (%s %s)", strings.ToLower(strings.TrimSpace(latest.Conclusion)), latest.HeadBranch, shortSHA)
		return res, nil
	}

	runIDStr := strconv.FormatInt(latest.DatabaseID, 10)
	res.FailedJobs = w.fetchFailedJobs(ctx, repoDir, runIDStr)
	res.FailureTail = w.fetchFailureTail(ctx, repoDir, runIDStr)

	existingLane, activeFixes := w.inspectFixLanes(autoCtx, runIDStr, latest.HeadSHA)
	res.ActiveFixes = activeFixes
	if existingLane.ID != "" {
		res.Skipped, res.SkipReason = true, "already_tracked"
		res.LaneID, res.PaneID = existingLane.ID, strings.TrimSpace(existingLane.StringProp("paneId"))
		res.Status = fmt.Sprintf("failing: run %s (%s %s) — fix already active (%s)", runIDStr, latest.HeadBranch, shortSHA, existingLane.ID)
		return res, nil
	}
	maxActive := w.store.SettingInt(autoCtx, SettingMaxActiveFixes, defaultMaxActiveFixes)
	if maxActive > 0 && activeFixes >= maxActive {
		res.Skipped, res.SkipReason = true, "max_active_fixes"
		res.Status = fmt.Sprintf("failing: run %s (%s %s) — active fix limit reached (%d/%d)", runIDStr, latest.HeadBranch, shortSHA, activeFixes, maxActive)
		return res, nil
	}
	if opts.DryRun {
		res.Skipped, res.SkipReason = true, "dry_run"
		res.Status = fmt.Sprintf("failing: run %s (%s %s) — dry run, not spawning", runIDStr, latest.HeadBranch, shortSHA)
		return res, nil
	}
	if !w.store.SettingBool(autoCtx, SettingAutoFix, true) {
		res.Skipped, res.SkipReason = true, "auto_fix_disabled"
		res.Status = fmt.Sprintf("failing: run %s (%s %s) — auto-fix disabled", runIDStr, latest.HeadBranch, shortSHA)
		return res, nil
	}

	laneTitle := fmt.Sprintf("Fix CI: %s (%s)", latest.HeadBranch, shortSHA)
	laneProps := map[string]any{
		"title": laneTitle, "laneStatus": "running", "feature": "ci-watchdog",
		"ciRunId": runIDStr, "ciHeadSha": latest.HeadSHA, "summary": buildLaneSummary(latest, res.FailedJobs),
	}
	if projectID != "" {
		laneProps["projectId"] = projectID
	}
	laneRec, err := w.store.Create(autoCtx, "lane", "", laneProps)
	if err != nil {
		return res, fmt.Errorf("create CI fix lane: %w", err)
	}
	if repoRec.ID != "" {
		_, _ = w.store.Relate(autoCtx, laneRec.Ref(), "fixes_ci_in", repoRec.Ref(), nil)
	}

	spawnArgs := map[string]any{
		"title": laneTitle, "laneId": laneRec.ID, "cwd": repoDir,
		"prompt": BuildFixPrompt(latest, res.FailedJobs, res.FailureTail, repoDir, workflow),
	}
	if projectID != "" {
		spawnArgs["projectId"] = projectID
	}
	if harness := strings.TrimSpace(w.store.SettingString(autoCtx, SettingHarness, "auto")); harness != "" && !strings.EqualFold(harness, "auto") {
		spawnArgs["harness"] = harness
	}

	var paneRec domain.Record
	if w.spawn != nil {
		paneRec, err = w.spawn(autoCtx, spawnArgs)
		if err != nil {
			_, _ = w.store.Patch(autoCtx, laneRec.Ref(), map[string]any{"laneStatus": "cancelled", "summary": "Auto-fix pane spawn failed: " + err.Error()})
			return res, fmt.Errorf("spawn CI fix pane: %w", err)
		}
		if paneRec.ID != "" {
			_, _ = w.store.Patch(autoCtx, laneRec.Ref(), map[string]any{"paneId": paneRec.ID})
		}
	}

	res.Spawned, res.LaneID, res.PaneID, res.ActiveFixes = true, laneRec.ID, paneRec.ID, activeFixes+1
	res.Status = fmt.Sprintf("failing: run %s (%s %s) — spawned fix lane %s", runIDStr, latest.HeadBranch, shortSHA, laneRec.ID)
	return res, nil
}

func (w *Watcher) syncScheduleInterval(ctx context.Context) {
	intervalSec := max(60, w.store.SettingInt(ctx, SettingIntervalSec, defaultIntervalSec))
	if sc, err := w.store.Get(ctx, domain.Ref{Kind: "schedule", ID: ScheduleID}); err == nil && sc.IntProp("everySeconds") != intervalSec {
		_, _ = w.store.Patch(ctx, sc.Ref(), map[string]any{"everySeconds": intervalSec})
	}
}

func (w *Watcher) resolveRepo(ctx context.Context, repoID string) (domain.Record, string, string, string, error) {
	if repoID != "" {
		rec, err := w.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID})
		if err != nil {
			return domain.Record{}, "", "", "", fmt.Errorf("repo %q not found: %w", repoID, err)
		}
		dir := cmp.Or(strings.TrimSpace(domain.ResolveCwd(rec.StringProp("path"))), w.fallbackDir(ctx))
		return rec, dir, cmp.Or(strings.TrimSpace(rec.StringProp("defaultBranch")), "main"), w.repoProjectID(ctx, rec), nil
	}
	cfgCwd := strings.TrimSpace(domain.ResolveCwd(w.store.SettingString(ctx, domain.GHCwdSetting, "")))
	cwd, _ := os.Getwd()
	if repos, err := w.store.List(ctx, domain.Query{Kind: "repo", Limit: 100}); err == nil {
		var firstActive domain.Record
		for _, r := range repos {
			if r.BoolProp("archived") || strings.EqualFold(r.StringProp("status"), "archived") {
				continue
			}
			p := strings.TrimSpace(domain.ResolveCwd(r.StringProp("path")))
			if p == "" {
				continue
			}
			if firstActive.ID == "" {
				firstActive = r
			}
			if (cfgCwd != "" && p == cfgCwd) || (cwd != "" && p == cwd) {
				return r, p, cmp.Or(strings.TrimSpace(r.StringProp("defaultBranch")), "main"), w.repoProjectID(ctx, r), nil
			}
		}
		if firstActive.ID != "" {
			p := strings.TrimSpace(domain.ResolveCwd(firstActive.StringProp("path")))
			return firstActive, p, cmp.Or(strings.TrimSpace(firstActive.StringProp("defaultBranch")), "main"), w.repoProjectID(ctx, firstActive), nil
		}
	}
	return domain.Record{}, w.fallbackDir(ctx), "main", "", nil
}

func (w *Watcher) fallbackDir(ctx context.Context) string {
	if cfg := strings.TrimSpace(domain.ResolveCwd(w.store.SettingString(ctx, domain.GHCwdSetting, ""))); cfg != "" {
		return cfg
	}
	cwd, _ := os.Getwd()
	return cwd
}

func (w *Watcher) repoProjectID(ctx context.Context, repo domain.Record) string {
	if pid := strings.TrimSpace(repo.StringProp("projectId")); pid != "" {
		return pid
	}
	if repo.ID == "" {
		return ""
	}
	rels, err := w.store.Related(ctx, repo.Ref(), "")
	if err != nil {
		return ""
	}
	for _, r := range rels {
		if r.From.Kind == "project" && r.From.ID != "" {
			return r.From.ID
		}
		if r.To.Kind == "project" && r.To.ID != "" {
			return r.To.ID
		}
	}
	return ""
}

func (w *Watcher) runGH(ctx context.Context, dir string, args ...string) ([]byte, error) {
	w.mu.Lock()
	runner := w.gh
	w.mu.Unlock()
	if runner == nil {
		return nil, fmt.Errorf("gh runner is not configured")
	}
	return runner.Run(ctx, dir, args...)
}

func (w *Watcher) listRuns(ctx context.Context, dir, workflow string) ([]WorkflowRun, error) {
	out, err := w.runGH(ctx, dir, "run", "list", "--workflow", workflow, "--limit", strconv.Itoa(defaultRunListLimit),
		"--json", "databaseId,status,conclusion,headBranch,headSha,displayTitle,createdAt,url")
	if err != nil {
		return nil, fmt.Errorf("gh run list (%s): %w", workflow, err)
	}
	var runs []WorkflowRun
	if err := json.Unmarshal(out, &runs); err != nil {
		return nil, fmt.Errorf("parse gh run list JSON: %w", err)
	}
	return runs, nil
}

func (w *Watcher) fetchFailedJobs(ctx context.Context, dir, runID string) []FailedJob {
	out, err := w.runGH(ctx, dir, "run", "view", runID, "--json", "jobs")
	if err != nil || len(out) == 0 {
		return nil
	}
	return parseFailedJobs(out)
}

func (w *Watcher) fetchFailureTail(ctx context.Context, dir, runID string) string {
	out, err := w.runGH(ctx, dir, "run", "view", runID, "--log-failed")
	if err != nil || len(out) == 0 {
		return ""
	}
	return extractFailureTail(string(out))
}

func (w *Watcher) inspectFixLanes(ctx context.Context, runID, headSHA string) (existing domain.Record, activeFixes int) {
	lanes, err := w.store.List(ctx, domain.Query{Kind: "lane", Limit: 500})
	if err != nil {
		return domain.Record{}, 0
	}
	alive := w.alivePaneMap(ctx)
	for _, ln := range lanes {
		if ln.BoolProp("archived") {
			continue
		}
		lnRunID, lnSHA := strings.TrimSpace(ln.StringProp("ciRunId")), strings.TrimSpace(ln.StringProp("ciHeadSha"))
		if lnRunID == "" && lnSHA == "" {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(ln.StringProp("laneStatus")))
		if st == "cancelled" {
			continue
		}
		if existing.ID == "" && (lnRunID == runID || (headSHA != "" && lnSHA == headSHA)) {
			existing = ln
		}
		if isLaneFixActive(ln, st, alive) {
			activeFixes++
		}
	}
	return existing, activeFixes
}

func (w *Watcher) alivePaneMap(ctx context.Context) map[string]bool {
	alive := map[string]bool{}
	if w.mux != nil {
		for _, p := range w.mux.List() {
			if p.Alive {
				alive[p.ID] = true
			}
		}
		return alive
	}
	panes, err := w.store.List(ctx, domain.Query{Kind: "pane", Limit: 500})
	if err != nil {
		return alive
	}
	for _, p := range panes {
		if p.BoolProp("archived") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(p.StringProp("runStatus"))) {
		case "exited", "done", "stopped", "closed", "failed", "archived":
			continue
		default:
			alive[p.ID] = true
		}
	}
	return alive
}

func isLaneFixActive(ln domain.Record, status string, alive map[string]bool) bool {
	if status == "done" || status == "merged" || status == "cancelled" || status == "parked" {
		return false
	}
	if paneID := strings.TrimSpace(ln.StringProp("paneId")); paneID != "" {
		return alive[paneID]
	}
	return status == "running" || status == "planned"
}

func selectLatestCompletedRun(runs []WorkflowRun, defaultBranch string) (WorkflowRun, bool) {
	defaultBranch = cmp.Or(defaultBranch, "main")
	var candidates []WorkflowRun
	for _, r := range runs {
		if !strings.EqualFold(strings.TrimSpace(r.Status), "completed") {
			continue
		}
		conclusion := strings.ToLower(strings.TrimSpace(r.Conclusion))
		if conclusion == "" || conclusion == "cancelled" || conclusion == "skipped" || conclusion == "neutral" || conclusion == "stale" {
			continue
		}
		branch := strings.TrimSpace(r.HeadBranch)
		if branch != defaultBranch && branch != "main" && !isReleaseTag(branch) {
			continue
		}
		candidates = append(candidates, r)
	}
	if len(candidates) == 0 {
		return WorkflowRun{}, false
	}
	slices.SortStableFunc(candidates, func(a, b WorkflowRun) int {
		ta, errA := time.Parse(time.RFC3339, a.CreatedAt)
		tb, errB := time.Parse(time.RFC3339, b.CreatedAt)
		if errA == nil && errB == nil && !ta.Equal(tb) {
			if ta.After(tb) {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.DatabaseID, a.DatabaseID)
	})
	return candidates[0], true
}

func isReleaseTag(branch string) bool {
	return len(branch) >= 2 && branch[0] == 'v' && branch[1] >= '0' && branch[1] <= '9'
}

func isFailingConclusion(conclusion string) bool {
	switch strings.ToLower(strings.TrimSpace(conclusion)) {
	case "failure", "timed_out", "startup_failure":
		return true
	default:
		return false
	}
}

func shortCommit(sha string) string {
	if sha = strings.TrimSpace(sha); len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func parseFailedJobs(raw []byte) []FailedJob {
	var payload struct {
		Jobs []struct {
			Name, Conclusion, URL string
			Steps                 []struct{ Name, Conclusion string }
		} `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	var out []FailedJob
	for _, j := range payload.Jobs {
		if !isFailingConclusion(j.Conclusion) {
			continue
		}
		fj := FailedJob{Name: j.Name, Conclusion: j.Conclusion, URL: j.URL}
		for _, s := range j.Steps {
			if isFailingConclusion(s.Conclusion) {
				fj.FailedSteps = append(fj.FailedSteps, s.Name)
			}
		}
		out = append(out, fj)
	}
	return out
}

func extractFailureTail(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var picked []string
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || !isHighSignalFailureLine(trimmed) {
			continue
		}
		picked = append(picked, trimmed)
		for j := i + 1; j < len(lines) && j <= i+2; j++ {
			if next := strings.TrimSpace(lines[j]); next != "" && !isHighSignalFailureLine(next) {
				picked = append(picked, next)
			}
		}
	}
	if len(picked) == 0 {
		for _, line := range lines {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				picked = append(picked, trimmed)
			}
		}
	}
	if len(picked) > maxFailureLogLines {
		picked = picked[len(picked)-maxFailureLogLines:]
	}
	joined := strings.Join(picked, "\n")
	if len(joined) > maxFailureLogChars {
		joined = joined[len(joined)-maxFailureLogChars:]
	}
	return strings.TrimSpace(joined)
}

func isHighSignalFailureLine(line string) bool {
	for _, needle := range []string{"--- FAIL:", "FAIL\t", "panic:", "fatal error:", "Error:", "error:", "build failed", "[build failed]"} {
		if strings.Contains(line, needle) {
			return true
		}
	}
	return false
}

func buildLaneSummary(run WorkflowRun, jobs []FailedJob) string {
	var names []string
	for _, j := range jobs {
		names = append(names, j.Name)
	}
	if len(names) > 0 {
		return fmt.Sprintf("CI run %d (%s %s) failed: %s", run.DatabaseID, run.HeadBranch, shortCommit(run.HeadSHA), strings.Join(names, ", "))
	}
	return fmt.Sprintf("CI run %d (%s %s) failed", run.DatabaseID, run.HeadBranch, shortCommit(run.HeadSHA))
}

// BuildFixPrompt constructs a self-contained prompt for the auto-fix agent pane.
func BuildFixPrompt(run WorkflowRun, jobs []FailedJob, failureTail, repoDir, workflow string) string {
	shortSHA := shortCommit(run.HeadSHA)
	var b strings.Builder
	fmt.Fprintf(&b, "GitHub Actions workflow %q failed on `%s` (%s).\n\n", workflow, run.HeadBranch, shortSHA)
	fmt.Fprintf(&b, "- **Run ID:** %d\n- **Branch/Tag:** %s\n- **Commit:** %s\n", run.DatabaseID, run.HeadBranch, run.HeadSHA)
	if run.DisplayTitle != "" {
		fmt.Fprintf(&b, "- **Title:** %s\n", run.DisplayTitle)
	}
	if run.URL != "" {
		fmt.Fprintf(&b, "- **URL:** %s\n", run.URL)
	}
	if repoDir != "" {
		fmt.Fprintf(&b, "- **Repo:** %s\n", repoDir)
	}
	if len(jobs) > 0 {
		b.WriteString("\n### Failed Jobs\n")
		for _, j := range jobs {
			if len(j.FailedSteps) > 0 {
				fmt.Fprintf(&b, "- **%s** (%s) — failed steps: %s\n", j.Name, j.Conclusion, strings.Join(j.FailedSteps, ", "))
			} else {
				fmt.Fprintf(&b, "- **%s** (%s)\n", j.Name, j.Conclusion)
			}
		}
	}
	if strings.TrimSpace(failureTail) != "" {
		fmt.Fprintf(&b, "\n### Failure Log Excerpt\n```\n%s\n```\n", strings.TrimSpace(failureTail))
	}
	fmt.Fprintf(&b, `
### Instructions
1. Inspect the failing jobs and full logs with `+"`gh run view %d --log-failed`"+` if you need more detail.
2. Create an isolated git worktree off latest `+"`origin/main`"+`:
   `+"`git fetch origin && git worktree add ../fix-ci-%s -b fix/ci-%s origin/main`"+`
3. Fix the root causes cleanly in that worktree. Follow every rule in `+"`AGENTS.md`"+`:
   - Obey all 4 Constitutional Laws, the Single-System Mental Model, the 3-Bucket Rule, strict encapsulation (`+"`access_debt.json`"+`), and `+"`ofam.dev/*`"+` package ownership.
   - NEVER add failing tests to `+"`known-failures.txt`"+` and NEVER raise ceilings, ratchets, or debt limits to mask a failure.
4. Run `+"`gofmt`"+` on touched files and verify ONLY the exact failing packages/tests (plus `+"`./internal/archtest`"+` if structural files changed) in one `+"`~/bin/heavy`"+` call.
5. Read your full `+"`git diff`"+` once, commit cleanly, write a concise handoff file outside the repo, and hand in via:
   `+"`mabu queue add --title \"Fix CI (%s)\" --text \"...\" --handoff /tmp/handoff-fix-ci-%s.md`"+`
6. Do NOT merge into `+"`main`"+`, push `+"`main`"+`, tag, sign, or install yourself.
`, run.DatabaseID, shortSHA, shortSHA, shortSHA, shortSHA)
	return b.String()
}

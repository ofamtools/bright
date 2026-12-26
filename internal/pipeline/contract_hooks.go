package pipeline

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

const (
	// DefaultLoopBackMaxRetries is the default retry bound for a step's loopBackTo loop.
	DefaultLoopBackMaxRetries = domain.UsualGoBacks
	// HardCapLoopBackMaxRetries is the absolute ceiling for loopBackTo retries to guarantee termination.
	HardCapLoopBackMaxRetries = domain.MostGoBacks
)

// GitRunner executes a git command inside cwd and returns what it prints. When it fails, that
// includes the reason that git or a hook gave.
type GitRunner func(ctx context.Context, cwd string, args ...string) (string, error)

type indexKey struct{}

// withIndex has git work with another index file than that of the worktree.
func withIndex(ctx context.Context, file string) context.Context {
	return context.WithValue(ctx, indexKey{}, file)
}

type startedKey struct{}

// whenStarted tells which process git is, as soon as it runs.
func whenStarted(ctx context.Context, tell func(pid int)) context.Context {
	return context.WithValue(ctx, startedKey{}, tell)
}

// gitGrace is how long git and its hooks have to clean up when they are to stop.
const gitGrace = 5 * time.Second

func defaultGitRunner(ctx context.Context, cwd string, args ...string) (string, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return "", nil
	}
	fullArgs := append([]string{"-C", cwd}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	if index, ok := ctx.Value(indexKey{}).(string); ok {
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+index)
	}
	// Git is asked to stop, not killed, so that it takes its lock files away. Its hooks are too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = gitGrace
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Start()
	if err == nil {
		if tell, ok := ctx.Value(startedKey{}).(func(int)); ok {
			tell(cmd.Process.Pid)
		}
		err = cmd.Wait()
	}
	if ctx.Err() != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // a hook that does not listen
	}
	if err != nil {
		return strings.TrimSpace(stdout.String() + "\n" + stderr.String()), err
	}
	return stdout.String(), nil
}

func normalizeLockedFiles(lockedFiles []string) []string {
	if len(lockedFiles) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(lockedFiles))
	out := make([]string, 0, len(lockedFiles))
	for _, raw := range lockedFiles {
		cleaned := strings.TrimSpace(raw)
		if cleaned == "" {
			continue
		}
		cleaned = filepath.ToSlash(filepath.Clean(cleaned))
		if seen[cleaned] {
			continue
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	slices.Sort(out)
	return out
}

func hashLockedFiles(cwd string, lockedFiles []string) (overall string, perFile map[string]string, norm []string, err error) {
	norm = normalizeLockedFiles(lockedFiles)
	if len(norm) == 0 {
		return "", nil, nil, nil
	}
	baseDir := domain.ResolveCwd(cwd)
	perFile = make(map[string]string, len(norm))
	top := sha256.New()
	for _, rel := range norm {
		full := filepath.FromSlash(rel)
		if !filepath.IsAbs(full) {
			full = filepath.Join(baseDir, full)
		}
		data, rerr := os.ReadFile(full)
		if rerr != nil {
			return "", nil, norm, fmt.Errorf("read locked contract file %q: %w", rel, rerr)
		}
		fh := sha256.Sum256(data)
		fileHex := hex.EncodeToString(fh[:])
		perFile[rel] = fileHex
		top.Write([]byte(rel))
		top.Write([]byte{0})
		top.Write([]byte(fileHex))
		top.Write([]byte{'\n'})
	}
	return hex.EncodeToString(top.Sum(nil)), perFile, norm, nil
}

// ComputeContractSHA hashes lockedFiles deterministically using SHA-256.
// File ordering and duplicate entries do not affect the resulting digest.
func ComputeContractSHA(cwd string, lockedFiles []string) (string, error) {
	sha, _, _, err := hashLockedFiles(cwd, lockedFiles)
	return sha, err
}

// VerifyContractSHA recomputes the SHA-256 digest of lockedFiles and fails fast
// with a clear mismatch error if any locked file was modified, missing, or unreadable.
func VerifyContractSHA(cwd, expectedSHA string, lockedFiles []string) error {
	expected := strings.ToLower(strings.TrimSpace(expectedSHA))
	norm := normalizeLockedFiles(lockedFiles)
	if expected == "" && len(norm) == 0 {
		return nil
	}
	if len(norm) == 0 {
		return fmt.Errorf("contract SHA mismatch: expected %s but lockedFiles is empty", expected)
	}
	actual, perFile, _, err := hashLockedFiles(cwd, norm)
	if err != nil {
		return fmt.Errorf("contract verification failed: %w", err)
	}
	if expected == "" {
		return fmt.Errorf("contract verification failed: expectedSHA is empty for locked files [%s] (actual=%s)", strings.Join(norm, ", "), actual)
	}
	if !strings.EqualFold(actual, expected) {
		details := make([]string, 0, len(norm))
		for _, f := range norm {
			h := perFile[f]
			if len(h) > 12 {
				h = h[:12]
			}
			details = append(details, fmt.Sprintf("%s=%s", f, h))
		}
		return fmt.Errorf("contract SHA mismatch: locked contract files altered (expected=%s actual=%s; files=[%s])", expected, actual, strings.Join(details, ", "))
	}
	return nil
}

// EffectiveLoopBackMaxRetries bounds a step's retry count to [1, HardCapLoopBackMaxRetries],
// defaulting to DefaultLoopBackMaxRetries (2) when unset or non-positive.
func EffectiveLoopBackMaxRetries(maxRetries int) int {
	if maxRetries <= 0 {
		return DefaultLoopBackMaxRetries
	}
	if maxRetries > HardCapLoopBackMaxRetries {
		return HardCapLoopBackMaxRetries
	}
	return maxRetries
}

// ResolveLoopBackTarget finds the target step index (<= currentIdx) matching target by ID or Name.
func ResolveLoopBackTarget(steps []StepSpec, currentIdx int, target string) (int, bool) {
	want := strings.TrimSpace(target)
	if want == "" || currentIdx < 0 || currentIdx >= len(steps) {
		return -1, false
	}
	for i := 0; i <= currentIdx; i++ {
		if strings.EqualFold(strings.TrimSpace(steps[i].ID), want) {
			return i, true
		}
	}
	for i := 0; i <= currentIdx; i++ {
		if strings.EqualFold(strings.TrimSpace(steps[i].Name), want) {
			return i, true
		}
	}
	return -1, false
}

// CheckCleanTree verifies `git status --porcelain` is empty in cwd before running a step.
// When runner is nil and BRIGHT_NO_EXEC=1 is set, it skips shelling out and succeeds cleanly.
func CheckCleanTree(ctx context.Context, cwd string, runner GitRunner) error {
	if runner == nil {
		if os.Getenv("BRIGHT_NO_EXEC") == "1" {
			return nil
		}
		runner = defaultGitRunner
	}
	out, err := runner(ctx, domain.ResolveCwd(cwd), "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("requireCleanTree: git status failed: %w", err)
	}
	if trimmed := strings.TrimSpace(out); trimmed != "" {
		return fmt.Errorf("requireCleanTree: working tree is not clean:\n%s", trimmed)
	}
	return nil
}

// CheckpointCommitMessage formats the structured checkpoint commit message for a pipeline step.
func CheckpointCommitMessage(runID, stepID, stepName string) string {
	label := cmp.Or(strings.TrimSpace(stepName), strings.TrimSpace(stepID), "step")
	return fmt.Sprintf("checkpoint(%s/%s): %s", strings.TrimSpace(runID), strings.TrimSpace(stepID), label)
}

// enrichStepsFromStore populates hook properties (loopBackTo, maxRetries, requireCleanTree,
// commitAfterStep, lockedFiles, contractSHA) from standalone kind="step" records when present.
func enrichStepsFromStore(ctx context.Context, st *store.Store, steps []StepSpec) []StepSpec {
	if st == nil || len(steps) == 0 {
		return steps
	}
	out := slices.Clone(steps)
	for i, sp := range out {
		if strings.TrimSpace(sp.ID) == "" {
			continue
		}
		rec, err := st.Get(ctx, domain.Ref{Kind: "step", ID: sp.ID})
		if err != nil {
			continue
		}
		if out[i].LoopBackTo == "" {
			out[i].LoopBackTo = strings.TrimSpace(rec.StringProp("loopBackTo"))
		}
		if out[i].MaxRetries == 0 {
			out[i].MaxRetries = rec.IntProp("maxRetries")
		}
		if !out[i].RequireCleanTree && rec.BoolProp("requireCleanTree") {
			out[i].RequireCleanTree = true
		}
		if !out[i].CommitAfterStep && rec.BoolProp("commitAfterStep") {
			out[i].CommitAfterStep = true
		}
		if len(out[i].LockedFiles) == 0 {
			out[i].LockedFiles = parseStringList(rec.Props["lockedFiles"])
		}
		if out[i].ContractSHA == "" {
			out[i].ContractSHA = strings.TrimSpace(rec.StringProp("contractSHA"))
		}
	}
	return out
}

func parseStringList(raw any) []string {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return normalizeLockedFiles(v)
	case []any:
		items := make([]string, 0, len(v))
		for _, elem := range v {
			if s := strings.TrimSpace(domain.FormatValue(elem)); s != "" {
				items = append(items, s)
			}
		}
		return normalizeLockedFiles(items)
	case string:
		parts := strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == '\n'
		})
		return normalizeLockedFiles(parts)
	default:
		return nil
	}
}

type contractGuard struct {
	pipeLockedFiles []string
	pipeContractSHA string
	gitRunner       GitRunner
	files           *runFiles
}

func newContractGuard(ctx context.Context, st *store.Store, pipeRec, runRec domain.Record, cwd string, steps []StepSpec, gitRunner GitRunner) (contractGuard, error) {
	files, err := newRunFiles(st, runRec.Ref(), steps, gitRunner)
	if err != nil {
		return contractGuard{}, err
	}
	cg := contractGuard{
		pipeLockedFiles: parseStringList(pipeRec.Props["lockedFiles"]),
		pipeContractSHA: strings.TrimSpace(pipeRec.StringProp("contractSHA")),
		gitRunner:       gitRunner,
		files:           files,
	}
	if len(cg.pipeLockedFiles) == 0 {
		return cg, nil
	}
	resolvedCwd := domain.ResolveCwd(cwd)
	if cg.pipeContractSHA == "" {
		computed, err := ComputeContractSHA(resolvedCwd, cg.pipeLockedFiles)
		if err != nil {
			return cg, err
		}
		cg.pipeContractSHA = computed
		if st != nil {
			_, _ = st.Patch(ctx, runRec.Ref(), map[string]any{"contractSHA": cg.pipeContractSHA})
		}
		return cg, nil
	}
	if err := VerifyContractSHA(resolvedCwd, cg.pipeContractSHA, cg.pipeLockedFiles); err != nil {
		return cg, err
	}
	return cg, nil
}

func (cg contractGuard) preStep(ctx context.Context, stepCwd string, step StepSpec) (stepLocked []string, stepSHA string, err error) {
	if err := cg.files.begin(ctx, stepCwd, step.CommitAfterStep); err != nil {
		return nil, "", err
	}
	if step.RequireCleanTree {
		if err := CheckCleanTree(ctx, stepCwd, cg.gitRunner); err != nil {
			return nil, "", err
		}
	}
	if len(cg.pipeLockedFiles) > 0 && cg.pipeContractSHA != "" {
		if err := VerifyContractSHA(stepCwd, cg.pipeContractSHA, cg.pipeLockedFiles); err != nil {
			return nil, "", err
		}
	}
	stepLocked = normalizeLockedFiles(step.LockedFiles)
	stepSHA = strings.TrimSpace(step.ContractSHA)
	if len(stepLocked) > 0 {
		if stepSHA != "" {
			if err := VerifyContractSHA(stepCwd, stepSHA, stepLocked); err != nil {
				return nil, "", err
			}
		} else {
			baseSHA, err := ComputeContractSHA(stepCwd, stepLocked)
			if err != nil {
				return nil, "", err
			}
			stepSHA = baseSHA
		}
	}
	return stepLocked, stepSHA, nil
}

// goesOn comes in place of preStep for a step that was at work already before a restart.
func (cg contractGuard) goesOn(ctx context.Context, stepCwd string, step StepSpec, w *atWork) (stepLocked []string, stepSHA string, err error) {
	locked, working := w.began()
	if err := cg.files.goesOn(ctx, stepCwd, working); err != nil {
		return nil, "", err
	}
	if err := cg.files.begin(ctx, stepCwd, false); err != nil {
		return nil, "", err
	}
	return normalizeLockedFiles(step.LockedFiles), locked, nil
}

// waits is told when a step waits for a person, and when it goes on.
func (cg contractGuard) waits(ctx context.Context, waiting bool) { cg.files.waits(ctx, waiting) }

// stepDone comes after every step, also after one that failed.
func (cg contractGuard) stepDone(ctx context.Context) error { return cg.files.end(ctx) }

func (cg contractGuard) postStep(ctx context.Context, stepCwd, nowCwd, runID string, step StepSpec, stepLocked []string, stepSHA string, log *StepResult, out string) (string, error) {
	if len(cg.pipeLockedFiles) > 0 && cg.pipeContractSHA != "" {
		if err := VerifyContractSHA(stepCwd, cg.pipeContractSHA, cg.pipeLockedFiles); err != nil {
			return "", err
		}
	}
	if len(stepLocked) > 0 && stepSHA != "" {
		if err := VerifyContractSHA(stepCwd, stepSHA, stepLocked); err != nil {
			return "", err
		}
	}
	if step.CommitAfterStep {
		msg := CheckpointCommitMessage(runID, step.ID, step.Name)
		cg.files.commitsFor(step.ID)
		committed, notes, err := cg.files.commit(ctx, stepCwd, nowCwd, msg)
		if err != nil {
			return "", err
		}
		if committed {
			log.AttemptLog = append(log.AttemptLog, "checkpoint: "+msg)
			if strings.TrimSpace(out) == "" {
				out = msg
			}
		}
		for _, note := range notes {
			log.AttemptLog = append(log.AttemptLog, note)
			out = strings.TrimSpace(out + "\n\n" + note)
		}
	}
	return out, nil
}

// tryStepLoopBack records a failed attempt and determines whether execution should loop back
// to an earlier step index bounded by EffectiveLoopBackMaxRetries.
func tryStepLoopBack(steps []StepSpec, idx int, stepErr error, memory *stepMemory, logs []StepResult, manifest *RunManifest) (targetIdx int, retryNum, limit int, ok bool) {
	targetIdx, found := ResolveLoopBackTarget(steps, idx, steps[idx].LoopBackTo)
	if !found {
		logs[idx].AttemptLog = append(logs[idx].AttemptLog, fmt.Sprintf("attempt %d: failed: %v", logs[idx].Attempts, stepErr))
		return -1, 0, 0, false
	}
	limit = EffectiveLoopBackMaxRetries(steps[idx].MaxRetries)
	key := strconv.Itoa(idx)
	if memory.Counts[key] >= limit {
		logs[idx].AttemptLog = append(logs[idx].AttemptLog,
			fmt.Sprintf("attempt %d: failed (maxRetries %d exhausted): %v", logs[idx].Attempts, limit, stepErr))
		return -1, memory.Counts[key], limit, false
	}
	if memory.Counts == nil {
		memory.Counts = map[string]int{}
	}
	memory.Counts[key]++
	retryNum = memory.Counts[key]
	logs[idx].AttemptLog = append(logs[idx].AttemptLog,
		fmt.Sprintf("attempt %d: failed (%v) -> loopBackTo %s (retry %d/%d)",
			logs[idx].Attempts, stepErr, steps[targetIdx].ID, retryNum, limit))
	for k := targetIdx; k <= idx; k++ {
		logs[k].Status = "pending"
		manifest.Steps[k].Status = "pending"
	}
	return targetIdx, retryNum, limit, true
}

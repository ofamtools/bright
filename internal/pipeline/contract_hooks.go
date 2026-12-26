package pipeline

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

const (
	// DefaultLoopBackMaxRetries is the default retry bound for a step's loopBackTo loop.
	DefaultLoopBackMaxRetries = domain.UsualGoBacks
	// HardCapLoopBackMaxRetries is the absolute ceiling for loopBackTo retries to guarantee termination.
	HardCapLoopBackMaxRetries = domain.MostGoBacks
)

// GitRunner executes a git command inside cwd and returns its combined output.
type GitRunner func(ctx context.Context, cwd string, args ...string) (string, error)

func defaultGitRunner(ctx context.Context, cwd string, args ...string) (string, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return "", nil
	}
	fullArgs := append([]string{"-C", cwd}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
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

// CheckpointCommit stages and commits pending changes after a step succeeds using a structured
// checkpoint message. If the working tree is clean (or BRIGHT_NO_EXEC=1 with default runner),
// it returns (false, "", nil) without creating an empty commit.
func CheckpointCommit(ctx context.Context, cwd, runID, stepID, stepName string, runner GitRunner) (committed bool, msg string, err error) {
	msg = CheckpointCommitMessage(runID, stepID, stepName)
	if runner == nil {
		if os.Getenv("BRIGHT_NO_EXEC") == "1" {
			return false, "", nil
		}
		runner = defaultGitRunner
	}
	dir := domain.ResolveCwd(cwd)
	statusOut, err := runner(ctx, dir, "status", "--porcelain")
	if err != nil {
		return false, msg, fmt.Errorf("commitAfterStep: git status failed: %w", err)
	}
	if strings.TrimSpace(statusOut) == "" {
		return false, "", nil
	}
	if _, err := runner(ctx, dir, "add", "-A"); err != nil {
		return false, msg, fmt.Errorf("commitAfterStep: git add failed: %w", err)
	}
	if _, err := runner(ctx, dir, "commit", "-m", msg); err != nil {
		return false, msg, fmt.Errorf("commitAfterStep: git commit failed: %w", err)
	}
	return true, msg, nil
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
}

func newContractGuard(ctx context.Context, st *store.Store, pipeRec, runRec domain.Record, cwd string, gitRunner GitRunner) (contractGuard, error) {
	cg := contractGuard{
		pipeLockedFiles: parseStringList(pipeRec.Props["lockedFiles"]),
		pipeContractSHA: strings.TrimSpace(pipeRec.StringProp("contractSHA")),
		gitRunner:       gitRunner,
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

func (cg contractGuard) postStep(ctx context.Context, stepCwd, runID string, step StepSpec, stepLocked []string, stepSHA string, log *StepResult, out string) (string, error) {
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
		committed, msg, err := CheckpointCommit(ctx, stepCwd, runID, step.ID, step.Name, cg.gitRunner)
		if err != nil {
			return "", err
		}
		if committed {
			log.AttemptLog = append(log.AttemptLog, "checkpoint: "+msg)
			if strings.TrimSpace(out) == "" {
				out = msg
			}
		}
	}
	return out, nil
}

// tryStepLoopBack records a failed attempt and determines whether execution should loop back
// to an earlier step index bounded by EffectiveLoopBackMaxRetries.
func tryStepLoopBack(steps []StepSpec, idx int, stepErr error, retries map[int]int, logs []StepResult, manifest *RunManifest) (targetIdx int, retryNum, limit int, ok bool) {
	targetIdx, found := ResolveLoopBackTarget(steps, idx, steps[idx].LoopBackTo)
	if !found {
		logs[idx].AttemptLog = append(logs[idx].AttemptLog, fmt.Sprintf("attempt %d: failed: %v", logs[idx].Attempts, stepErr))
		return -1, 0, 0, false
	}
	limit = EffectiveLoopBackMaxRetries(steps[idx].MaxRetries)
	if retries[idx] >= limit {
		logs[idx].AttemptLog = append(logs[idx].AttemptLog,
			fmt.Sprintf("attempt %d: failed (maxRetries %d exhausted): %v", logs[idx].Attempts, limit, stepErr))
		return -1, retries[idx], limit, false
	}
	retries[idx]++
	retryNum = retries[idx]
	logs[idx].AttemptLog = append(logs[idx].AttemptLog,
		fmt.Sprintf("attempt %d: failed (%v) -> loopBackTo %s (retry %d/%d)",
			logs[idx].Attempts, stepErr, steps[targetIdx].ID, retryNum, limit))
	for k := targetIdx; k <= idx; k++ {
		logs[k].Status = "pending"
		manifest.Steps[k].Status = "pending"
	}
	return targetIdx, retryNum, limit, true
}

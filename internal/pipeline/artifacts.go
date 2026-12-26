package pipeline

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/gittrack"
	"bright/internal/store"
)

// StepArtifactEntry records one stage's status, summary, disk output path, and reported artifacts.
type StepArtifactEntry struct {
	Index      int      `json:"index"`
	StepID     string   `json:"stepId"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Summary    string   `json:"summary,omitempty"`
	OutputPath string   `json:"outputPath,omitempty"`
	Artifacts  []string `json:"artifacts,omitempty"`
}

// RunManifest is the structured JSON handoff written to disk for every pipeline run
// so downstream stages read deterministic task details and file paths rather than scraping scrollback.
type RunManifest struct {
	RunID        string              `json:"runId"`
	PipelineID   string              `json:"pipelineId"`
	TaskID       string              `json:"taskId,omitempty"`
	TaskTitle    string              `json:"taskTitle,omitempty"`
	ProjectID    string              `json:"projectId,omitempty"`
	ProjectTitle string              `json:"projectTitle,omitempty"`
	Task         *TaskManifest       `json:"task,omitempty"`
	Cwd          string              `json:"cwd,omitempty"`
	RepoID       string              `json:"repoId,omitempty"`
	WorktreeID   string              `json:"worktreeId,omitempty"`
	WorktreePath string              `json:"worktreePath,omitempty"`
	Branch       string              `json:"branch,omitempty"`
	ArtifactsDir string              `json:"artifactsDir"`
	ManifestPath string              `json:"manifestPath,omitempty"`
	UpdatedAt    string              `json:"updatedAt"`
	Steps        []StepArtifactEntry `json:"steps"`
	AllArtifacts []string            `json:"allArtifacts,omitempty"`
}

// RunArtifactsDir returns the deterministic per-run directory outside the git repo
// (`<dbDir>/runs/<runId>` or temp dir for in-memory test stores) and ensures it exists.
func RunArtifactsDir(st *store.Store, runID string) string {
	base := ""
	if st != nil {
		if p := st.Path(); p != "" && p != ":memory:" {
			base = filepath.Join(filepath.Dir(p), "runs")
		}
	}
	if base == "" {
		base = filepath.Join(os.TempDir(), "bright-runs")
	}
	dir := filepath.Join(base, slugify(runID))
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// WriteStepOutput saves a stage's output/summary as a numbered Markdown file in the run directory.
func WriteStepOutput(dir string, stepIdx int, stepID, stepName, output string) string {
	if dir == "" {
		return ""
	}
	_ = os.MkdirAll(dir, 0o755)
	fullPath := stepOutputPath(dir, stepIdx, stepID, stepName)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# %d. %s\n\n", stepIdx+1, stepName))
	sb.WriteString(fmt.Sprintf("- **Step ID:** `%s`\n", stepID))
	sb.WriteString(fmt.Sprintf("- **Recorded:** %s\n\n", time.Now().UTC().Format(time.RFC3339)))
	sb.WriteString(strings.TrimSpace(output))
	sb.WriteString("\n")
	if err := os.WriteFile(fullPath, []byte(sb.String()), 0o644); err != nil {
		return ""
	}
	return fullPath
}

func stepOutputPath(dir string, stepIdx int, stepID, stepName string) string {
	slug := slugify(stepName)
	if slug == "" {
		slug = slugify(stepID)
	}
	return filepath.Join(dir, fmt.Sprintf("%02d-%s.md", stepIdx+1, slug))
}

// maxOutputRead is the most of a step's output that is read back, counted from its end.
const maxOutputRead = 1 << 20

// ReadStepOutput is what WriteStepOutput saved, without the heading it wrote above it, or ""
// when there is no such file.
func ReadStepOutput(dir string, stepIdx int, stepID, stepName string) string {
	if dir == "" {
		return ""
	}
	raw, err := os.ReadFile(stepOutputPath(dir, stepIdx, stepID, stepName))
	if err != nil {
		return ""
	}
	text := string(raw)
	if head, rest, ok := strings.Cut(text, "- **Recorded:** "); ok && strings.HasPrefix(head, "# ") {
		_, text, _ = strings.Cut(rest, "\n")
	}
	if len(text) > maxOutputRead {
		_, text, _ = strings.Cut(text[len(text)-maxOutputRead:], "\n")
	}
	return strings.TrimSpace(text)
}

// WriteManifest persists the structured JSON manifest for downstream stages.
func WriteManifest(dir string, m RunManifest) string {
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	m.ManifestPath = filepath.Join(dir, "manifest.json")
	m.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return ""
	}
	tmp, err := os.CreateTemp(dir, "manifest-*.tmp")
	if err != nil {
		return ""
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, err = tmp.Write(append(raw, '\n'))
	if closeErr := tmp.Close(); err != nil || closeErr != nil {
		return ""
	}
	if os.Chmod(name, 0o644) != nil || os.Rename(name, m.ManifestPath) != nil {
		return ""
	}
	return m.ManifestPath
}

// ParseArtifactPaths normalizes comma/newline-separated string or []any/[]string path lists.
func ParseArtifactPaths(raw any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		for _, line := range strings.Split(s, "\n") {
			for _, part := range strings.Split(line, ",") {
				p := strings.TrimSpace(part)
				if p == "" || seen[p] {
					continue
				}
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	switch v := raw.(type) {
	case string:
		add(v)
	case []string:
		for _, s := range v {
			add(s)
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				add(s)
			}
		}
	}
	return out
}

func resolveRunProject(ctx context.Context, st *store.Store, taskID, pipelineID string) (string, string) {
	if st == nil {
		return "", ""
	}
	check := func(ref domain.Ref) (string, string) {
		if ref.IsZero() {
			return "", ""
		}
		if rec, err := st.Get(ctx, ref); err == nil {
			if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
				if p, perr := st.Get(ctx, domain.Ref{Kind: "project", ID: pid}); perr == nil {
					return p.ID, p.Title()
				}
			}
		}
		if rels, err := st.Related(ctx, ref, ""); err == nil {
			for _, rel := range rels {
				if rel.Edge != "in_project" && rel.Edge != "projectId" {
					continue
				}
				other := rel.To
				if other == ref {
					other = rel.From
				}
				if other.Kind == "project" {
					if p, perr := st.Get(ctx, other); perr == nil {
						return p.ID, p.Title()
					}
				}
			}
		}
		return "", ""
	}
	visited := map[string]bool{}
	for tid := strings.TrimSpace(taskID); tid != "" && !visited[tid]; {
		visited[tid] = true
		if id, title := check(domain.Ref{Kind: "task", ID: tid}); id != "" {
			return id, title
		}
		tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: tid})
		if err != nil {
			break
		}
		tid = strings.TrimSpace(tk.StringProp("parentId"))
	}
	if id, title := check(domain.Ref{Kind: "pipeline", ID: pipelineID}); id != "" {
		return id, title
	}
	if envProj := strings.TrimSpace(os.Getenv("BRIGHT_PROJECT_ID")); envProj != "" {
		if p, err := st.Get(ctx, domain.Ref{Kind: "project", ID: envProj}); err == nil {
			return p.ID, p.Title()
		}
	}
	return "", ""
}

// RegisterArtifacts stores each file path as a first-class `document` record connected to
// the run, task, pane, worktree, and repo, and appends all paths to `run.artifacts`.
func RegisterArtifacts(ctx context.Context, st *store.Store, runID, taskID, paneID, stepID string, paths []string) []string {
	if st == nil || len(paths) == 0 {
		return nil
	}
	var worktreeID, repoID, pipelineID string
	var existingRunArts []string
	var runRec domain.Record
	hasRun := false
	if runID != "" {
		if r, err := st.Get(ctx, domain.Ref{Kind: "run", ID: runID}); err == nil {
			runRec = r
			hasRun = true
			worktreeID = r.StringProp("worktreeId")
			repoID = r.StringProp("repoId")
			pipelineID = r.StringProp("pipelineId")
			if taskID == "" {
				taskID = r.StringProp("taskId")
			}
			existingRunArts = ParseArtifactPaths(r.Props["artifacts"])
		}
	}
	projID, _ := resolveRunProject(ctx, st, taskID, pipelineID)

	seen := map[string]bool{}
	for _, p := range existingRunArts {
		seen[p] = true
	}

	var registered []string
	for _, rawPath := range paths {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		docID := "doc-" + shortHash(p)
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(p)), ".")
		if ext == "" {
			ext = "txt"
		}
		props := map[string]any{
			"title":  filepath.Base(p),
			"path":   p,
			"format": ext,
			"status": "captured",
		}
		if taskID != "" {
			props["taskId"] = taskID
		}
		if paneID != "" {
			props["paneId"] = paneID
		}
		if runID != "" {
			props["runId"] = runID
		}
		if stepID != "" {
			props["stepId"] = stepID
		}
		if worktreeID != "" {
			props["worktreeId"] = worktreeID
		}
		if repoID != "" {
			props["repoId"] = repoID
		}
		docRec, err := st.Upsert(ctx, "document", docID, props)
		if err != nil {
			continue
		}
		if hasRun {
			_, _ = st.Relate(ctx, runRec.Ref(), "produced", docRec.Ref(), nil)
		}
		if worktreeID != "" {
			_, _ = st.Relate(ctx, domain.Ref{Kind: "worktree", ID: worktreeID}, "has_artifact", docRec.Ref(), nil)
		}
		if repoID != "" {
			_, _ = st.Relate(ctx, domain.Ref{Kind: "repo", ID: repoID}, "has_artifact", docRec.Ref(), nil)
		}
		if projID != "" {
			_, _ = st.Relate(ctx, docRec.Ref(), "in_project", domain.Ref{Kind: "project", ID: projID}, nil)
		}
		registered = append(registered, p)
		if !seen[p] {
			seen[p] = true
			existingRunArts = append(existingRunArts, p)
		}
	}

	if hasRun && len(registered) > 0 {
		_, _ = st.Patch(ctx, runRec.Ref(), map[string]any{"artifacts": existingRunArts})
	}
	return registered
}

// allUntracked has git count new files, also when the owner's git settings leave them out.
const allUntracked = "status.showUntrackedFiles=all"

// CleanupWorktreeNow verifies a registered worktree is clean and merged into its baseBranch
// (unless force=true), removes the git worktree + local branch, and marks the record removed.
// With force, what is not committed or not merged is copied first; without a copy nothing goes.
func CleanupWorktreeNow(ctx context.Context, st *store.Store, worktreeID string, force bool) (string, error) {
	if st == nil || strings.TrimSpace(worktreeID) == "" {
		return "", fmt.Errorf("worktree id is required")
	}
	wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: worktreeID})
	if err != nil {
		return "", err
	}
	if wt.StringProp("status") == "removed" {
		return "Worktree already removed: " + wt.Title(), nil
	}
	wtPath := domain.ResolveCwd(wt.StringProp("path"))
	branch := strings.TrimSpace(wt.StringProp("branch"))
	baseBranch := strings.TrimSpace(wt.StringProp("baseBranch"))
	if baseBranch == "" {
		baseBranch = "main"
	}
	repoPath := ""
	var kept gittrack.Kept
	if rid := wt.StringProp("repoId"); rid != "" {
		if repoRec, rerr := st.Get(ctx, domain.Ref{Kind: "repo", ID: rid}); rerr == nil {
			repoPath = domain.ResolveCwd(repoRec.StringProp("path"))
		}
	}

	if wtPath != "" {
		if _, statErr := os.Stat(wtPath); statErr == nil {
			if !force {
				out, err := exec.CommandContext(ctx, "git", "-C", wtPath, "-c", allUntracked, "status", "--porcelain").Output()
				if err != nil {
					return "", fmt.Errorf("git status check failed on %s: %w", wtPath, err)
				}
				if strings.TrimSpace(string(out)) != "" {
					return "", fmt.Errorf("refusing to remove dirty worktree %s (uncommitted changes; use force=true to override)", wtPath)
				}
				if branch != "" && repoPath != "" {
					mergeCheck := exec.CommandContext(ctx, "git", "-C", repoPath, "merge-base", "--is-ancestor", branch, baseBranch)
					if err := mergeCheck.Run(); err != nil {
						return "", fmt.Errorf("refusing to remove unmerged branch %s (not in %s; use force=true to override)", branch, baseBranch)
					}
				}
			}
			if force {
				var err error
				if kept, err = gittrack.Keep(ctx, wtPath, branch, baseBranch, wt.ID); err != nil {
					return "", fmt.Errorf("nothing is removed, because no copy could be made: %w", err)
				}
			}
			gitDir := repoPath
			if gitDir == "" {
				gitDir = wtPath
			}
			args := []string{"-C", gitDir, "-c", allUntracked, "worktree", "remove"}
			if force {
				args = append(args, "--force")
			}
			args = append(args, wtPath)
			if out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput(); err != nil {
				err = fmt.Errorf("git worktree remove failed: %s (%w)", strings.TrimSpace(string(out)), err)
				if kept.Ref != "" {
					err = fmt.Errorf("%w; a copy of its unsaved work is under %s", err, kept.Ref)
				}
				return "", err
			}
			if branch != "" && repoPath != "" && branch != baseBranch {
				flag := "-d"
				if force {
					flag = "-D"
				}
				_ = exec.CommandContext(ctx, "git", "-C", repoPath, "branch", flag, branch).Run()
			}
		}
	}

	props := map[string]any{"status": "removed", "deleteAfter": ""}
	if kept.Ref != "" {
		props["keptCopy"] = strings.Join(kept.Restore, "\n")
	}
	_, _ = st.Patch(ctx, wt.Ref(), props)
	return fmt.Sprintf("Removed worktree %s (%s)%s", wt.Title(), wtPath, keptText(kept)), nil
}

// keptText says what was kept of a removed worktree, and how to get it back.
func keptText(kept gittrack.Kept) string {
	text := ""
	if kept.Ref != "" {
		text = ". Kept a copy of " + UnsavedText(kept.What) + ". Get it back with: " + strings.Join(kept.Restore, " ; ")
	}
	if kept.What.Ignored > 0 {
		text += fmt.Sprintf(". Not kept: %s that git ignores", plural(kept.What.Ignored, "file or folder", "files or folders"))
	}
	return text
}

// UnsavedText counts what a worktree has that is not committed or not merged.
func UnsavedText(u gittrack.Unsaved) string {
	var parts []string
	if u.Files > 0 {
		parts = append(parts, fmt.Sprintf("%s not committed (+%d −%d lines)", plural(u.Files, "file", "files"), u.Added, u.Removed))
	}
	if u.Commits > 0 {
		parts = append(parts, plural(u.Commits, "commit", "commits")+" not merged")
	}
	return strings.Join(parts, " and ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// ScheduleWorktreeCleanup marks a worktree `cleanup_scheduled` with a grace delay so the
// owner can inspect it or flip `autoDelete=false` before automatic clean+merged removal.
func ScheduleWorktreeCleanup(st *store.Store, worktreeID string, delay time.Duration) {
	if st == nil || worktreeID == "" || delay <= 0 {
		return
	}
	ctx := context.Background()
	wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: worktreeID})
	if err != nil || !wt.BoolProp("autoDelete") || wt.StringProp("status") == "removed" {
		return
	}
	deleteAt := time.Now().UTC().Add(delay).Format(time.RFC3339)
	_, _ = st.Patch(ctx, wt.Ref(), map[string]any{
		"status":      "cleanup_scheduled",
		"deleteAfter": deleteAt,
	})
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		<-timer.C
		fresh, err := st.Get(context.Background(), domain.Ref{Kind: "worktree", ID: worktreeID})
		if err != nil || !fresh.BoolProp("autoDelete") || fresh.StringProp("status") == "removed" {
			return
		}
		_, _ = CleanupWorktreeNow(context.Background(), st, worktreeID, false)
	}()
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var sb strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			prevDash = false
		} else if !prevDash && sb.Len() > 0 {
			sb.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(sb.String(), "-")
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:10]
}

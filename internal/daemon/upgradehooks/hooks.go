package upgradehooks

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/store/pipesync"
)

const (
	SettingPostUpdateHooks = "daemon.post_update_hooks"
	ContextKind            = "post_update_hook"
	EventPostUpdate        = "daemon.post_update"
	LastVersionRecordID    = "post-update-last-version"
	PipelinesSyncRecordID  = "post-update-pipelines-sync"
	DefaultHookTimeout     = 60 * time.Second
	maxCapturedOutput      = 64 * 1024
)

// Options configures a post-update hook and pipelines.json sync pass.
type Options struct {
	CurrentVersion, RepoRoot, WorkDir, HomeDir, DBPath, SocketPath string
	HookDirs                                                       []string
	HookTimeout                                                    time.Duration
	ForceDev                                                       bool
	Log                                                            func(format string, args ...any)
	OnPostUpdate                                                   func(Report)
}

// HookSpec describes a discovered versioned post-update hook script.
type HookSpec struct {
	Name, Path string
	Version    Semver
	UseBash    bool
}

// HookResult summarizes the outcome of one discovered hook script.
type HookResult struct {
	Name, Path, Version, SHA256, Status, Output string
	ExitCode                                    int
	Skipped                                     bool
	Err                                         error
}

// PipelinesSyncResult summarizes the automatic scripts/release/pipelines.json sync pass.
type PipelinesSyncResult struct {
	Path, SHA256, Status, Summary         string
	Skipped                               bool
	Added, Updated, Unchanged, KeptEdited int
	Err                                   error
}

// Report is the immutable summary returned by Run and RunAsync.
type Report struct {
	CurrentVersion, PrevVersion, RepoRoot       string
	VersionChanged, SkippedDisabled, SkippedDev bool
	Hooks                                       []HookResult
	Pipelines                                   PipelinesSyncResult
	EventEmitted                                bool
}

// RunAsync executes Run in a background goroutine without blocking daemon startup.
func RunAsync(ctx context.Context, st *store.Store, opts Options) <-chan Report {
	done := make(chan Report, 1)
	go func() {
		defer close(done)
		rep, _ := Run(ctx, st, opts)
		done <- rep
	}()
	return done
}

// Run discovers and executes unapplied versioned post-update hooks and performs
// hash-gated scripts/release/pipelines.json sync when daemon.post_update_hooks is enabled.
func Run(ctx context.Context, st *store.Store, opts Options) (Report, error) {
	if st == nil {
		return Report{}, errors.New("store is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	currentVer := cmp.Or(strings.TrimSpace(opts.CurrentVersion), buildinfo.Current().Version)
	rep := Report{CurrentVersion: currentVer}
	if !st.SettingOn(ctx, SettingPostUpdateHooks) {
		rep.SkippedDisabled = true
		return rep, nil
	}

	prevVer := readLastVersion(ctx, st)
	rep.PrevVersion, rep.VersionChanged = prevVer, currentVer != "" && currentVer != prevVer
	repoRoot := cmp.Or(strings.TrimSpace(opts.RepoRoot), DetectRepoRoot(ctx, st, opts.WorkDir))
	rep.RepoRoot = repoRoot

	dirs := opts.HookDirs
	if dirs == nil {
		home := opts.HomeDir
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		dirs = DefaultHookDirs(repoRoot, home)
	}

	curSem, curOK := ParseSemver(currentVer)
	if !curOK && !opts.ForceDev {
		rep.SkippedDev = true
	} else {
		hooks, err := DiscoverHooks(dirs)
		if err != nil {
			logf(opts.Log, "discover post-update hooks: %v", err)
		}
		for _, hook := range hooks {
			if ctx.Err() != nil {
				break
			}
			if curOK && Compare(hook.Version, curSem) > 0 {
				continue
			}
			rep.Hooks = append(rep.Hooks, runOneHook(ctx, st, hook, currentVer, prevVer, repoRoot, opts))
		}
	}

	if repoRoot != "" && ctx.Err() == nil {
		rep.Pipelines = syncPipelinesFile(ctx, st, repoRoot, currentVer, opts.Log)
	}
	if ctx.Err() == nil {
		emitPostUpdate(ctx, st, &rep, opts.OnPostUpdate)
	}
	return rep, nil
}

func emitPostUpdate(ctx context.Context, st *store.Store, rep *Report, cb func(Report)) {
	ran, passed, failed := 0, 0, 0
	for _, r := range rep.Hooks {
		if !r.Skipped {
			ran++
			if r.Status == "passed" {
				passed++
			} else {
				failed++
			}
		}
	}
	pipelinesSynced := rep.Pipelines.Status == "passed" && !rep.Pipelines.Skipped
	if rep.VersionChanged {
		saveLastVersion(ctx, st, rep.CurrentVersion, rep.PrevVersion)
	}
	if !rep.VersionChanged && ran == 0 && !pipelinesSynced {
		return
	}
	payload := map[string]any{
		"version": rep.CurrentVersion, "prevVersion": rep.PrevVersion, "versionChanged": rep.VersionChanged,
		"repoRoot": rep.RepoRoot, "hooksRan": ran, "hooksPassed": passed,
		"hooksFailed": failed, "pipelinesSynced": pipelinesSynced,
	}
	if _, err := st.EmitEvent(store.Automatic(ctx), EventPostUpdate, domain.Ref{Kind: "context", ID: LastVersionRecordID}, payload); err == nil {
		rep.EventEmitted = true
	}
	if cb != nil {
		cb(*rep)
	}
}

// DefaultHookDirs returns repo scripts/release/post-update, ~/.config/mabuchii/post-update,
// and ~/.config/bright/post-update.
func DefaultHookDirs(repoRoot, homeDir string) []string {
	var dirs []string
	if strings.TrimSpace(repoRoot) != "" {
		dirs = append(dirs, filepath.Join(repoRoot, "scripts", "release", "post-update"))
	}
	if strings.TrimSpace(homeDir) != "" {
		dirs = append(dirs,
			filepath.Join(homeDir, ".config", "mabuchii", "post-update"),
			filepath.Join(homeDir, ".config", "bright", "post-update"),
		)
	}
	return dedupeDirs(dirs)
}

// DiscoverHooks scans dirs for version-named executable or .sh scripts sorted by (semver, filename, path).
func DiscoverHooks(dirs []string) ([]HookSpec, error) {
	var out []HookSpec
	seenName := map[string]bool{}
	for _, dir := range dedupeDirs(dirs) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return out, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.HasPrefix(name, ".") || seenName[name] {
				continue
			}
			ver, ok := ParseHookFilename(name)
			if !ok {
				continue
			}
			fullPath := filepath.Join(dir, name)
			info, err := os.Stat(fullPath)
			isSH := strings.HasSuffix(strings.ToLower(name), ".sh")
			if err != nil || info.IsDir() || (!isSH && info.Mode()&0o111 == 0) {
				continue
			}
			seenName[name] = true
			out = append(out, HookSpec{Name: name, Path: fullPath, Version: ver, UseBash: isSH})
		}
	}
	slices.SortFunc(out, func(a, b HookSpec) int {
		return cmp.Or(Compare(a.Version, b.Version), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Path, b.Path))
	})
	return out, nil
}

// HookRecordID returns the deterministic inspectable context record ID for a hook filename.
func HookRecordID(name string) string {
	var b strings.Builder
	b.WriteString("post-update-hook-")
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
			lastDash = r == '-'
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// DetectRepoRoot locates the Mabuchii/Mabuchii repo root from stored repo records or workDir/cwd.
func DetectRepoRoot(ctx context.Context, st *store.Store, workDir string) string {
	if st != nil {
		if repos, err := st.List(ctx, domain.Query{Kind: "repo"}); err == nil {
			var candidates []string
			for _, r := range repos {
				p := strings.TrimSpace(r.StringProp("path"))
				if !buildinfo.IsOwnRemote(r.StringProp("remote")) || p == "" {
					continue
				}
				if info, err := os.Stat(p); err == nil && info.IsDir() {
					candidates = append(candidates, filepath.Clean(p))
				}
			}
			slices.Sort(candidates)
			for _, p := range candidates {
				if hasReleaseAssets(p) {
					return p
				}
			}
			if len(candidates) > 0 {
				return candidates[0]
			}
		}
	}
	dir := strings.TrimSpace(workDir)
	if dir == "" {
		dir, _ = os.Getwd()
	}
	for dir = filepath.Clean(dir); dir != ""; {
		if isOwnRepoDir(dir) && hasReleaseAssets(dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return ""
}

func runOneHook(ctx context.Context, st *store.Store, hook HookSpec, currentVer, prevVer, repoRoot string, opts Options) HookResult {
	res := HookResult{Name: hook.Name, Path: hook.Path, Version: hook.Version.String()}
	fail := func(err error, code int) HookResult {
		res.Status, res.ExitCode, res.Err = "failed", code, err
		res.Output = cmp.Or(res.Output, err.Error())
		recordHookResult(ctx, st, hook, currentVer, res)
		return res
	}
	raw, err := os.ReadFile(hook.Path)
	if err != nil {
		return fail(err, -1)
	}
	res.SHA256 = sha256Hex(raw)
	if existing, err := st.Get(ctx, domain.Ref{Kind: "context", ID: HookRecordID(hook.Name)}); err == nil &&
		existing.StringProp("status") == "passed" && existing.StringProp("sha256") == res.SHA256 {
		res.Status, res.Skipped = "skipped", true
		return res
	}
	bin, args := hook.Path, []string(nil)
	if hook.UseBash {
		bin, args = "/bin/bash", []string{hook.Path}
	}
	if err := st.MayStart(ctx, domain.ProgramStart{Binary: bin, Args: args, Text: hook.Path}); err != nil {
		return fail(err, -1)
	}
	timeout := opts.HookTimeout
	if timeout <= 0 {
		timeout = DefaultHookTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Dir = cmp.Or(repoRoot, filepath.Dir(hook.Path))
	cmd.Env = hookEnv(os.Environ(), map[string]string{
		"MAB_VERSION": currentVer, "MAB_PREV_VERSION": prevVer,
		"MAB_DB": cmp.Or(opts.DBPath, st.Path()), "MAB_SOCKET": opts.SocketPath, "MAB_REPO": repoRoot,
	})
	var buf limitedBuffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	runErr := cmd.Run()
	res.Output = strings.TrimSpace(buf.String())
	if runErr != nil {
		code := -1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			code = exitErr.ExitCode()
		}
		logf(opts.Log, "post-update hook %s failed (exit %d): %v", hook.Name, code, runErr)
		return fail(runErr, code)
	}
	res.Status = "passed"
	recordHookResult(ctx, st, hook, currentVer, res)
	return res
}

func recordHookResult(ctx context.Context, st *store.Store, hook HookSpec, currentVer string, res HookResult) {
	body := fmt.Sprintf("Status: **%s** (exit %d)\nVersion: `%s` (running `%s`)\nPath: `%s`\nSHA-256: `%s`",
		res.Status, res.ExitCode, res.Version, currentVer, res.Path, res.SHA256)
	if res.Output != "" {
		body += "\n\n```\n" + res.Output + "\n```"
	}
	_, _ = st.Upsert(store.Automatic(ctx), "context", HookRecordID(hook.Name), map[string]any{
		"title": "Post-Update Hook: " + hook.Name, "contextKind": ContextKind,
		"hookName": hook.Name, "version": res.Version, "appliedVersion": currentVer,
		"sha256": res.SHA256, "contentHash": res.SHA256, "status": res.Status,
		"exitCode": res.ExitCode, "output": res.Output,
		"ranAt": time.Now().UTC().Format(time.RFC3339), "path": res.Path, "body": body,
	})
}

func syncPipelinesFile(ctx context.Context, st *store.Store, repoRoot, currentVer string, logFn func(string, ...any)) PipelinesSyncResult {
	path := filepath.Join(repoRoot, "scripts", "release", "pipelines.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PipelinesSyncResult{}
		}
		res := PipelinesSyncResult{Path: path, Status: "failed", Summary: err.Error(), Err: err}
		recordPipelinesSync(ctx, st, currentVer, res)
		return res
	}
	res := PipelinesSyncResult{Path: path, SHA256: sha256Hex(raw)}
	if existing, err := st.Get(ctx, domain.Ref{Kind: "context", ID: PipelinesSyncRecordID}); err == nil &&
		existing.StringProp("status") == "passed" && existing.StringProp("sha256") == res.SHA256 && existing.StringProp("path") == path {
		res.Status, res.Skipped = "skipped", true
		return res
	}
	fail := func(prefix string, err error) PipelinesSyncResult {
		res.Status, res.Err, res.Summary = "failed", err, fmt.Sprintf("%s: %v", prefix, err)
		logf(logFn, "post-update pipelines.json sync: %v", err)
		recordPipelinesSync(ctx, st, currentVer, res)
		return res
	}
	file, err := store.ParsePipelineFile(raw)
	if err != nil {
		return fail("parse pipelines.json", err)
	}
	syncRep, err := st.SyncPipelineFile(store.Automatic(ctx), file, true)
	if err != nil {
		return fail("sync pipelines.json", err)
	}
	fillRepoBindings(ctx, st, file, repoRoot)
	res.Status = "passed"
	res.Added, res.Updated, res.Unchanged, res.KeptEdited = len(syncRep.Added), len(syncRep.Updated), len(syncRep.Unchanged), len(syncRep.KeptEdited)
	res.Summary = pipesync.FormatSummary(syncRep, func(refs []domain.Ref) string { return summarizeRefs(ctx, st, refs) })
	recordPipelinesSync(ctx, st, currentVer, res)
	return res
}

func fillRepoBindings(ctx context.Context, st *store.Store, file store.PipelineFile, repoRoot string) {
	autoCtx := store.Automatic(ctx)
	for _, p := range file.Pipelines {
		if rec, err := st.Get(ctx, p.Ref); err == nil && strings.TrimSpace(rec.StringProp("cwd")) == "" {
			_, _ = st.Patch(autoCtx, p.Ref, map[string]any{"cwd": repoRoot})
		}
	}
	clean := filepath.Clean(repoRoot)
	repos, _ := st.List(ctx, domain.Query{Kind: "repo"})
	var repoID string
	for _, r := range repos {
		if p := strings.TrimSpace(r.StringProp("path")); p != "" && filepath.Clean(p) == clean {
			repoID = r.ID
			break
		}
	}
	for _, q := range file.Queues {
		if repoID != "" {
			if rec, err := st.Get(ctx, q.Ref); err == nil && strings.TrimSpace(rec.StringProp("repoId")) == "" {
				_, _ = st.Patch(autoCtx, q.Ref, map[string]any{"repoId": repoID})
			}
		}
	}
}

func recordPipelinesSync(ctx context.Context, st *store.Store, currentVer string, res PipelinesSyncResult) {
	body := fmt.Sprintf("Status: **%s**\nVersion: `%s`\nPath: `%s`\nSHA-256: `%s`\nSummary: %s",
		res.Status, currentVer, res.Path, res.SHA256, res.Summary)
	_, _ = st.Upsert(store.Automatic(ctx), "context", PipelinesSyncRecordID, map[string]any{
		"title": "Post-Update Pipeline Sync", "contextKind": ContextKind, "hookName": "pipelines.json",
		"version": currentVer, "sha256": res.SHA256, "contentHash": res.SHA256,
		"status": res.Status, "summary": res.Summary, "added": res.Added, "updated": res.Updated,
		"unchanged": res.Unchanged, "keptEdited": res.KeptEdited,
		"ranAt": time.Now().UTC().Format(time.RFC3339), "path": res.Path, "body": body,
	})
}

func readLastVersion(ctx context.Context, st *store.Store) string {
	rec, err := st.Get(ctx, domain.Ref{Kind: "context", ID: LastVersionRecordID})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(rec.StringProp("version"))
}

func saveLastVersion(ctx context.Context, st *store.Store, currentVer, prevVer string) {
	_, _ = st.Upsert(store.Automatic(ctx), "context", LastVersionRecordID, map[string]any{
		"title": "Post-Update Last Daemon Version", "contextKind": ContextKind,
		"version": currentVer, "prevVersion": prevVer, "status": "passed",
		"ranAt": time.Now().UTC().Format(time.RFC3339),
		"body":  fmt.Sprintf("Current version: `%s` (previous: `%s`)", currentVer, cmp.Or(prevVer, "none")),
	})
}

func summarizeRefs(ctx context.Context, st *store.Store, refs []domain.Ref) string {
	var out []string
	steps := 0
	for _, ref := range refs {
		if ref.Kind == "step" {
			steps++
		} else if rec, err := st.Get(ctx, ref); err == nil {
			out = append(out, rec.Title())
		}
	}
	if steps == 1 {
		out = append(out, "1 step")
	} else if steps > 1 {
		out = append(out, fmt.Sprintf("%d steps", steps))
	}
	return cmp.Or(strings.Join(out, ", "), "nothing")
}

func hookEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, replaced := overrides[k]; !replaced {
			out = append(out, kv)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

func dedupeDirs(dirs []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if d = strings.TrimSpace(d); d == "" {
			continue
		}
		clean := filepath.Clean(d)
		key := clean
		if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
			key = resolved
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, clean)
		}
	}
	return out
}

func hasReleaseAssets(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "scripts", "release", "pipelines.json")); err == nil {
		return true
	}
	info, err := os.Stat(filepath.Join(dir, "scripts", "release", "post-update"))
	return err == nil && info.IsDir()
}

func isOwnRepoDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	return err == nil && bytes.Contains(raw, []byte("ofam.dev/mabuchii"))
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func logf(fn func(string, ...any), format string, args ...any) {
	if fn != nil {
		fn(format, args...)
	}
}

type limitedBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if rem := maxCapturedOutput - b.buf.Len(); rem <= 0 {
		b.truncated = true
		return origLen, nil
	} else if len(p) > rem {
		p, b.truncated = p[:rem], true
	}
	_, _ = b.buf.Write(p)
	return origLen, nil
}

func (b *limitedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + "\n... (output truncated)"
	}
	return b.buf.String()
}

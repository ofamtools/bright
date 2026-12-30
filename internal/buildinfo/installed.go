package buildinfo

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// VersionStatus is an immutable snapshot comparing the running client,
// the installed bright binary on disk, and the running daemon (if any).
type VersionStatus struct {
	Running        Info      `json:"running"`
	Installed      Info      `json:"installed"`
	InstalledPath  string    `json:"installedPath"`
	DaemonVersion  string    `json:"daemonVersion,omitempty"`
	DaemonCommit   string    `json:"daemonCommit,omitempty"`
	DaemonPID      int       `json:"daemonPid,omitempty"`
	DaemonUptime   int64     `json:"daemonUptime,omitempty"`
	DaemonRunning  bool      `json:"daemonRunning"`
	DaemonWaiting  bool      `json:"daemonWaiting,omitempty"`
	NotUpgraded    string    `json:"notUpgraded,omitempty"`  // why the daemon did not take the last upgrade
	DataNotReady   string    `json:"dataNotReady,omitempty"` // why the data of the daemon are not open, or not of its version
	Later          string    `json:"later,omitempty"`        // that the daemon follows after the release that runs
	ClientOutdated bool      `json:"clientOutdated"`
	DaemonOutdated bool      `json:"daemonOutdated"`
	CheckedAt      time.Time `json:"checkedAt"`
	CheckErr       string    `json:"checkErr,omitempty"`
}

var (
	probeHookMu sync.RWMutex
	probeHook   func(ctx context.Context, exePath string) (Info, error)
)

// SetProbeHook installs a deterministic override for ProbeInstalledBinary in tests.
// It returns a restore function that resets the previous hook.
func SetProbeHook(fn func(ctx context.Context, exePath string) (Info, error)) func() {
	probeHookMu.Lock()
	prev := probeHook
	probeHook = fn
	probeHookMu.Unlock()
	return func() {
		probeHookMu.Lock()
		probeHook = prev
		probeHookMu.Unlock()
	}
}

// ResolveExecutablePath locates the installed bright binary via os.Executable +
// filepath.EvalSymlinks, falling back to the first mabu, mab, mabuchii or bright in the
// absolute directories of PATH, in PATH order.
// Test binaries (*.test) are skipped so tests never recursively invoke themselves.
func ResolveExecutablePath() (string, error) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if !isGoTestBinary(exe) {
			if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil && resolved != "" && !isGoTestBinary(resolved) {
				if _, serr := os.Stat(resolved); serr == nil {
					return resolved, nil
				}
			}
			if _, serr := os.Stat(exe); serr == nil {
				return exe, nil
			}
		}
	}
	// Walk PATH directories in order so an earlier directory (e.g. a dev override or test stub)
	// wins over a later directory, while preferring mabu > mab > mabuchii > bright within each directory.
	// Empty and relative entries are skipped, so a binary in the working directory is never picked
	// up (exec.LookPath refuses those with exec.ErrDot) and the result is always an absolute path.
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, bin := range []string{"mabu", "mab", "mabuchii", "bright"} {
			cand := filepath.Join(dir, bin)
			info, err := os.Stat(cand)
			if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
				continue
			}
			if resolved, rerr := filepath.EvalSymlinks(cand); rerr == nil && resolved != "" {
				return resolved, nil
			}
			return cand, nil
		}
	}
	return "", fmt.Errorf("resolve mabuchii executable: not found via os.Executable or PATH")
}

func isGoTestBinary(path string) bool {
	base := filepath.Base(strings.TrimSuffix(path, ".exe"))
	return strings.HasSuffix(base, ".test")
}

// ProbeInstalledBinary executes `<exePath> version --json` (bounded by ctx or a 1.5s timeout)
// to read the version metadata of the currently installed binary on disk.
func ProbeInstalledBinary(ctx context.Context, exePath string) (Info, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	probeHookMu.RLock()
	hook := probeHook
	probeHookMu.RUnlock()
	if hook != nil {
		return hook(ctx, exePath)
	}

	if strings.TrimSpace(exePath) == "" {
		var err error
		exePath, err = ResolveExecutablePath()
		if err != nil {
			return Info{}, err
		}
	}
	if isGoTestBinary(exePath) {
		return Info{}, fmt.Errorf("refusing to probe go test binary %s", exePath)
	}

	probeCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		probeCtx, cancel = context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
	}

	out, err := exec.CommandContext(probeCtx, exePath, "version", "--json").Output()
	if err != nil {
		return Info{}, fmt.Errorf("probe %s version --json: %w", exePath, err)
	}
	return parseVersionJSON(out)
}

func parseVersionJSON(raw []byte) (Info, error) {
	var wrapped struct {
		Data *Info `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Data != nil {
		if wrapped.Data.Version != "" || wrapped.Data.Commit != "" || wrapped.Data.Name != "" {
			return *wrapped.Data, nil
		}
	}
	var direct Info
	if err := json.Unmarshal(raw, &direct); err == nil {
		if direct.Version != "" || direct.Commit != "" || direct.Name != "" {
			return direct, nil
		}
	}
	return Info{}, fmt.Errorf("unexpected version --json output: %s", strings.TrimSpace(string(raw)))
}

type parsedSemver struct {
	major int
	minor int
	patch int
	pre   string
}

func parseSemver(raw string) (parsedSemver, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "dev") {
		return parsedSemver{}, false
	}
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return parsedSemver{}, false
	}
	maj, err := strconv.Atoi(parts[0])
	if err != nil || maj < 0 {
		return parsedSemver{}, false
	}
	min, err := strconv.Atoi(parts[1])
	if err != nil || min < 0 {
		return parsedSemver{}, false
	}
	pat := 0
	if len(parts) == 3 {
		pat, err = strconv.Atoi(parts[2])
		if err != nil || pat < 0 {
			return parsedSemver{}, false
		}
	}
	return parsedSemver{major: maj, minor: min, patch: pat, pre: pre}, true
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	// Release (no prerelease) is newer than any prerelease of the same version.
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] == bp[i] {
			continue
		}
		ai, aErr := strconv.Atoi(ap[i])
		bi, bErr := strconv.Atoi(bp[i])
		switch {
		case aErr == nil && bErr == nil:
			return cmp.Compare(ai, bi)
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		default:
			return cmp.Compare(ap[i], bp[i])
		}
	}
	return cmp.Compare(len(ap), len(bp))
}

func compareSemver(a, b parsedSemver) int {
	if c := cmp.Or(
		cmp.Compare(a.major, b.major),
		cmp.Compare(a.minor, b.minor),
		cmp.Compare(a.patch, b.patch),
	); c != 0 {
		return c
	}
	return comparePrerelease(a.pre, b.pre)
}

func commitsDiffer(a, b string) bool {
	ca := strings.TrimSpace(a)
	cb := strings.TrimSpace(b)
	if ca == "" || cb == "" {
		return false
	}
	if strings.EqualFold(ca, "none") || strings.EqualFold(cb, "none") {
		return false
	}
	return ca != cb
}

// IsOlderVersion returns true when the running version/commit is older than the
// installed version/commit.
//
// Semver values (with optional `v` prefix and `-prerelease`) are compared first.
// When semver is equal, or when either version is `"dev"` (or non-semver), it
// returns true if both commits are non-empty, not `"none"`, and differ.
func IsOlderVersion(runningVer, runningCommit, installedVer, installedCommit string) bool {
	rSem, rOK := parseSemver(runningVer)
	iSem, iOK := parseSemver(installedVer)
	if rOK && iOK {
		if c := compareSemver(rSem, iSem); c != 0 {
			return c < 0
		}
		return commitsDiffer(runningCommit, installedCommit)
	}
	return commitsDiffer(runningCommit, installedCommit)
}

// Compare evaluates whether the running client and/or running daemon are outdated
// relative to the installed binary on disk.
func Compare(running Info, installed Info, daemonVer, daemonCommit string) (clientOutdated, daemonOutdated bool) {
	clientOutdated = IsOlderVersion(running.Version, running.Commit, installed.Version, installed.Commit)
	if strings.TrimSpace(daemonVer) != "" || strings.TrimSpace(daemonCommit) != "" {
		daemonOutdated = IsOlderVersion(daemonVer, daemonCommit, installed.Version, installed.Commit)
	}
	return clientOutdated, daemonOutdated
}

package entry

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/store"
)

const (
	reloadFallbackEnv = "MAB_RELOAD_FALLBACK"
	recoveredEnv      = "MAB_RECOVERED"
	recoveryNoticeEnv = "MAB_RECOVERY_NOTICE"

	// startupRecoveryWindow is how long after launch or `g U` reload an unhandled
	// TUI panic triggers automatic rollback to the previous binary (e.g. mabu.old).
	startupRecoveryWindow = 30 * time.Second
)

func runCatchingPanic(fn func() error) (err error, panicVal any, stack []byte) {
	defer func() {
		if r := recover(); r != nil {
			panicVal = r
			stack = debug.Stack()
		}
	}()
	return fn(), nil, nil
}

func takeRecoveryNotice() string {
	msg := strings.TrimSpace(os.Getenv(recoveryNoticeEnv))
	_ = os.Unsetenv(recoveryNoticeEnv)
	return msg
}

// unsavedNotice names what the store had to give up when it closed, or is "".
func unsavedNotice(closed error) string {
	var lost *store.UnsavedError
	if !errors.As(closed, &lost) {
		return ""
	}
	return lost.Error()
}

// withUnsavedNotice has the new program tell the owner what the old one could not save.
func withUnsavedNotice(env []string, closed error) []string {
	if notice := unsavedNotice(closed); notice != "" {
		env = append(env, recoveryNoticeEnv+"="+notice)
	}
	return env
}

func withReloadFallbackEnv(env []string, targetExe string) []string {
	out := stripEnv(env, reloadFallbackEnv, recoveredEnv, recoveryNoticeEnv)
	curExe, _ := os.Executable()
	if fb := chooseReloadFallback(targetExe, curExe); fb != "" {
		out = append(out, reloadFallbackEnv+"="+fb)
	}
	return out
}

// chooseReloadFallback selects the backup binary to run if targetExe crashes right after `g U`.
func chooseReloadFallback(targetExe, currentExe string) string {
	if cand := siblingOldBinary(targetExe); isDistinctExecutable(cand, targetExe) {
		return cand
	}
	if isDistinctExecutable(currentExe, targetExe) {
		return currentExe
	}
	return ""
}

func siblingOldBinary(exePath string) string {
	if exePath == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(exePath)
	if err == nil && resolved != "" {
		return resolved + ".old"
	}
	return exePath + ".old"
}

func isDistinctExecutable(candidate, current string) bool {
	if candidate == "" {
		return false
	}
	ci, err := os.Stat(candidate)
	if err != nil || ci.IsDir() || ci.Mode()&0o111 == 0 {
		return false
	}
	if current == "" {
		return true
	}
	curi, err := os.Stat(current)
	if err != nil {
		return true
	}
	return !os.SameFile(ci, curi)
}

func findRecoveryBinary(envFallback, currentExe string) string {
	if isDistinctExecutable(envFallback, currentExe) {
		return envFallback
	}
	if cand := siblingOldBinary(currentExe); isDistinctExecutable(cand, currentExe) {
		return cand
	}
	return ""
}

func prepareCrashRecovery(dbPath string, started time.Time, panicVal any, stack []byte, env []string) (fallback string, recEnv []string, logPath string, ok bool) {
	if envValue(env, recoveredEnv) != "" {
		return "", nil, "", false
	}
	fromReload := envValue(env, reloadFallbackEnv)
	if fromReload == "" && time.Since(started) > startupRecoveryWindow {
		return "", nil, "", false
	}
	curExe, _ := os.Executable()
	fallback = findRecoveryBinary(fromReload, curExe)
	if fallback == "" {
		return "", nil, "", false
	}
	logPath = writeCrashRecoveryLog(dbPath, curExe, fallback, panicVal, stack)
	cur := buildinfo.Current()
	ver := cur.Version
	if ver == "" {
		ver = "dev"
	}
	summary := strings.TrimSpace(fmt.Sprint(panicVal))
	if len(summary) > 120 {
		summary = summary[:117] + "..."
	}
	notice := fmt.Sprintf("Auto-recovered to %s after %s crashed (%s)", filepath.Base(fallback), ver, summary)
	if logPath != "" {
		notice += " · log: " + logPath
	}
	recEnv = stripEnv(env, reloadFallbackEnv, recoveredEnv, recoveryNoticeEnv)
	recEnv = append(recEnv, recoveredEnv+"=1", recoveryNoticeEnv+"="+notice)
	return fallback, recEnv, logPath, true
}

func writeCrashRecoveryLog(dbPath, curExe, fallback string, panicVal any, stack []byte) string {
	dir := os.TempDir()
	if dbPath != "" && dbPath != ":memory:" {
		dir = filepath.Dir(dbPath)
	}
	logPath := filepath.Join(dir, "crash-recovery.log")
	cur := buildinfo.Current()
	var b strings.Builder
	fmt.Fprintf(&b, "=== %s ===\n", time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "version: %s (%s)\n", cur.Version, cur.Commit)
	fmt.Fprintf(&b, "executable: %s\n", curExe)
	fmt.Fprintf(&b, "fallback: %s\n", fallback)
	fmt.Fprintf(&b, "panic: %v\n\n%s\n", panicVal, stack)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return ""
	}
	_, _ = f.WriteString(b.String())
	_ = f.Close()
	return logPath
}

func stripEnv(env []string, names ...string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		drop := false
		for _, name := range names {
			if strings.HasPrefix(entry, name+"=") {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, entry)
		}
	}
	return out
}

func envValue(env []string, name string) string {
	prefix := name + "="
	for _, entry := range env {
		if v, ok := strings.CutPrefix(entry, prefix); ok {
			return v
		}
	}
	return ""
}

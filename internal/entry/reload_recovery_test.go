package entry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChooseAndFindRecoveryBinary(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cur := filepath.Join(dir, "mabu")
	old := filepath.Join(dir, "mabu.old")
	if err := os.WriteFile(cur, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "bright")
	if err := os.Symlink(cur, link); err != nil {
		t.Fatal(err)
	}

	if got := chooseReloadFallback(link, cur); got != old {
		t.Fatalf("chooseReloadFallback(%q) = %q, want %q", link, got, old)
	}
	if got := findRecoveryBinary("", link); got != old {
		t.Fatalf("findRecoveryBinary(%q) = %q, want %q", link, got, old)
	}
	if isDistinctExecutable(cur, cur) {
		t.Fatal("same binary must not be accepted as distinct fallback")
	}
}

func TestPrepareCrashRecoveryGuardsLoopsAndLogsStack(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "mabu.old")
	if err := os.WriteFile(old, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "bright.db")

	fb, recEnv, logPath, ok := prepareCrashRecovery(
		dbPath,
		time.Now(),
		"page snapshot: no cached list for noun comment",
		[]byte("goroutine 1 [running]:\nfake stack"),
		[]string{reloadFallbackEnv + "=" + old},
	)
	if !ok {
		t.Fatal("expected crash recovery to succeed")
	}
	if fb != old {
		t.Fatalf("fallback = %q, want %q", fb, old)
	}
	if envValue(recEnv, recoveredEnv) != "1" {
		t.Fatalf("expected %s=1 in recovery env", recoveredEnv)
	}
	if envValue(recEnv, reloadFallbackEnv) != "" {
		t.Fatalf("expected %s stripped from recovery env", reloadFallbackEnv)
	}
	if !strings.Contains(envValue(recEnv, recoveryNoticeEnv), "no cached list for noun comment") {
		t.Fatalf("unexpected notice: %q", envValue(recEnv, recoveryNoticeEnv))
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read crash log: %v", err)
	}
	if !strings.Contains(string(data), "fake stack") {
		t.Fatalf("crash log missing stack trace: %s", string(data))
	}

	// Second recovery attempt in the same chain must refuse to loop.
	if _, _, _, ok2 := prepareCrashRecovery(dbPath, time.Now(), "boom", []byte("stack"), recEnv); ok2 {
		t.Fatal("expected loop guard to block second recovery")
	}
}

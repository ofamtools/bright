package domain

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestEnvPrefersMabAndFallsBackToBright(t *testing.T) {
	env := map[string]string{"BRIGHT_PANE_ID": "pane-old"}
	get := func(k string) string { return env[k] }
	if got := EnvFrom(get, "PANE_ID"); got != "pane-old" {
		t.Fatalf("fallback = %q, want pane-old", got)
	}
	env["MAB_PANE_ID"] = "pane-new"
	if got := EnvFrom(get, "PANE_ID"); got != "pane-new" {
		t.Fatalf("prefer MAB_ = %q, want pane-new", got)
	}
	if got := DualEnv("TASK_ID", "t-1"); !slices.Equal(got, []string{"MAB_TASK_ID=t-1", "BRIGHT_TASK_ID=t-1"}) {
		t.Fatalf("DualEnv = %v", got)
	}
}

func TestDefaultDBPathPreservesLegacyAndUsesModernOnFreshInstall(t *testing.T) {
	home := t.TempDir()
	wantModern := filepath.Join(home, ".local", "share", "mabuchii", "mabuchii.db")
	if got := DefaultDBPath(home); got != wantModern {
		t.Fatalf("fresh install DefaultDBPath = %q, want %q", got, wantModern)
	}

	legacy := filepath.Join(home, ".local", "share", "bright", "bright.db")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultDBPath(home); got != legacy {
		t.Fatalf("existing legacy DefaultDBPath = %q, want %q", got, legacy)
	}

	if err := os.MkdirAll(filepath.Dir(wantModern), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wantModern, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultDBPath(home); got != wantModern {
		t.Fatalf("existing modern DefaultDBPath = %q, want %q", got, wantModern)
	}
}

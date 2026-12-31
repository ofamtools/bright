package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOmpAndPiExtensionHooksLifecycle(t *testing.T) {
	home := t.TempDir()
	opts := Options{HomeDir: home, MabuchiiBin: testBin}

	// Without ~/.omp or ~/.pi, both report not present and nothing is written.
	st := Status(opts)
	for _, tool := range []string{"omp", "pi"} {
		if r := state(t, st.Hooks, tool); r.State != HooksNotPresent {
			t.Fatalf("%s without dir: got %+v, want %s", tool, r, HooksNotPresent)
		}
	}

	// Create ~/.omp/agent and ~/.pi/agent to mark both tools present.
	for _, dir := range []string{".omp/agent", ".pi/agent"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// SkipHooks leaves both missing and writes no files.
	skipOpts := opts
	skipOpts.SkipHooks = true
	rep, err := Sync(skipOpts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range extHookTools {
		r := state(t, rep.Hooks, tool.name)
		if r.State != HooksMissing || r.Changed {
			t.Fatalf("%s with SkipHooks: got %+v", tool.name, r)
		}
		if _, err := os.Stat(tool.path(home)); !os.IsNotExist(err) {
			t.Fatalf("%s file unexpectedly created with SkipHooks", tool.name)
		}
	}

	// Normal sync installs both .ts extension files cleanly.
	rep, err = Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range extHookTools {
		r := state(t, rep.Hooks, tool.name)
		if r.State != HooksInstalled || !r.Changed {
			t.Fatalf("%s after Sync: got %+v", tool.name, r)
		}
		raw, err := os.ReadFile(tool.path(home))
		if err != nil {
			t.Fatalf("read %s hook: %v", tool.name, err)
		}
		src := string(raw)
		for _, want := range []string{
			tool.marker(),
			"export default function (pi)",
			testBin,
			`["hook", TOOL]`,
			`"session_start"`,
			`"before_agent_start"`,
			`"agent_start"`,
			`"agent_end"`,
			`"turn_start"`,
			`"turn_end"`,
			`"tool_execution_start"`,
			`"tool_execution_end"`,
			`"tool_approval_requested"`,
			`"session_shutdown"`,
		} {
			if !strings.Contains(src, want) {
				t.Errorf("%s extension missing %q:\n%s", tool.name, want, src)
			}
		}
	}

	// Second sync is idempotent.
	again, err := Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed {
		t.Fatalf("second sync changed something: %+v", again.Hooks)
	}
	for _, tool := range []string{"omp", "pi"} {
		if r := state(t, again.Hooks, tool); r.State != HooksInstalled || r.Changed {
			t.Fatalf("%s second sync: got %+v", tool, r)
		}
	}

	// Moving mabu marks both outdated, and Sync updates them in place.
	opts.MabuchiiBin = "/usr/local/bin/mabu"
	for _, tool := range []string{"omp", "pi"} {
		if r := state(t, Status(opts).Hooks, tool); r.State != HooksOutdated {
			t.Fatalf("%s after binary move: got %+v, want outdated", tool, r)
		}
	}
	rep, err = Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"omp", "pi"} {
		if r := state(t, rep.Hooks, tool); r.State != HooksInstalled || !r.Changed {
			t.Fatalf("%s update sync: got %+v", tool, r)
		}
	}

	// Purge removes both managed extension files cleanly.
	purged, err := Purge(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range extHookTools {
		r := state(t, purged.Hooks, tool.name)
		if !r.Changed || r.State != HooksMissing {
			t.Fatalf("%s after purge: got %+v", tool.name, r)
		}
		if _, err := os.Stat(tool.path(home)); !os.IsNotExist(err) {
			t.Fatalf("%s file still exists after purge", tool.name)
		}
	}
}

func TestOmpAndPiExtensionHooksPreserveUnmanagedFiles(t *testing.T) {
	home := t.TempDir()
	opts := Options{HomeDir: home, MabuchiiBin: testBin}

	// Custom unmanaged file in ~/.omp/agent/extensions/mabuchii-hook.ts.
	ompPath := extHookTools[0].path(home)
	if err := os.MkdirAll(filepath.Dir(ompPath), 0o755); err != nil {
		t.Fatal(err)
	}
	custom := "// user-owned extension\nexport default function () {}\n"
	if err := os.WriteFile(ompPath, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlinked file in ~/.pi/agent/extensions/mabuchii-hook.ts.
	piPath := extHookTools[1].path(home)
	if err := os.MkdirAll(filepath.Dir(piPath), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "custom-pi.ts")
	if err := os.WriteFile(target, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, piPath); err != nil {
		t.Fatal(err)
	}

	// Status, Sync, and Purge must refuse and leave both untouched.
	for name, reps := range map[string][]HookReport{
		"status": Status(opts).Hooks,
	} {
		for _, tool := range []string{"omp", "pi"} {
			if r := state(t, reps, tool); r.State != HooksRefused {
				t.Fatalf("%s %s: got %+v, want refused", name, tool, r)
			}
		}
	}
	syncRep, err := Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"omp", "pi"} {
		if r := state(t, syncRep.Hooks, tool); r.State != HooksRefused || r.Changed {
			t.Fatalf("sync %s: got %+v, want refused unchanged", tool, r)
		}
	}
	purgeRep, err := Purge(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"omp", "pi"} {
		if r := state(t, purgeRep.Hooks, tool); r.State != HooksRefused || r.Changed {
			t.Fatalf("purge %s: got %+v, want refused unchanged", tool, r)
		}
	}

	if got, _ := os.ReadFile(ompPath); string(got) != custom {
		t.Fatalf("unmanaged omp file modified:\n%s", got)
	}
	if fi, err := os.Lstat(piPath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlinked pi file altered: %v", err)
	}
}

func TestOmpPiSessionStartPrimeInjectionExtension(t *testing.T) {
	for _, tool := range extHookTools {
		src := string(tool.render(testBin))
		for _, want := range []string{
			"parsePrimeOutput",
			"hookSpecificOutput?.additionalContext",
			`report("session_start", ctx, extra, true)`,
			`customType: "mabuchii-prime"`,
			"display: false",
			"pendingPrime = \"\"",
		} {
			if !strings.Contains(src, want) {
				t.Errorf("%s extension missing SessionStart prime injection snippet %q:\n%s", tool.name, want, src)
			}
		}
	}
}

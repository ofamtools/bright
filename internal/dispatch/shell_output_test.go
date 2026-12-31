package dispatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestShellOutputGivesBackWhatACommandWrote(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "")
	d, st, _ := newShellRunnerTestDispatcher(t, false)
	ctx, dir := context.Background(), t.TempDir()
	run := func(args map[string]any) (ShellOutput, error) {
		args["cwd"] = dir
		res, err := d.Execute(ctx, "shell.output", args)
		out, _ := res.Data.(ShellOutput)
		return out, err
	}
	if out, err := run(map[string]any{"command": "echo one; echo two >&2"}); err != nil || out.Stdout != "one\n" || out.Stderr != "two\n" {
		t.Errorf("got %+v, %v", out, err)
	}
	if out, err := run(map[string]any{"command": "echo part; echo why >&2; exit 3"}); err == nil || !strings.Contains(err.Error(), "why") || out.ExitCode != 3 || out.Stdout != "part\n" {
		t.Errorf("a failed command gave %+v, %v", out, err)
	}
	began := time.Now()
	if _, err := run(map[string]any{"command": "sleep 30 & sleep 30", "timeoutSeconds": 1}); err == nil || !strings.Contains(err.Error(), "longer than 1 second") || time.Since(began) > 10*time.Second {
		t.Errorf("a slow command ended after %s with %v", time.Since(began), err)
	}
	if out, err := run(map[string]any{"command": "head -c 300000 /dev/zero | tr '\\0' x"}); err != nil || !out.Cut || len(out.Stdout) != maxShellOutput {
		t.Errorf("a long output has %d bytes, cut %v, %v", len(out.Stdout), out.Cut, err)
	}
	if kept, err := st.List(ctx, domain.Query{Kind: "snippet"}); err != nil || len(kept) != 0 {
		t.Errorf("it kept %v, %v", kept, err)
	}
}

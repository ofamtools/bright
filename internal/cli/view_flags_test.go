package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// slot=value after the view changes its slots, - reads the JSON from standard input, and
// --help after a verb only prints help.
func TestCLIChangesAView(t *testing.T) {
	c := newCLI(t)
	run := func(stdin string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := c.runner.Execute(context.Background(), args, strings.NewReader(stdin), &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return out.String()
	}
	layout := func() string {
		rec, err := c.st.Get(context.Background(), domain.Ref{Kind: "view", ID: "repo.show"})
		if err != nil {
			t.Fatal(err)
		}
		return domain.FormatValue(rec.Props["layout"])
	}
	came := run("", "view", "export", "repo.show")
	if out := run("", "view", "set", "repo.show", "title=remote", "heading.branch=on {defaultBranch}"); !strings.Contains(out, "title shows remote") {
		t.Errorf("set says %q", out)
	}
	if got := layout(); !strings.Contains(got, "on {defaultBranch}") {
		t.Errorf("layout is %s", got)
	}
	if out := run("", "view", "set", "--help"); !strings.Contains(out, "--slot") {
		t.Errorf("help says %q", out)
	}
	var kept []string
	for _, line := range strings.Split(came, "\n") {
		if !strings.Contains(line, `"mark"`) {
			kept = append(kept, line)
		}
	}
	run(strings.Join(kept, "\n"), "view", "apply", "--content", "-")
	if got := layout(); strings.Contains(got, "on {defaultBranch}") {
		t.Errorf("apply left %s", got)
	}
}

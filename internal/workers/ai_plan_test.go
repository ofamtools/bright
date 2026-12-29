package workers

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestOnlyAPlanIsCalledAPlan(t *testing.T) {
	for status, want := range map[string]bool{
		`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}`:                                  true,
		`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":null}`:                                   false,
		`{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY","subscriptionType":"max"}`: false,
		`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"bedrock","subscriptionType":"max"}`:                                     false,
		`not JSON`: false,
	} {
		if got := planPays([]byte(status)); got != want {
			t.Errorf("%s: %v", status, got)
		}
	}
	price := 0.004
	if got := (domain.AICall{Price: &price}).PriceText(); got != "price: $0.004" {
		t.Error(got)
	}
}

func TestWhoPaysIsAskedOnce(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	script := `#!/bin/sh
echo x >> asked
[ -n "$ANTHROPIC_API_KEY" ] && echo '{"loggedIn":true,"authMethod":"api_key"}' && exit
echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !paidByPlan(t.Context(), "claude", program, dir, []string{"PATH=/bin:/usr/bin"})() {
			t.Error("a plan pays")
		}
	}
	if asked, _ := os.ReadFile(filepath.Join(dir, "asked")); string(asked) != "x\n" {
		t.Errorf("asked %q", asked)
	}
	fresh := newPlanAnswers()
	if fresh.ask(t.Context(), program, dir, []string{"PATH=/bin:/usr/bin", "ANTHROPIC_API_KEY=k"}) || paidByPlan(t.Context(), "codex", program, dir, nil)() {
		t.Error("no plan is known to pay")
	}
}

func TestAStoppedCallDoesNotWaitForWhoPays(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	write := func(script string) {
		if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("exec sleep 30\n")
	answers, env := newPlanAnswers(), []string{"PATH=/bin:/usr/bin"}
	stopped, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start, done := time.Now(), make(chan bool, 2)
	for range 2 {
		go func() { done <- answers.ask(stopped, program, dir, env) }()
	}
	if <-done || <-done || time.Since(start) > planLook/2 {
		t.Errorf("a stopped call waited %s", time.Since(start))
	}
	write(`echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'`)
	if !answers.ask(t.Context(), program, dir, env) {
		t.Error("an answer that was cut off must not be kept")
	}
}

func TestBackgroundWorkerLifecycleRaceClean(t *testing.T) {
	st := openSummaryTestStore(t)
	ts := NewTurnSummarizer(st)
	sorter := NewTopicSorter(st)
	ts.Start()
	sorter.Start()
	time.Sleep(20 * time.Millisecond)
	ts.Stop()
	sorter.Stop()
}

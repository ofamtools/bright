package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

type pullRig struct {
	*messageRig
	sent  []string
	fail  error
	asked int
}

func newPullRig(t *testing.T) *pullRig {
	r := &pullRig{messageRig: newMessageRig(t)}
	r.d.SetPullApprover(func(_ context.Context, repo, number string) error {
		r.sent = append(r.sent, repo+"#"+number)
		return r.fail
	})
	r.d.SetUIHandler(func(id string, _ map[string]any) (Result, bool, error) {
		if id == pullAskHook {
			r.asked++
		}
		return Result{}, id == pullAskHook, nil
	})
	for id, props := range map[string]map[string]any{
		"full":  {"title": "Print view", "repo": "acme/recipes", "number": 21, "status": "open"},
		"local": {"title": "No number yet", "status": "open"},
	} {
		if _, err := r.st.Create(t.Context(), "pr", id, props); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func (r *pullRig) status(id string) string {
	rec, err := r.st.Get(r.t.Context(), domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		r.t.Fatal(err)
	}
	return rec.StringProp("status")
}

func (r *pullRig) send(id string) error {
	r.owner = true
	defer func() { r.owner = false }()
	wait, err := r.d.SendPullApproval(r.t.Context(), id)
	if err != nil {
		return err
	}
	_, err = wait()
	return err
}

func TestAnAgentCannotApproveAPullRequest(t *testing.T) {
	r := newPullRig(t)
	for _, id := range []string{"full", "local"} {
		_, err := r.run(t.Context(), false, "pr.approve", map[string]any{"id": id, "confirmed": true, "yes": true, "force": true})
		if err == nil || !strings.Contains(err.Error(), "decision.ask") {
			t.Fatalf("%s: an agent's call must be refused and name decision.ask, got %v", id, err)
		}
	}
	if _, err := r.d.SendPullApproval(t.Context(), "full"); err == nil {
		t.Fatal("sending without the owner's hand must be refused")
	}
	if len(r.sent) != 0 || r.asked != 0 || r.status("full") != "open" || r.status("local") != "open" {
		t.Fatalf("sent %v, asked %d, status %q and %q: want nothing", r.sent, r.asked, r.status("full"), r.status("local"))
	}
}

func TestTheOwnersKeyAsksAndOnlyTheYesSends(t *testing.T) {
	r := newPullRig(t)
	r.must(true, "pr.approve", map[string]any{"id": "full"})
	if r.asked != 1 || len(r.sent) != 0 || r.status("full") != "open" {
		t.Fatalf("the action must only ask: asked %d, sent %v, status %q", r.asked, r.sent, r.status("full"))
	}
	r.fail = errors.New("GitHub refused: you cannot approve your own pull request")
	if err := r.send("full"); err == nil || !strings.Contains(err.Error(), "your own") || r.status("full") != "open" {
		t.Fatalf("a refusal must say why and leave the status: %v, %q", err, r.status("full"))
	}
	r.fail = nil
	if err := r.send("full"); err != nil || r.status("full") != "approved" {
		t.Fatalf("after the yes: %v, status %q", err, r.status("full"))
	}
	if got := strings.Join(r.sent, " "); got != "acme/recipes#21 acme/recipes#21" {
		t.Fatalf("sent %q", got)
	}
}

func TestASecondYesWhileSendingSendsNothing(t *testing.T) {
	r := newPullRig(t)
	gate, calls := make(chan struct{}), 0
	r.d.SetPullApprover(func(context.Context, string, string) error { calls++; <-gate; return nil })
	r.owner = true
	defer func() { r.owner = false }()
	wait, err := r.d.SendPullApproval(t.Context(), "full")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.d.SendPullApproval(t.Context(), "full"); err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("a second yes must be refused, got %v", err)
	}
	if _, err := r.d.Execute(t.Context(), "pr.approve", map[string]any{"id": "full"}); err == nil || r.asked != 0 {
		t.Fatalf("the key must not ask again meanwhile: %v, asked %d", err, r.asked)
	}
	close(gate)
	if _, err := wait(); err != nil || calls != 1 || r.status("full") != "approved" {
		t.Fatalf("after it: %v, calls %d, status %q", err, calls, r.status("full"))
	}
}

func TestAPullRequestInMabuchiiOnlyIsMarkedAndSaysSo(t *testing.T) {
	r := newPullRig(t)
	res := r.must(true, "pr.approve", map[string]any{"id": "local"})
	if res.Message != "Marked approved in Mabuchii only: it has no repo and number, so nothing was sent to GitHub" || r.status("local") != "approved" || r.asked != 0 || len(r.sent) != 0 {
		t.Fatalf("message %q, status %q, asked %d, sent %v", res.Message, r.status("local"), r.asked, r.sent)
	}
	for id, props := range map[string]map[string]any{
		"norepo":   {"title": "a", "number": 7, "status": "open"},
		"nonumber": {"title": "b", "repo": "acme/recipes", "status": "open"},
		"onlyurl":  {"title": "c", "url": "https://example.test/acme/recipes/pull/7", "status": "open"},
	} {
		if _, err := r.st.Create(t.Context(), "pr", id, props); err != nil {
			t.Fatal(err)
		}
		if _, err := r.run(t.Context(), true, "pr.approve", map[string]any{"id": id}); err == nil || r.status(id) != "open" {
			t.Fatalf("%s: a record that is not whole must not be marked: %v, status %q", id, err, r.status(id))
		}
	}
	if r.asked != 0 || len(r.sent) != 0 {
		t.Fatalf("asked %d, sent %v", r.asked, r.sent)
	}
}

func TestGhThatMayNotRunSaysSoAndApprovesNothing(t *testing.T) {
	r := newPullRig(t)
	r.d.SetPullApprover(nil) // the real one; tests may not run gh
	if err := r.send("full"); err == nil || !strings.Contains(err.Error(), "not approved") || r.status("full") != "open" {
		t.Fatalf("got %v, status %q", err, r.status("full"))
	}
}

func TestTheAccountIsReadFromGhsOwnFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", dir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	hosts := "example.test:\n    user: other\ngithub.com:\n    users:\n        jo-work:\n        jo-home:\n    git_protocol: ssh\n    user: jo-work\n"
	if err := os.WriteFile(filepath.Join(dir, "hosts.yml"), []byte(hosts), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ghAccount(); got != "jo-work" {
		t.Fatalf("account = %q", got)
	}
	t.Setenv("GH_TOKEN", "x")
	if got := ghAccount(); got != "" {
		t.Fatalf("with a token from the environment the account is not known, got %q", got)
	}
}

package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"bright/internal/domain"
)

// An approval is seen by other people, so it goes out only after the owner said yes to a question
// on the screen. pr.approve asks; ApprovePull sends, and no action or argument reaches it.

const (
	pullAskHook    = "pr.approve.ask"
	pullSendLimit  = 15 * time.Second
	pullAgentAsked = "nothing was sent: only the owner can approve a pull request, with the key a on it. Ask the owner with decision.ask and say which pull request"
)

// PullApproval is what the owner is asked before an approval goes out.
type PullApproval struct {
	ID      string
	Title   string
	Repo    string
	Number  string
	Account string // the GitHub login it is sent as; empty when that is not known without asking GitHub
}

// PullApprover sends one approval, and says why when it could not.
type PullApprover func(ctx context.Context, repo, number string) error

// SetPullApprover replaces the way an approval is sent. Tests use it; nil brings gh back.
func (d *Dispatcher) SetPullApprover(fn PullApprover) {
	d.mu.Lock()
	d.pullApprover = fn
	d.mu.Unlock()
}

// PlanPullApproval reads what the question shows. It fails when there is nothing to send.
func (d *Dispatcher) PlanPullApproval(ctx context.Context, id string) (PullApproval, error) {
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return PullApproval{}, err
	}
	plan := PullApproval{ID: rec.ID, Title: rec.Title(), Repo: rec.StringProp("repo"), Number: rec.StringProp("number")}
	if plan.Repo == "" || plan.Number == "" || plan.Number == "0" {
		return plan, errors.New("nothing to send: this pull request has no repo and number, so GitHub cannot be told. It was not approved")
	}
	plan.Account = ghAccount()
	return plan, nil
}

// askPullApproval is the action pr.approve: it opens the question for the owner and sends nothing.
func (d *Dispatcher) askPullApproval(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	plan, err := d.PlanPullApproval(ctx, strArg(args, "id"))
	if err != nil {
		return Result{}, err
	}
	if !d.byOwner(ctx) {
		return Result{}, errors.New(pullAgentAsked)
	}
	d.mu.RLock()
	hook := d.uiHook
	d.mu.RUnlock()
	if hook == nil {
		return Result{}, errors.New("nothing was sent: there is no screen to ask you on. Press a on the pull request in Bright")
	}
	if _, handled, err := hook(pullAskHook, map[string]any{"id": plan.ID}); err != nil || !handled {
		return Result{}, cmp.Or(err, errors.New("nothing was sent: the question could not be shown"))
	}
	return Result{ActionID: actionID, Message: "Nothing is sent until you say so"}, nil
}

// ApprovePull sends the approval after the owner's yes in the question. The record says
// "approved" only when GitHub took it.
func (d *Dispatcher) ApprovePull(ctx context.Context, id string) (Result, error) {
	if !d.byOwner(ctx) {
		return Result{}, errors.New(pullAgentAsked)
	}
	plan, err := d.PlanPullApproval(ctx, id)
	if err != nil {
		return Result{}, err
	}
	d.mu.RLock()
	send := d.pullApprover
	d.mu.RUnlock()
	if send == nil {
		send = ghApprove
	}
	sendCtx, cancel := context.WithTimeout(ctx, pullSendLimit)
	defer cancel()
	if err := send(sendCtx, plan.Repo, plan.Number); err != nil {
		return Result{}, fmt.Errorf("not approved: %w. %s #%s is as it was", err, plan.Repo, plan.Number)
	}
	updated, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "pr", ID: plan.ID}, "status", "approved")
	if err != nil {
		return Result{}, fmt.Errorf("GitHub has the approval, but the record could not be changed: %w", err)
	}
	return Result{ActionID: "pr.approve", Message: fmt.Sprintf("Approved %s #%s on GitHub", plan.Repo, plan.Number), Data: updated}, nil
}

func ghApprove(ctx context.Context, repo, number string) error {
	if noExec() {
		return errors.New("Bright may not run gh here")
	}
	bin, err := exec.LookPath("gh")
	if err != nil {
		return errors.New("gh is not installed")
	}
	out, err := exec.CommandContext(ctx, bin, "pr", "review", number, "-R", repo, "--approve").CombinedOutput()
	if err == nil {
		return nil
	}
	text := strings.TrimSpace(string(out))
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("GitHub did not answer in %d seconds", int(pullSendLimit.Seconds()))
	case strings.Contains(text, "gh auth login"):
		return errors.New("gh is not logged in (gh auth login)")
	case text == "":
		return fmt.Errorf("gh failed (%v)", err)
	}
	line, _, _ := strings.Cut(text, "\n")
	return errors.New("GitHub refused: " + line)
}

// ghAccount is the login gh uses for github.com, read from its own file: no call to GitHub.
func ghAccount() string {
	if os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" {
		return "" // a token from the environment wins, and does not say whose it is
	}
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		if noExec() {
			return ""
		}
		if dir = os.Getenv("XDG_CONFIG_HOME"); dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			dir = filepath.Join(home, ".config")
		}
		dir = filepath.Join(dir, "gh")
	}
	data, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return ""
	}
	inHost := false
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" && line[0] != ' ' && line[0] != '\t' {
			inHost = strings.TrimSpace(line) == "github.com:"
			continue
		}
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "user:"); ok && inHost {
			return strings.Trim(strings.TrimSpace(name), `"'`)
		}
	}
	return ""
}

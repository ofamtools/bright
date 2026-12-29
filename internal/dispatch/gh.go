package dispatch

import (
	"context"
	"os"
	"os/exec"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/ghcli"
)

func (d *Dispatcher) ghConfig(ctx context.Context) ghcli.Config {
	return ghcli.Config{
		Bin:       strings.TrimSpace(d.settingText(ctx, domain.GHBinSetting)),
		Cwd:       strings.TrimSpace(d.settingText(ctx, domain.GHCwdSetting)),
		ConfigDir: strings.TrimSpace(d.settingText(ctx, domain.GHConfigDirSetting)),
		Host:      strings.TrimSpace(d.settingText(ctx, domain.GHHostSetting)),
	}
}

func (d *Dispatcher) ghCommand(ctx context.Context, dir string, args ...string) (*exec.Cmd, string, error) {
	return ghcli.Command(ctx, d.ghConfig(ctx), dir, args...)
}

// resolveGHDir picks the first non-empty directory from candidates (expanding ~),
// falling back to os.Getwd().
func resolveGHDir(candidates ...string) string {
	for _, raw := range candidates {
		if resolved := strings.TrimSpace(domain.ResolveCwd(raw)); resolved != "" {
			return resolved
		}
	}
	cwd, _ := os.Getwd()
	return cwd
}

// resolvePRCwd determines the working directory for a gh command acting on a PR record.
// When preferConfigured is true (commands that target a repo explicitly via -R), setting:gh.cwd
// takes precedence over inferred record directories; explicit per-call cwd always wins.
func (d *Dispatcher) resolvePRCwd(ctx context.Context, explicitCwd string, rec domain.Record, preferConfigured bool) string {
	cfgCwd := strings.TrimSpace(d.settingText(ctx, domain.GHCwdSetting))
	wtPath := ""
	if wtID := rec.StringProp("worktreeId"); wtID != "" {
		if wt, err := d.store.Get(ctx, domain.Ref{Kind: "worktree", ID: wtID}); err == nil {
			wtPath = wt.StringProp("path")
		}
	}
	repoPath := ""
	if repoID := rec.StringProp("repoId"); repoID != "" {
		if repo, err := d.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID}); err == nil {
			repoPath = repo.StringProp("path")
		}
	}
	taskCwd := ""
	if taskID := rec.StringProp("taskId"); taskID != "" {
		if tk, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskCwd = tk.StringProp("cwd")
		}
	}
	paneCwd := ""
	if paneID := rec.StringProp("paneId"); paneID != "" {
		if pn, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			paneCwd = pn.StringProp("cwd")
		}
	}
	prCwd := rec.StringProp("cwd")
	if preferConfigured {
		return resolveGHDir(explicitCwd, cfgCwd, prCwd, wtPath, repoPath, taskCwd, paneCwd)
	}
	return resolveGHDir(explicitCwd, prCwd, wtPath, repoPath, taskCwd, cfgCwd, paneCwd)
}

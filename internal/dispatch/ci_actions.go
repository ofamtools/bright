package dispatch

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/ciwatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/ghcli"
)

func (d *Dispatcher) dispatchCI(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "ci.check":
		res, err := d.ciWatchRunner().Check(ctx, ciwatch.CheckOptions{
			RepoID:   strArg(args, "repoId"),
			Workflow: strArg(args, "workflow"),
			DryRun:   boolArg(args, "dryRun", false),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  res.Status,
			Done:     res,
		}, nil
	}
	return Result{}, fmt.Errorf("unknown ci action %q", actionID)
}

func (d *Dispatcher) ciWatchRunner() *ciwatch.Watcher {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ciWatcher == nil {
		runner := ciwatch.GHRunnerFunc(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
			cmd, bin, err := ghcli.Command(ctx, d.ghConfig(ctx), dir, args...)
			if err != nil {
				return nil, err
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, runErr := cmd.Output()
			if runErr != nil {
				msg := strings.TrimSpace(stderr.String())
				if msg == "" {
					msg = strings.TrimSpace(string(out))
				}
				if msg != "" {
					return nil, fmt.Errorf("%s %s: %w (%s)", bin, strings.Join(args, " "), runErr, msg)
				}
				return nil, fmt.Errorf("%s %s: %w", bin, strings.Join(args, " "), runErr)
			}
			return out, nil
		})
		spawn := func(ctx context.Context, args map[string]any) (domain.Record, error) {
			res, err := d.Execute(ctx, "pane.spawn", args)
			if err != nil {
				return domain.Record{}, err
			}
			if rec, ok := res.Done.(domain.Record); ok {
				return rec, nil
			}
			if rec, ok := res.Data.(domain.Record); ok {
				return rec, nil
			}
			return domain.Record{}, nil
		}
		d.ciWatcher = ciwatch.NewWatcher(d.store, d.mux, runner, spawn)
	}
	return d.ciWatcher
}

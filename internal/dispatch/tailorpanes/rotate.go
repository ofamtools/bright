package tailorpanes

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
)

const (
	SettingPaneRotateTimeoutSec  = "pane.rotate_timeout_sec"
	SettingPaneRotateResetWaitMs = "pane.rotate_reset_wait_ms"
	SettingPaneRotatePollMs      = "pane.rotate_poll_ms"
	defaultRotateTimeoutSec      = 60
	defaultRotateResetWaitMs     = 1500
	defaultRotatePollMs          = 200
)

type paneReadier interface{ Ready(paneID string) bool }
type paneBoxReplacer interface {
	ClearAndDeliver(paneID, text string, submit bool) (bool, error)
}
type paneDeliverer interface {
	Deliver(paneID, text string, submit, force bool) (bool, error)
}

func runPaneRotate(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.rotate", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	mode := strings.ToLower(cmp.Or(tailorkit.StrArg(args, "mode"), "clear"))
	if mode != "clear" && mode != "compact" {
		return tailorkit.Outcome{}, fmt.Errorf("pane.rotate: invalid mode %q (expected \"clear\" or \"compact\")", mode)
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if env.Mux == nil {
		return tailorkit.Outcome{}, errors.New("pane.rotate: no live multiplexer connected")
	}
	info, ok := env.Mux.Get(id)
	if !ok || !info.Alive {
		return tailorkit.Outcome{}, fmt.Errorf("pane %q (%s) is not running; use pane.resume_new or pane.restart instead", pane.Title(), id)
	}
	handoffPath := tailorkit.StrArg(args, "handoffPath")
	resumePrompt, err := buildRotatePrompt(tailorkit.StrArg(args, "prompt"), handoffPath, cmp.Or(info.Cwd, pane.StringProp("cwd")))
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	timeoutSec := rotateSettingInt(ctx, env.Store, SettingPaneRotateTimeoutSec, defaultRotateTimeoutSec, 1)
	if v := tailorkit.IntArg(args, "timeoutSec", 0); v > 0 {
		timeoutSec = v
	}
	resetWait := time.Duration(rotateSettingInt(ctx, env.Store, SettingPaneRotateResetWaitMs, defaultRotateResetWaitMs, 0)) * time.Millisecond
	poll := time.Duration(rotateSettingInt(ctx, env.Store, SettingPaneRotatePollMs, defaultRotatePollMs, 10)) * time.Millisecond
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	if err := waitForPaneIdle(ctx, env.Mux, id, deadline, poll); err != nil {
		return tailorkit.Outcome{}, err
	}
	cmd := "/" + mode
	if err := deliverRotateCommand(env.Mux, id, cmd); err != nil {
		return tailorkit.Outcome{}, err
	}
	if resetWait > 0 {
		select {
		case <-ctx.Done():
			return tailorkit.Outcome{}, ctx.Err()
		case <-time.After(resetWait):
		}
	}
	if err := waitForPaneIdle(ctx, env.Mux, id, deadline, poll); err != nil {
		return tailorkit.Outcome{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = env.Store.Patch(ctx, pane.Ref(), map[string]any{"lastRotatedAt": now, "lastRotateMode": mode})

	done := map[string]any{"paneId": id, "mode": mode, "command": cmd, "rotatedAt": now, "handoffPath": handoffPath, "prompt": resumePrompt}
	var warnings []string
	msg := fmt.Sprintf("Rotated %s in place (%s)", pane.Title(), cmd)
	if resumePrompt != "" {
		sendRes, err := env.Execute(ctx, "pane.send", map[string]any{"id": id, "text": resumePrompt, "submit": true})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		done["send"], warnings = sendRes.Done, sendRes.Warnings
		msg += " and delivered resume prompt"
	} else if turnRec, terr := turns.For(env.Store).Begin(ctx, turns.BeginInput{
		PaneID: id, TaskID: pane.StringProp("taskId"), LaneID: pane.StringProp("laneId"),
		Harness: pane.StringProp("harness"), Role: "system", Status: "done",
		Title: fmt.Sprintf("Rotate context (%s)", cmd), Prompt: cmd, InitiatedBy: domain.TurnInitiatedBySystem, Unread: false,
		Extra: map[string]any{"rotateMode": mode, "summary": fmt.Sprintf("Rotated pane context in place via %s", cmd)},
	}); terr == nil && turnRec.ID != "" {
		done["turn"] = turnRec
	}
	return tailorkit.Outcome{Message: msg, Done: done, Warnings: warnings}, nil
}

func buildRotatePrompt(prompt, handoffPath, paneCwd string) (string, error) {
	if handoffPath == "" {
		return prompt, nil
	}
	resolved := handoffPath
	if strings.HasPrefix(resolved, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			resolved = filepath.Join(home, resolved[2:])
		}
	} else if !filepath.IsAbs(resolved) && paneCwd != "" {
		resolved = filepath.Join(paneCwd, resolved)
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("pane.rotate: handoff file %q not found: %w", handoffPath, err)
	}
	if fi.IsDir() {
		return "", fmt.Errorf("pane.rotate: handoff path %q is a directory", handoffPath)
	}
	if prompt == "" {
		return fmt.Sprintf("Read %s and resume the work described in that handoff.", handoffPath), nil
	}
	return fmt.Sprintf("Read %s for handoff context, then:\n\n%s", handoffPath, prompt), nil
}

func rotateSettingInt(ctx context.Context, st *store.Store, id string, fallback, minVal int) int {
	if st != nil {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil && rec.Props["value"] != nil {
			if n := rec.IntProp("value"); n >= minVal {
				return n
			}
		}
	}
	return fallback
}

func waitForPaneIdle(ctx context.Context, m mux.Backend, paneID string, deadline time.Time, poll time.Duration) error {
	for {
		info, ok := m.Get(paneID)
		if !ok || !info.Alive {
			return fmt.Errorf("pane %s exited while waiting for idle; use pane.resume_new or pane.restart instead", paneID)
		}
		if r, ok := m.(paneReadier); ok && r.Ready(paneID) {
			return nil
		} else if !ok {
			if st := strings.ToLower(strings.TrimSpace(info.Status)); st == "" || st == "idle" {
				return nil
			}
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return fmt.Errorf("pane.rotate: timed out waiting for pane %s to become idle", paneID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(poll, rem)):
		}
	}
}

func deliverRotateCommand(m mux.Backend, paneID, cmd string) error {
	var sent bool
	var err error
	switch d := m.(type) {
	case paneBoxReplacer:
		sent, err = d.ClearAndDeliver(paneID, cmd, true)
	case paneDeliverer:
		sent, err = d.Deliver(paneID, cmd, true, true)
	default:
		return m.SendLine(paneID, cmd, true)
	}
	if err != nil {
		return err
	}
	if !sent {
		return fmt.Errorf("pane.rotate: pane %s did not accept %s", paneID, cmd)
	}
	return nil
}

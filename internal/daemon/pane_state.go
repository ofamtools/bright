package daemon

// What the daemon saves of its live panes, and what it does when one changes.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
)

func (s *Server) paneRuntimeProps(ctx context.Context, info mux.PaneInfo) (props map[string]any, statusOrMetaChanged, termChanged bool) {
	props = map[string]any{
		"harness":   info.Harness,
		"model":     info.Model,
		"runStatus": info.Status,
		"command":   info.Command,
		"cwd":       info.Cwd,
	}
	if info.TermStatus != "" {
		props["termStatus"] = info.TermStatus
	}
	existing, err := s.store.Get(ctx, domain.Ref{Kind: "pane", ID: info.ID})
	if err != nil {
		// New pane record: seed spawn-time title, taskId, laneId, and projectId.
		props["title"] = info.Title
		props["taskId"] = info.TaskID
		if info.LaneID != "" {
			props["laneId"] = info.LaneID
		}
		if info.ProjectID != "" {
			props["projectId"] = info.ProjectID
		}
		return props, true, info.TermStatus != ""
	}
	// Preserve user-edited title and reassigned taskId/laneId/projectId on existing pane records.
	if strings.TrimSpace(existing.StringProp("title")) == "" && info.Title != "" {
		props["title"] = info.Title
	}
	if _, hasTask := existing.Props["taskId"]; !hasTask && info.TaskID != "" {
		props["taskId"] = info.TaskID
	}
	if _, hasLane := existing.Props["laneId"]; !hasLane && info.LaneID != "" {
		props["laneId"] = info.LaneID
	}
	if _, hasProj := existing.Props["projectId"]; !hasProj && info.ProjectID != "" {
		props["projectId"] = info.ProjectID
	}
	if existing.BoolProp("archived") {
		props["runStatus"] = "archived"
	} else if info.Status != "running" && existing.StringProp("runStatus") == "running" {
		props[domain.LastWorkProp] = time.Now().UTC().Format(time.RFC3339Nano)
	}
	statusOrMetaChanged = existing.StringProp("runStatus") != fmt.Sprint(props["runStatus"]) ||
		existing.StringProp("harness") != info.Harness ||
		existing.StringProp("model") != info.Model ||
		existing.StringProp("command") != info.Command ||
		existing.StringProp("cwd") != info.Cwd
	termChanged = info.TermStatus != "" && existing.StringProp("termStatus") != info.TermStatus
	// Idle PTY repaints or typing echoes may toggle termStatus without running work;
	// keep pane.updatedAt intact unless runStatus/metadata changed or the pane is running.
	if !statusOrMetaChanged && info.Status != "running" {
		props["updatedAt"] = existing.UpdatedAt
	}
	return props, statusOrMetaChanged, termChanged
}

func (s *Server) flushPanesToStore() {
	if s.store == nil || s.mux == nil {
		return
	}
	ctx, cancel := context.WithTimeout(domain.WithBackgroundOrigin(context.Background(), "Daemon"), 2*time.Second)
	defer cancel()
	for _, info := range s.mux.List() {
		props, _, _ := s.paneRuntimeProps(ctx, info)
		if plainText, err := s.mux.SnapshotText(info.ID); err == nil {
			if tail := signals.CleanTerminalCapture(plainText, 24); tail != "" {
				// Preserve structured hook lastOutput if already captured by a hook.
				if existing, gerr := s.store.Get(ctx, domain.Ref{Kind: "pane", ID: info.ID}); gerr != nil ||
					existing.StringProp("captureSource") != "hook" ||
					strings.TrimSpace(existing.StringProp("lastOutput")) == "" {
					props["lastOutput"] = tail
				}
			}
		}
		_, _ = s.store.Upsert(ctx, "pane", info.ID, props)
	}
}

// activeEvery is how often steady output from a running pane moves its "last changed" time.
// Open windows have the exact time of the last output from the daemon while running.
const activeEvery = 5 * time.Second

func (s *Server) onPaneStateChange(info mux.PaneInfo, plainText string) {
	if s.stopping.Load() || !s.work.begin() {
		return
	}
	defer s.work.end()
	ctx := domain.WithBackgroundOrigin(context.Background(), "Daemon")
	props, statusOrMetaChanged, termChanged := s.paneRuntimeProps(ctx, info)
	paneRec, _ := s.store.Upsert(ctx, "pane", info.ID, props)
	if info.Status == "running" && time.Since(paneRec.UpdatedAt) >= activeEvery {
		// Only active running output advances updatedAt; idle PTY repaints never do.
		_, _ = s.store.SetProperty(ctx, paneRec.Ref(), "updatedAt", time.Now().UTC().Format(time.RFC3339Nano))
	}
	taskID := strings.TrimSpace(info.TaskID)
	if taskID == "" {
		taskID = strings.TrimSpace(paneRec.StringProp("taskId"))
	}

	s.updateTurn(ctx, info, plainText)

	if s.signals != nil && !info.Alive && s.signals.ClearSubagents(info.ID) {
		s.broadcastSubagents()
	}
	if s.signals != nil && plainText != "" {
		s.signals.ScanScreen(store.Capturing(ctx), info.ID, taskID, plainText, signals.NewTyping(info.Unsent, info.Box == mux.BoxUnsure))
	}
	if statusOrMetaChanged || termChanged || info.Status == "running" {
		s.broadcast(pushEvent{Event: "panes", PaneID: info.ID, Panes: s.mux.List()})
	}
}

package signals

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

const (
	// SettingTrackTurnGit controls automatic worktree changed-file & HEAD tracking on turn_end.
	SettingTrackTurnGit = "coordination.track_turn_git"

	// SettingAutoMailClashes controls automatic clash notification messages when active
	// worktrees in the same repo overlap on one or more files.
	SettingAutoMailClashes = "coordination.auto_mail_clashes"

	turnGitTimeout = 5 * time.Second
)

// TurnGitReader reads changed files and HEAD commit for a worktree path.
type TurnGitReader func(ctx context.Context, wtPath, defaultBranch string, merged bool) (files []string, head string, err error)

// SetTurnGitReader overrides git inspection for deterministic tests. Passing nil restores
// the default gittrack-backed reader.
func (e *Extractor) SetTurnGitReader(fn TurnGitReader) {
	e.mu.Lock()
	e.turnGitReader = fn
	e.mu.Unlock()
}

// WaitTurnGit waits for any in-flight asynchronous turn_end git tracking goroutines.
func (e *Extractor) WaitTurnGit() {
	e.turnGitWG.Wait()
}

func (e *Extractor) readTurnGit(ctx context.Context, wtPath, defaultBranch string, merged bool) ([]string, string, error) {
	e.mu.Lock()
	fn := e.turnGitReader
	e.mu.Unlock()
	if fn != nil {
		return fn(ctx, wtPath, defaultBranch, merged)
	}
	files, err := gittrack.ChangedFiles(ctx, wtPath, defaultBranch, merged)
	if err != nil {
		return nil, "", err
	}
	head, _ := gittrack.HeadCommit(ctx, wtPath)
	return files, head, nil
}

func (e *Extractor) hasCustomTurnGitReader() bool {
	e.mu.Lock()
	ok := e.turnGitReader != nil
	e.mu.Unlock()
	return ok
}

// scheduleTurnGit runs turn_end git tracking asynchronously when the pane has a tracked
// worktree, or synchronously when a test reader is injected.
func (e *Extractor) scheduleTurnGit(ctx context.Context, paneID, turnID, laneID string) {
	if e.store == nil || strings.TrimSpace(paneID) == "" {
		return
	}
	if !e.store.SettingBool(ctx, SettingTrackTurnGit, true) {
		return
	}
	pane, wt, repo, ok := e.resolvePaneWorktree(ctx, paneID)
	if !ok {
		return
	}
	if e.hasCustomTurnGitReader() {
		e.applyTurnGit(ctx, pane, wt, repo, turnID, laneID)
		return
	}
	bgCtx := domain.WithBackgroundOrigin(context.WithoutCancel(ctx), "Signals")
	e.turnGitWG.Add(1)
	go func() {
		defer e.turnGitWG.Done()
		runCtx, cancel := context.WithTimeout(bgCtx, turnGitTimeout)
		defer cancel()
		e.applyTurnGit(runCtx, pane, wt, repo, turnID, laneID)
	}()
}

// TrackTurnGit synchronously reads the pane's worktree changed files + HEAD once,
// persists them onto turn.touchedFiles, worktree.changedFiles, and lane.files, and
// auto-mails newly colliding sibling panes (and orchestrators) when enabled.
func (e *Extractor) TrackTurnGit(ctx context.Context, paneID, turnID, laneID string) {
	if e.store == nil || strings.TrimSpace(paneID) == "" {
		return
	}
	if !e.store.SettingBool(ctx, SettingTrackTurnGit, true) {
		return
	}
	pane, wt, repo, ok := e.resolvePaneWorktree(ctx, paneID)
	if !ok {
		return
	}
	e.applyTurnGit(ctx, pane, wt, repo, turnID, laneID)
}

func (e *Extractor) resolvePaneWorktree(ctx context.Context, paneID string) (pane, wt, repo domain.Record, ok bool) {
	p, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil || p.BoolProp("archived") {
		return pane, wt, repo, false
	}
	pane = p
	if wtID := strings.TrimSpace(p.StringProp("worktreeId")); wtID != "" {
		if rec, gerr := e.store.Get(ctx, domain.Ref{Kind: "worktree", ID: wtID}); gerr == nil && activeTrackedWorktree(rec) {
			wt = rec
		}
	}
	if wt.ID == "" {
		if dir := gittrack.Canonical(domain.ResolveCwd(strings.TrimSpace(p.StringProp("cwd")))); dir != "" {
			if all, lerr := e.store.List(ctx, domain.Query{Kind: "worktree"}); lerr == nil {
				for _, cand := range all {
					if !activeTrackedWorktree(cand) {
						continue
					}
					cp := gittrack.Canonical(cand.StringProp("path"))
					if cp != "" && (dir == cp || strings.HasPrefix(dir, strings.TrimSuffix(cp, "/")+"/")) && len(cp) > len(wt.StringProp("path")) {
						wt = cand
					}
				}
			}
		}
	}
	if wt.ID == "" || strings.TrimSpace(wt.StringProp("path")) == "" {
		return pane, wt, repo, false
	}
	if repoID := strings.TrimSpace(wt.StringProp("repoId")); repoID != "" {
		if r, gerr := e.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID}); gerr == nil {
			repo = r
		}
	}
	return pane, wt, repo, true
}

func activeTrackedWorktree(wt domain.Record) bool {
	return wt.ID != "" && !wt.BoolProp("archived") && wt.StringProp("status") != "removed" && strings.TrimSpace(wt.StringProp("path")) != ""
}

func (e *Extractor) applyTurnGit(ctx context.Context, pane, wt, repo domain.Record, turnID, laneID string) {
	defaultBranch := cmp.Or(strings.TrimSpace(repo.StringProp("defaultBranch")), "main")
	rawFiles, head, err := e.readTurnGit(ctx, wt.StringProp("path"), defaultBranch, wt.BoolProp("merged"))
	if err != nil {
		return
	}
	files := normalizeFileList(rawFiles)

	wtPatch := map[string]any{"changedFiles": files}
	if head = strings.TrimSpace(head); head != "" {
		wtPatch["headCommit"] = head
	}
	if updatedWT, perr := e.store.Patch(ctx, wt.Ref(), wtPatch); perr == nil {
		wt = updatedWT
	}

	if turnID = strings.TrimSpace(turnID); turnID != "" && len(files) > 0 {
		if tr, gerr := e.store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID}); gerr == nil {
			merged := normalizeFileList(append(domain.RecordStringSlice(tr.Props["touchedFiles"]), files...))
			patch := map[string]any{"touchedFiles": merged}
			if head != "" {
				patch["headCommit"] = head
			}
			_, _ = e.store.Patch(ctx, tr.Ref(), patch)
		}
	}

	laneID = cmp.Or(strings.TrimSpace(laneID), strings.TrimSpace(pane.StringProp("laneId")))
	if laneID != "" && len(files) > 0 {
		if lane, gerr := e.store.Get(ctx, domain.Ref{Kind: "lane", ID: laneID}); gerr == nil && !lane.BoolProp("archived") {
			existing := domain.ParsePaths(lane.StringProp("files"), cmp.Or(wt.StringProp("path"), repo.StringProp("path")))
			merged := normalizeFileList(append(existing, files...))
			joined := strings.Join(merged, ", ")
			if joined != strings.TrimSpace(lane.StringProp("files")) {
				_, _ = e.store.Patch(ctx, lane.Ref(), map[string]any{"files": joined})
			}
		}
	}

	if len(files) == 0 || strings.TrimSpace(wt.StringProp("repoId")) == "" {
		return
	}
	if !e.store.SettingBool(ctx, SettingAutoMailClashes, true) {
		return
	}
	e.notifyWorktreeClashes(ctx, pane, wt)
}

func (e *Extractor) notifyWorktreeClashes(ctx context.Context, sourcePane, wt domain.Record) {
	repoID := strings.TrimSpace(wt.StringProp("repoId"))
	worktrees, err := e.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"repoId": repoID}})
	if err != nil || len(worktrees) < 2 {
		return
	}
	lanes, _ := e.store.List(ctx, domain.Query{Kind: "lane", IncludeArchived: true})
	clashes := coordination.DetectWorktreeClashes(worktrees, lanes)
	if len(clashes) == 0 {
		return
	}
	panes, _ := e.store.List(ctx, domain.Query{Kind: "pane"})
	panesByID := make(map[string]domain.Record, len(panes))
	panesByWT := map[string][]string{}
	for _, p := range panes {
		if p.BoolProp("archived") {
			continue
		}
		panesByID[p.ID] = p
		if wtID := strings.TrimSpace(p.StringProp("worktreeId")); wtID != "" {
			panesByWT[wtID] = append(panesByWT[wtID], p.ID)
		}
	}
	for id := range panesByWT {
		slices.Sort(panesByWT[id])
	}

	now := e.now().UTC().Format(time.RFC3339)
	for _, clash := range clashes {
		if clash.WorktreeAID != wt.ID && clash.WorktreeBID != wt.ID {
			continue
		}
		e.mu.Lock()
		if e.clashNotified == nil {
			e.clashNotified = map[string]bool{}
		}
		freshFiles := coordination.FilterNewClashFiles(clash, e.clashNotified)
		e.mu.Unlock()
		if len(freshFiles) == 0 {
			continue
		}
		fileList := strings.Join(freshFiles, ", ")
		branchA := cmp.Or(clash.BranchA, clash.WorktreeAID)
		branchB := cmp.Or(clash.BranchB, clash.WorktreeBID)

		panesA := activeSidePanes(panesByWT[clash.WorktreeAID], clash.PaneAID, panesByID)
		panesB := activeSidePanes(panesByWT[clash.WorktreeBID], clash.PaneBID, panesByID)
		sent := map[string]bool{}

		sendNotice := func(targetPaneID, laneID, text string) {
			if targetPaneID == "" || sent[targetPaneID] {
				return
			}
			targetPane, ok := panesByID[targetPaneID]
			if !ok {
				return
			}
			sent[targetPaneID] = true
			idemKey := fmt.Sprintf("clash:%s:%s:%s:%s", clash.WorktreeAID, clash.WorktreeBID, targetPaneID, fileList)
			props := map[string]any{
				"title":          fmt.Sprintf("File clash: %s", fileList),
				"text":           text,
				"state":          domain.MessageWaiting,
				"from":           "Coordination",
				"fromPaneId":     sourcePane.ID,
				"paneId":         targetPaneID,
				"submit":         true,
				"feed":           false,
				"arrivedAt":      now,
				"idempotencyKey": idemKey,
			}
			if tid := strings.TrimSpace(targetPane.StringProp("taskId")); tid != "" {
				props["taskId"] = tid
			}
			if lid := cmp.Or(laneID, strings.TrimSpace(targetPane.StringProp("laneId"))); lid != "" {
				props["laneId"] = lid
			}
			_, _ = e.store.Create(ctx, "message", domain.NewID("message"), props)
		}

		for _, pid := range panesA {
			text := fmt.Sprintf("File clash with sibling branch %s (%s): %s. Coordinate before editing further or rebase once merged.", branchB, clash.WorktreeBID, fileList)
			sendNotice(pid, clash.LaneAID, text)
		}
		for _, pid := range panesB {
			text := fmt.Sprintf("File clash with sibling branch %s (%s): %s. Coordinate before editing further or rebase once merged.", branchA, clash.WorktreeAID, fileList)
			sendNotice(pid, clash.LaneBID, text)
		}
		for _, orch := range []struct{ paneID, laneID string }{
			{clash.OrchestratorAID, clash.LaneAID},
			{clash.OrchestratorBID, clash.LaneBID},
		} {
			if orch.paneID == "" {
				continue
			}
			text := fmt.Sprintf("File clash between active branches %s and %s: %s.", branchA, branchB, fileList)
			sendNotice(orch.paneID, orch.laneID, text)
		}
	}
}

func activeSidePanes(wtPanes []string, lanePaneID string, panesByID map[string]domain.Record) []string {
	var out []string
	for _, pid := range wtPanes {
		if _, ok := panesByID[pid]; ok && !slices.Contains(out, pid) {
			out = append(out, pid)
		}
	}
	if lanePaneID != "" {
		if _, ok := panesByID[lanePaneID]; ok && !slices.Contains(out, lanePaneID) {
			out = append(out, lanePaneID)
		}
	}
	return out
}

func normalizeFileList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, f := range in {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

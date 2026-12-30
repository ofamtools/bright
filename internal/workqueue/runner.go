package workqueue

import (
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/sysstats"
)

// SettingAutoCloseMergedEntries controls automatic closing of given_back/stopped
// release queue entries whose branch or commit is already merged into origin/main.
const SettingAutoCloseMergedEntries = "queue.auto_close_merged_entries"

// MergedFunc reports whether a branch or commit is already an ancestor of origin/main in repoDir.
type MergedFunc func(ctx context.Context, repoDir, branch, commit string) bool

// SpawnFunc invokes pane.spawn (via Dispatcher) and returns the spawned pane record.
type SpawnFunc func(ctx context.Context, args map[string]any) (domain.Record, error)

// QueueOutcome records the evaluation result for a single queue in a tick.
// Methodless DTO for strict encapsulation.
type QueueOutcome struct {
	QueueID string   `json:"queueId"`
	Title   string   `json:"title"`
	Status  string   `json:"status"`
	Pulled  []string `json:"pulled,omitempty"`
	Panes   []string `json:"panes,omitempty"`
}

// TickSummary aggregates outcomes from a TickWorkQueues or CheckStalledReleaseQueues call.
// Methodless DTO for strict encapsulation.
type TickSummary struct {
	Checked  int            `json:"checked"`
	Pulled   int            `json:"pulled"`
	Spawned  int            `json:"spawned"`
	Outcomes []QueueOutcome `json:"outcomes,omitempty"`
}

// Runner evaluates tag-based work queues and release-queue stall watchdogs.
// Strictly encapsulated: zero exported fields.
type Runner struct {
	mu     sync.Mutex
	store  *store.Store
	mux    mux.Backend
	spawn  SpawnFunc
	idle   IdleFunc
	stats  StatsFunc
	merged MergedFunc
}

// NewRunner constructs a Runner wired to store, mux, and pane-spawn callback.
func NewRunner(st *store.Store, m mux.Backend, spawn SpawnFunc) *Runner {
	sampler := sysstats.New(sysstats.DefaultInterval)
	return &Runner{
		store: st,
		mux:   m,
		spawn: spawn,
		idle:  HostIdleTime,
		stats: func() sysstats.Snapshot {
			snap := sampler.Snapshot()
			if !snap.HasCPU && !snap.HasRAM && !snap.HasDisk {
				snap = sampler.SampleOnce(context.Background())
			}
			return snap
		},
		merged: defaultBranchMerged,
	}
}

// SetMergedFunc overrides git merged-into-origin/main detection (for deterministic tests).
func (r *Runner) SetMergedFunc(fn MergedFunc) {
	r.mu.Lock()
	r.merged = fn
	r.mu.Unlock()
}

func (r *Runner) isBranchMerged(ctx context.Context, repoDir, branch, commit string) bool {
	r.mu.Lock()
	fn := r.merged
	r.mu.Unlock()
	if fn == nil || strings.TrimSpace(repoDir) == "" {
		return false
	}
	return fn(ctx, repoDir, branch, commit)
}

func defaultBranchMerged(ctx context.Context, repoDir, branch, commit string) bool {
	if strings.TrimSpace(repoDir) == "" {
		return false
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, ref := range []string{strings.TrimSpace(commit), strings.TrimSpace(branch)} {
		if ref == "" {
			continue
		}
		if err := exec.CommandContext(cmdCtx, "git", "-C", repoDir, "merge-base", "--is-ancestor", ref, "origin/main").Run(); err == nil {
			return true
		}
	}
	return false
}

// SetIdleFunc overrides host idle detection (for deterministic tests).
func (r *Runner) SetIdleFunc(fn IdleFunc) {
	r.mu.Lock()
	r.idle = fn
	r.mu.Unlock()
}

// SetStatsFunc overrides host CPU/RAM/disk sampling (for deterministic tests).
func (r *Runner) SetStatsFunc(fn StatsFunc) {
	r.mu.Lock()
	r.stats = fn
	r.mu.Unlock()
}

func (r *Runner) livePanes() []mux.PaneInfo {
	if r.mux == nil {
		return nil
	}
	return r.mux.List()
}

func (r *Runner) hostIdle(ctx context.Context) (time.Duration, bool) {
	r.mu.Lock()
	fn := r.idle
	r.mu.Unlock()
	if fn == nil {
		return 0, false
	}
	return fn(ctx)
}

func (r *Runner) hostStats() sysstats.Snapshot {
	r.mu.Lock()
	fn := r.stats
	r.mu.Unlock()
	if fn == nil {
		return sysstats.Snapshot{}
	}
	return fn()
}

// TickWorkQueues evaluates all (or one specified) tag-based work queues, reconciling
// active entries and pulling eligible tagged items when idle, slot, and load guards pass.
func (r *Runner) TickWorkQueues(ctx context.Context, now time.Time, queueID string, force bool) (TickSummary, error) {
	if r.store == nil {
		return TickSummary{}, nil
	}
	autoCtx := store.Automatic(ctx)
	if !force && queueID == "" && !settingBool(autoCtx, r.store, SettingWorkQueuesEnabled, true) {
		return TickSummary{}, nil
	}
	queues, err := r.store.List(autoCtx, domain.Query{Kind: "queue", Limit: 200})
	if err != nil {
		return TickSummary{}, err
	}

	panes := r.livePanes()
	takenPanes := r.collectTakenPaneIDs(autoCtx)
	var summary TickSummary

	for _, q := range queues {
		if q.BoolProp("archived") || !IsTagWorkQueue(q) {
			continue
		}
		if queueID != "" && q.ID != queueID {
			continue
		}
		summary.Checked++
		outcome, err := r.tickOneWorkQueue(autoCtx, q, now, force, panes, takenPanes)
		if err != nil {
			outcome.Status = "Error: " + err.Error()
		}
		summary.Pulled += len(outcome.Pulled)
		summary.Spawned += len(outcome.Panes)
		summary.Outcomes = append(summary.Outcomes, outcome)
		panes = r.livePanes()
	}
	return summary, nil
}

func (r *Runner) tickOneWorkQueue(ctx context.Context, q domain.Record, now time.Time, force bool, panes []mux.PaneInfo, takenPanes map[string]bool) (QueueOutcome, error) {
	outcome := QueueOutcome{QueueID: q.ID, Title: q.Title()}
	startNow := force || q.BoolProp("startNow")

	// Always reconcile active entries first so finished items free their slots promptly.
	activeInQueue := r.reconcileEntries(ctx, q, panes, now)

	if q.BoolProp("held") {
		outcome.Status = "Held"
		r.recordQueueCheck(ctx, q, now, outcome.Status, false)
		return outcome, nil
	}

	lim := ReadLimits(ctx, r.store, q)
	if !startNow && lim.CheckEverySec > 0 {
		if last := parseTimeProp(q, "lastCheckedAt"); !last.IsZero() && now.Sub(last) < time.Duration(lim.CheckEverySec)*time.Second {
			outcome.Status = cmp.Or(q.StringProp("lastStatus"), "Waiting for next check")
			return outcome, nil
		}
	}

	// Host keyboard/mouse idle gate for #idle / #queue:idle queues.
	idlePrefix := ""
	if q.BoolProp("requireIdle") && !startNow {
		idleDur, ok := r.hostIdle(ctx)
		need := time.Duration(lim.IdleAfterSec) * time.Second
		if !ok {
			outcome.Status = "Idle time unavailable"
			r.recordQueueCheck(ctx, q, now, outcome.Status, false)
			return outcome, nil
		}
		if idleDur < need {
			outcome.Status = fmt.Sprintf("Waiting for idle (%s / %s)", formatShortDur(idleDur), formatShortDur(need))
			r.recordQueueCheck(ctx, q, now, outcome.Status, false)
			return outcome, nil
		}
		idlePrefix = fmt.Sprintf("Idle %s · ", formatShortDur(idleDur))
	}

	eligible, err := EligibleItems(ctx, r.store, q, panes)
	if err != nil {
		return outcome, err
	}
	if len(eligible) == 0 {
		if activeInQueue > 0 {
			outcome.Status = fmt.Sprintf("%s%d running · no more queued items", idlePrefix, activeInQueue)
		} else {
			outcome.Status = fmt.Sprintf("%sNo open items matching %s", idlePrefix, formatTagsLabel(QueueMatchTags(q)))
		}
		r.recordQueueCheck(ctx, q, now, outcome.Status, q.BoolProp("startNow"))
		return outcome, nil
	}

	// Check active agent slots & CPU/RAM/disk headroom.
	activeAgents := CountActiveAgents(panes, takenPanes)
	capReport := CheckCapacity(lim, r.hostStats(), activeAgents)
	if !capReport.OK {
		outcome.Status = fmt.Sprintf("%s%s (%d queued)", idlePrefix, capReport.Reason, len(eligible))
		r.recordQueueCheck(ctx, q, now, outcome.Status, q.BoolProp("startNow"))
		return outcome, nil
	}

	toPull := min(lim.PullBatchSize, len(eligible))
	if lim.MaxActiveAgents > 0 {
		toPull = min(toPull, capReport.OpenSlots)
	}
	for i := range toPull {
		item := eligible[i]
		paneRec, err := r.dispatchWorkItem(ctx, q, item, now)
		if err != nil {
			outcome.Status = fmt.Sprintf("%sDispatch failed for %s: %v", idlePrefix, item.ID, err)
			r.recordQueueCheck(ctx, q, now, outcome.Status, q.BoolProp("startNow"))
			return outcome, err
		}
		outcome.Pulled = append(outcome.Pulled, item.Ref().String())
		if paneRec.ID != "" {
			outcome.Panes = append(outcome.Panes, paneRec.ID)
			takenPanes[paneRec.ID] = true
		}
	}
	outcome.Status = fmt.Sprintf("%sPulled %d item(s) (%d/%d slots)", idlePrefix, len(outcome.Pulled), activeAgents+len(outcome.Pulled), lim.MaxActiveAgents)
	r.recordQueueCheck(ctx, q, now, outcome.Status, q.BoolProp("startNow"))
	return outcome, nil
}

func (r *Runner) dispatchWorkItem(ctx context.Context, q, item domain.Record, now time.Time) (domain.Record, error) {
	spec := BuildWorkPrompt(ctx, r.store, q, item)
	spawnArgs := map[string]any{
		"title":  spec.Title,
		"prompt": spec.Prompt,
	}
	if prof := strings.TrimSpace(q.StringProp("profileId")); prof != "" {
		spawnArgs["profileId"] = prof
	}
	if h := strings.TrimSpace(q.StringProp("harness")); h != "" {
		spawnArgs["harness"] = h
	}
	if spec.ProjectID != "" {
		spawnArgs["projectId"] = spec.ProjectID
	}
	if spec.Cwd != "" {
		spawnArgs["cwd"] = spec.Cwd
	}
	if spec.TaskID != "" {
		spawnArgs["taskId"] = spec.TaskID
	}

	var paneRec domain.Record
	if r.spawn != nil {
		var err error
		paneRec, err = r.spawn(ctx, spawnArgs)
		if err != nil {
			return domain.Record{}, err
		}
	}

	ts := now.UTC().Format(time.RFC3339)
	entryProps := map[string]any{
		"title":      cmp.Or(item.Title(), item.ID),
		"queueId":    q.ID,
		"state":      domain.EntryTaken,
		"stateSince": ts,
		"handedInAt": ts,
		"sourceRef":  item.Ref().String(),
		"text":       fmt.Sprintf("Pulled from %s (%d sub-item(s))", formatTagsLabel(QueueMatchTags(q)), spec.Subitems),
	}
	if spec.TaskID != "" {
		entryProps["taskId"] = spec.TaskID
	}
	if spec.ChecklistID != "" {
		entryProps["checklistId"] = spec.ChecklistID
	}
	if paneRec.ID != "" {
		entryProps["paneId"] = paneRec.ID
		_, _ = r.store.Relate(ctx, paneRec.Ref(), "works_on", item.Ref(), nil)
	}
	entryRec, err := r.store.Create(ctx, "queue_entry", "", entryProps)
	if err == nil {
		_, _ = r.store.Relate(ctx, entryRec.Ref(), "in_queue", q.Ref(), nil)
		_, _ = r.store.Relate(ctx, entryRec.Ref(), "tracks", item.Ref(), nil)
	}
	return paneRec, nil
}

func (r *Runner) reconcileEntries(ctx context.Context, q domain.Record, panes []mux.PaneInfo, now time.Time) int {
	entries, err := r.store.List(ctx, domain.Query{Kind: "queue_entry", Filters: map[string]string{"queueId": q.ID}, Limit: 500})
	if err != nil {
		return 0
	}
	alive := map[string]bool{}
	for _, p := range panes {
		if p.Alive {
			alive[p.ID] = true
		}
	}
	active := 0
	ts := now.UTC().Format(time.RFC3339)
	for _, e := range entries {
		if e.BoolProp("archived") || e.StringProp("state") != domain.EntryTaken {
			continue
		}
		srcRef := parseSourceRef(e)
		stillOpen := SourceItemStillOpen(ctx, r.store, srcRef)
		paneID := strings.TrimSpace(e.StringProp("paneId"))
		paneAlive := paneID != "" && alive[paneID]

		switch {
		case !stillOpen:
			_, _ = r.store.Patch(ctx, e.Ref(), map[string]any{"state": domain.EntryDone, "stateSince": ts})
		case paneAlive:
			active++
		default:
			_, _ = r.store.Patch(ctx, e.Ref(), map[string]any{
				"state":      domain.EntryWaitsForYou,
				"stateSince": ts,
				"reason":     "Dispatched agent exited while item still has open work",
			})
		}
	}
	return active
}

// CheckStalledReleaseQueues inspects pipeline/release queues and spins up a drain
// agent whenever a queue still holds the exact same non-empty waiting entries as
// on the previous check.
func (r *Runner) CheckStalledReleaseQueues(ctx context.Context, now time.Time, queueID string, force bool) (TickSummary, error) {
	if r.store == nil {
		return TickSummary{}, nil
	}
	autoCtx := store.Automatic(ctx)
	if !force && queueID == "" && !settingBool(autoCtx, r.store, SettingAutoDrainStalled, true) {
		return TickSummary{}, nil
	}
	queues, err := r.store.List(autoCtx, domain.Query{Kind: "queue", Limit: 200})
	if err != nil {
		return TickSummary{}, err
	}
	panes := r.livePanes()
	alive := map[string]bool{}
	for _, p := range panes {
		if p.Alive {
			alive[p.ID] = true
		}
	}
	takenPanes := r.collectTakenPaneIDs(autoCtx)

	var summary TickSummary
	for _, q := range queues {
		if q.BoolProp("archived") || IsTagWorkQueue(q) {
			continue
		}
		if queueID != "" && q.ID != queueID {
			continue
		}
		if !force && !queueBoolProp(q, "autoDrainStalled", true) {
			continue
		}
		summary.Checked++
		outcome, err := r.checkOneReleaseQueue(autoCtx, q, now, force, panes, alive, takenPanes)
		if err != nil {
			outcome.Status = "Error: " + err.Error()
		}
		summary.Spawned += len(outcome.Panes)
		summary.Outcomes = append(summary.Outcomes, outcome)
	}
	return summary, nil
}

func (r *Runner) checkOneReleaseQueue(ctx context.Context, q domain.Record, now time.Time, force bool, panes []mux.PaneInfo, alive, takenPanes map[string]bool) (QueueOutcome, error) {
	outcome := QueueOutcome{QueueID: q.ID, Title: q.Title()}
	if q.BoolProp("held") {
		outcome.Status = "Held"
		return outcome, nil
	}
	lim := ReadLimits(ctx, r.store, q)
	if !force && lim.StallCheckSec > 0 {
		if last := parseTimeProp(q, "lastStallCheckedAt"); !last.IsZero() && now.Sub(last) < time.Duration(lim.StallCheckSec)*time.Second {
			outcome.Status = cmp.Or(q.StringProp("lastStatus"), "Waiting for next stall check")
			return outcome, nil
		}
	}

	entries, err := r.store.List(ctx, domain.Query{Kind: "queue_entry", Filters: map[string]string{"queueId": q.ID}, Limit: 500})
	if err != nil {
		return outcome, err
	}
	repoDir := ""
	if repoID := strings.TrimSpace(q.StringProp("repoId")); repoID != "" {
		if repo, rerr := r.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID}); rerr == nil {
			repoDir = strings.TrimSpace(repo.StringProp("path"))
		}
	}
	autoCloseMerged := settingBool(ctx, r.store, SettingAutoCloseMergedEntries, true)
	replaced := map[string]bool{}
	for _, e := range entries {
		if prev := strings.TrimSpace(e.StringProp("replacesId")); prev != "" {
			replaced[prev] = true
		}
	}
	ts := now.UTC().Format(time.RFC3339)
	var waiting []domain.Record
	for _, e := range entries {
		if e.BoolProp("archived") {
			continue
		}
		st := e.StringProp("state")
		switch st {
		case domain.EntryGettingReady, domain.EntryReady, domain.EntryTaken, domain.EntryWaitsForYou:
			waiting = append(waiting, e)
		case domain.EntryGivenBack, domain.EntryStopped:
			if replaced[e.ID] {
				continue
			}
			dir := cmp.Or(repoDir, strings.TrimSpace(e.StringProp("path")))
			if autoCloseMerged && r.isBranchMerged(ctx, dir, e.StringProp("branch"), cmp.Or(e.StringProp("readyCommit"), e.StringProp("commit"))) {
				_, _ = r.store.Patch(ctx, e.Ref(), map[string]any{
					"state":      domain.EntryClosed,
					"stateSince": ts,
				})
				continue
			}
			repairPane := strings.TrimSpace(e.StringProp("repairPaneId"))
			ownerPane := strings.TrimSpace(e.StringProp("paneId"))
			if (repairPane != "" && alive[repairPane]) || (ownerPane != "" && alive[ownerPane]) {
				continue
			}
			waiting = append(waiting, e)
		}
	}

	sig := releaseQueueSignature(q, waiting)
	if sig == "" {
		outcome.Status = "Idle (queue empty)"
		_, _ = r.store.Patch(ctx, q.Ref(), map[string]any{
			"lastStallSignature": "",
			"lastStallCheckedAt": ts,
			"lastStatus":         outcome.Status,
		})
		return outcome, nil
	}

	prevSig := strings.TrimSpace(q.StringProp("lastStallSignature"))
	if prevSig == "" || prevSig != sig {
		outcome.Status = fmt.Sprintf("Tracking %d waiting item(s)", len(waiting))
		_, _ = r.store.Patch(ctx, q.Ref(), map[string]any{
			"lastStallSignature": sig,
			"lastStallCheckedAt": ts,
			"lastStatus":         outcome.Status,
		})
		return outcome, nil
	}

	// Exact same items as last check -> queue is stalled!
	if drainID := strings.TrimSpace(q.StringProp("drainPaneId")); drainID != "" && alive[drainID] {
		outcome.Status = fmt.Sprintf("Stalled · drain agent active (%s)", drainID)
		_, _ = r.store.Patch(ctx, q.Ref(), map[string]any{"lastStallCheckedAt": ts, "lastStatus": outcome.Status})
		return outcome, nil
	}

	activeAgents := CountActiveAgents(panes, takenPanes)
	capReport := CheckCapacity(lim, r.hostStats(), activeAgents)
	if !capReport.OK {
		outcome.Status = fmt.Sprintf("Stalled (%d items) · %s", len(waiting), capReport.Reason)
		_, _ = r.store.Patch(ctx, q.Ref(), map[string]any{"lastStallCheckedAt": ts, "lastStatus": outcome.Status})
		return outcome, nil
	}

	prompt, cwd, projID := BuildStallDrainPrompt(ctx, r.store, q, waiting)
	spawnArgs := map[string]any{
		"title":  fmt.Sprintf("Drain %s (%d)", cmp.Or(q.Title(), q.ID), len(waiting)),
		"prompt": prompt,
	}
	if prof := strings.TrimSpace(q.StringProp("profileId")); prof != "" {
		spawnArgs["profileId"] = prof
	}
	if h := strings.TrimSpace(q.StringProp("harness")); h != "" {
		spawnArgs["harness"] = h
	}
	if cwd != "" {
		spawnArgs["cwd"] = cwd
	}
	if projID != "" {
		spawnArgs["projectId"] = projID
	}

	var paneRec domain.Record
	if r.spawn != nil {
		paneRec, err = r.spawn(ctx, spawnArgs)
		if err != nil {
			return outcome, err
		}
		if paneRec.ID != "" {
			outcome.Panes = append(outcome.Panes, paneRec.ID)
			_, _ = r.store.Relate(ctx, paneRec.Ref(), "drains", q.Ref(), nil)
		}
	}
	outcome.Status = fmt.Sprintf("Stalled (%d unchanged) · spawned drain agent %s", len(waiting), cmp.Or(paneRec.ID, "ok"))
	patch := map[string]any{
		"lastStallCheckedAt": ts,
		"lastStatus":         outcome.Status,
	}
	if paneRec.ID != "" {
		patch["drainPaneId"] = paneRec.ID
	}
	_, _ = r.store.Patch(ctx, q.Ref(), patch)
	return outcome, nil
}

func releaseQueueSignature(q domain.Record, waiting []domain.Record) string {
	var parts []string
	for _, e := range waiting {
		parts = append(parts, e.ID+":"+e.StringProp("state")+":"+e.StringProp("commit"))
	}
	slices.Sort(parts)
	if bc := strings.TrimSpace(q.StringProp("blockedCommit")); bc != "" {
		parts = append(parts, "blocked:"+bc)
	}
	if br := strings.TrimSpace(q.StringProp("blockReason")); br != "" && len(parts) == 0 {
		parts = append(parts, "reason:"+br)
	}
	return strings.Join(parts, "|")
}

func (r *Runner) collectTakenPaneIDs(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	entries, err := r.store.List(ctx, domain.Query{Kind: "queue_entry", Limit: 500})
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.BoolProp("archived") && e.StringProp("state") == domain.EntryTaken {
			if pid := strings.TrimSpace(e.StringProp("paneId")); pid != "" {
				out[pid] = true
			}
		}
	}
	return out
}

func (r *Runner) recordQueueCheck(ctx context.Context, q domain.Record, now time.Time, status string, clearStartNow bool) {
	patch := map[string]any{
		"lastCheckedAt": now.UTC().Format(time.RFC3339),
		"lastStatus":    status,
	}
	if clearStartNow {
		patch["startNow"] = false
	}
	_, _ = r.store.Patch(ctx, q.Ref(), patch)
}

func parseSourceRef(e domain.Record) domain.Ref {
	if raw := strings.TrimSpace(e.StringProp("sourceRef")); raw != "" {
		if kind, id, ok := strings.Cut(raw, ":"); ok && kind != "" && id != "" {
			return domain.Ref{Kind: kind, ID: id}
		}
	}
	if tid := strings.TrimSpace(e.StringProp("taskId")); tid != "" {
		return domain.Ref{Kind: "task", ID: tid}
	}
	if cid := strings.TrimSpace(e.StringProp("checklistId")); cid != "" {
		return domain.Ref{Kind: "checklist", ID: cid}
	}
	return domain.Ref{}
}

func parseTimeProp(rec domain.Record, key string) time.Time {
	raw := strings.TrimSpace(rec.StringProp(key))
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

func formatShortDur(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	m := int(d / time.Minute)
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh%dm", m/60, m%60)
}

func formatTagsLabel(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	prefixed := make([]string, len(tags))
	for i, t := range tags {
		prefixed[i] = "#" + t
	}
	return strings.Join(prefixed, ", ")
}

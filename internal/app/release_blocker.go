package app

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	releaseBlockerAlertSetting       = "ui.release_blocker_alert"
	releaseBlockerGraceSetting       = "ui.release_blocker_grace_sec"
	releaseBlockerIntervalSetting    = "ui.release_blocker_interval_sec"
	defaultReleaseBlockerIntervalSec = 5
)

type releaseBlockerCache struct {
	blocker     releaseBlocker
	blocked     bool
	checkedAt   time.Time
	graceAt     time.Time
	dataEpoch   int64
	verSeq      uint64
	initialized bool
}

func (c *releaseBlockerCache) valid(now time.Time, interval time.Duration, epoch int64, verSeq uint64) (releaseBlocker, bool, bool) {
	if !c.initialized || interval <= 0 || c.dataEpoch != epoch || c.verSeq != verSeq {
		return releaseBlocker{}, false, false
	}
	if !c.graceAt.IsZero() && !now.Before(c.graceAt) && c.checkedAt.Before(c.graceAt) {
		return releaseBlocker{}, false, false
	}
	if now.Before(c.checkedAt) || now.Sub(c.checkedAt) >= interval {
		return releaseBlocker{}, false, false
	}
	return c.blocker, c.blocked, true
}

func (c *releaseBlockerCache) due(now time.Time, interval time.Duration, epoch int64, verSeq uint64) bool {
	if interval <= 0 {
		return false
	}
	if !c.initialized || c.dataEpoch != epoch || c.verSeq != verSeq {
		return true
	}
	if !c.graceAt.IsZero() && !now.Before(c.graceAt) && c.checkedAt.Before(c.graceAt) {
		return true
	}
	return now.Before(c.checkedAt) || now.Sub(c.checkedAt) >= interval
}

func (c *releaseBlockerCache) save(b releaseBlocker, blocked bool, now, graceAt time.Time, epoch int64, verSeq uint64) bool {
	changed := !c.initialized || c.blocked != blocked || c.blocker != b
	c.blocker = b
	c.blocked = blocked
	c.checkedAt = now
	c.graceAt = graceAt
	c.dataEpoch = epoch
	c.verSeq = verSeq
	c.initialized = true
	return changed
}

func (c *releaseBlockerCache) invalidate() {
	c.initialized = false
}

type releaseBlocker struct {
	kind       string // "local_build" | "held" | "waiting_entry" | "failed_run" | "daemon"
	queueID    string
	reason     string
	blockedTag string
	blockedPrg string
	runID      string
	waiting    int
}

func isLocalBuildVersion(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return strings.Contains(v, "-local") || strings.Contains(v, "-dev") || strings.Contains(v, "dirty")
}

// isTransientDaemonOpening reports whether DataNotReady is the brief normal notice emitted while
// a freshly upgraded daemon opens SQLite (not an open failure or schema migration error).
func isTransientDaemonOpening(st buildinfo.VersionStatus) bool {
	return strings.Contains(st.DataNotReady, "It opens its data now:")
}

// brandAlertColors returns a pure crimson/rose red gradient (never a rainbow) for release blockers.
func brandAlertColors(pal render.Palette) []vt.Color {
	crimson := pal.ResolveIndicatorColor("crimson")
	rose := pal.ResolveIndicatorColor("rose")
	darkRed := render.BlendColor(pal.Bg, crimson, 58, crimson)
	brightRed := render.BlendColor(rose, pal.Text, 18, rose)
	return []vt.Color{darkRed, crimson, rose, brightRed, crimson}
}

func (a *App) redGradientEdge(w int, pal render.Palette, now time.Time) (render.Edge, bool) {
	colors, turn, moves := brandAlertColors(pal), 0.0, false
	switch a.ui.settingValue(domain.UpdateBadgeSetting, domain.UpdateBadgeAnimated) {
	case domain.UpdateBadgeOff:
		return render.NewLoop(colors[1:2], 0.5, 0), false
	case domain.UpdateBadgePlain:
		return render.NewLoop(colors[1:2], 0.5, 0), false
	case domain.UpdateBadgeGradient:
	default:
		moves = true
		turn = float64(now.UnixMilli()%brandLoop.Milliseconds()) / float64(brandLoop.Milliseconds())
	}
	part := min(brandCell*float64(max(1, w)), 0.95)
	return render.NewLoop(colors, part, turn), moves
}

// releaseQueue is the queue with this ID, or else one that has releases in its name.
func (a *App) releaseQueue(id string) (domain.Record, bool) {
	var named domain.Record
	for q := range a.lib.cachedRecords("queue") {
		if id != "" && q.ID == id {
			return q, true
		}
		if strings.Contains(strings.ToLower(q.Title()), "release") {
			named = q
		}
	}
	return named, named.ID != ""
}

func (a *App) releaseBlockerEpoch() int64 {
	return max(
		a.ui.listedAt("queue"),
		a.ui.listedAt("queue_entry"),
		a.ui.listedAt("run"),
		a.ui.listedAt("release"),
		a.ui.listedAt("setting"),
	)
}

func (a *App) releaseBlockerInterval() time.Duration {
	return time.Duration(a.ui.settingInt(releaseBlockerIntervalSetting, defaultReleaseBlockerIntervalSec)) * time.Second
}

// tickReleaseBlocker runs on the event-loop timer so release-blocker evaluation stays off the
// hot render path. It returns true only when the cached blocker state actually changed.
func (a *App) tickReleaseBlocker(now time.Time) bool {
	interval := a.releaseBlockerInterval()
	epoch, verSeq := a.releaseBlockerEpoch(), a.about.statusSeq()
	if !a.blockerCache.due(now, interval, epoch, verSeq) {
		return false
	}
	b, blocked, graceAt := a.evaluateReleaseBlocker(now)
	return a.blockerCache.save(b, blocked, now, graceAt, epoch, verSeq)
}

// releaseBlocker returns the cached release-blocker status in O(1) during rendering and ticks,
// recomputing only when the periodic interval elapses, relevant records/version status change,
// or a pending daemon grace deadline expires.
func (a *App) releaseBlocker() (releaseBlocker, bool) {
	now := a.frameTime()
	interval := a.releaseBlockerInterval()
	epoch, verSeq := a.releaseBlockerEpoch(), a.about.statusSeq()
	if b, blocked, ok := a.blockerCache.valid(now, interval, epoch, verSeq); ok {
		return b, blocked
	}
	b, blocked, graceAt := a.evaluateReleaseBlocker(now)
	a.blockerCache.save(b, blocked, now, graceAt, epoch, verSeq)
	return b, blocked
}

func (a *App) evaluateReleaseBlocker(now time.Time) (releaseBlocker, bool, time.Time) {
	if !a.ui.settingBool(releaseBlockerAlertSetting, true) {
		a.daemonBlockerSince = time.Time{}
		return releaseBlocker{}, false, time.Time{}
	}
	// Track continuity even while a higher-priority blocker owns the banner.
	st, _ := a.versionStatusSnapshot()
	daemonMsg := strings.TrimSpace(st.NotUpgraded)
	if daemonMsg == "" && !isTransientDaemonOpening(st) {
		daemonMsg = strings.TrimSpace(st.DataNotReady)
	}
	if daemonMsg == "" {
		a.daemonBlockerSince = time.Time{}
	} else if a.daemonBlockerSince.IsZero() {
		a.daemonBlockerSince = now
	}
	grace := time.Duration(a.ui.settingInt(releaseBlockerGraceSetting, 15)) * time.Second
	var graceAt time.Time
	if daemonMsg != "" && !a.daemonBlockerSince.IsZero() && grace > 0 {
		graceAt = a.daemonBlockerSince.Add(grace)
	}

	qid := a.ui.settingValue(domain.ReleaseQueueSetting, "")
	relQueue, hasQueue := a.releaseQueue(qid)
	if hasQueue {
		qid = relQueue.ID
		if reason := strings.TrimSpace(relQueue.StringProp("blockReason")); reason != "" {
			return releaseBlocker{
				kind:       "local_build",
				queueID:    qid,
				reason:     reason,
				blockedTag: strings.TrimSpace(relQueue.StringProp("blockedTag")),
				blockedPrg: strings.TrimSpace(relQueue.StringProp("blockedProgram")),
			}, true, graceAt
		}
	}
	cur := buildinfo.Current()
	if (isLocalBuildVersion(cur.Version) || isLocalBuildVersion(st.Installed.Version)) && (st.ClientOutdated || st.DaemonOutdated) {
		ver := cmp.Or(st.Installed.Version, cur.Version)
		return releaseBlocker{
			kind:    "local_build",
			queueID: qid,
			reason:  fmt.Sprintf("Local build %s differs from daemon/release — push or release to prevent overwrite", ver),
		}, true, graceAt
	}
	if hasQueue && relQueue.BoolProp("held") {
		return releaseBlocker{
			kind:    "held",
			queueID: qid,
			reason:  fmt.Sprintf("Release queue %s is held", cmp.Or(relQueue.Title(), qid)),
		}, true, graceAt
	}
	waiting := 0
	for e := range a.lib.cachedRecords("queue_entry") {
		if e.BoolProp("archived") {
			continue
		}
		if eq := e.StringProp("queueId"); eq != "" && eq != qid {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(cmp.Or(e.StringProp("state"), e.StringProp("status")))) {
		case "waits_for_you", "blocked":
			waiting++
		}
	}
	if waiting > 0 {
		return releaseBlocker{
			kind:    "waiting_entry",
			queueID: qid,
			waiting: waiting,
			reason:  fmt.Sprintf("%d release branch(es) waiting for you", waiting),
		}, true, graceAt
	}
	upgrading := false
	// The queue says what releases, and a setting what updates the daemon after it.
	releasing := []string{relQueue.StringProp("runPipelineId"), a.ui.settingValue(domain.UpdatePipelineSetting, "")}
	var latestRun domain.Record
	hasRun := false
	for r := range a.lib.cachedRecords("run") {
		if r.BoolProp("archived") {
			continue
		}
		pid := r.StringProp("pipelineId")
		if pid == "" || !slices.Contains(releasing, pid) {
			continue
		}
		// The pipeline patches status on completion, advancing UpdatedAt.
		if daemonMsg != "" && !upgrading {
			status := strings.ToLower(strings.TrimSpace(r.StringProp("status")))
			upgrading = status == "running" || status == "queued" || (grace > 0 && now.Sub(r.UpdatedAt) < grace)
		}
		if !hasRun || r.CreatedAt.After(latestRun.CreatedAt) {
			latestRun, hasRun = r, true
		}
	}
	if hasRun && !a.releasedSince(latestRun, relQueue) {
		switch runSt := strings.ToLower(strings.TrimSpace(latestRun.StringProp("status"))); runSt {
		case "failed", "blocked", "needs_input":
			return releaseBlocker{
				kind:    "failed_run",
				queueID: qid,
				runID:   latestRun.ID,
				reason:  fmt.Sprintf("Latest release run %s (%s)", runSt, cmp.Or(latestRun.Title(), latestRun.ID)),
			}, true, graceAt
		}
	}
	if daemonMsg != "" && !upgrading && now.Sub(a.daemonBlockerSince) >= grace {
		return releaseBlocker{
			kind:    "daemon",
			queueID: qid,
			reason:  daemonMsg,
		}, true, time.Time{}
	}
	return releaseBlocker{}, false, graceAt
}

// releasedSince reports whether another release of the queue's repo went out after this release run
// began: the failure then blocks nothing. A run that failed after its own release went out still
// counts, and so does a run that only updates what is installed.
func (a *App) releasedSince(run, queue domain.Record) bool {
	if run.StringProp("pipelineId") != queue.StringProp("runPipelineId") {
		return false
	}
	repo := queue.StringProp("repoId")
	for rel := range a.lib.cachedRecords("release") {
		if rel.BoolProp("archived") || rel.StringProp("state") != domain.ReleaseOut ||
			rel.StringProp("repoId") != repo || rel.StringProp("runId") == run.ID {
			continue
		}
		if domain.EntryTime(rel, "releasedAt").After(run.CreatedAt) {
			return true
		}
	}
	return false
}

func (a *App) releaseBlockerTopBadge(pal render.Palette) (topBadge, bool) {
	if _, blocked := a.releaseBlocker(); !blocked {
		return topBadge{}, false
	}
	label := "⛔ RELEASE BLOCKED"
	edge, _ := a.redGradientEdge(badgeWidth(topBadge{label: label}), pal, time.Now())
	return topBadge{
		label: label,
		short: "⛔ BLOCKED",
		id:    "release_blocker",
		fg:    pal.Text,
		bg:    pal.Crimson,
		edge:  edge,
	}, true
}

func (a *App) clearReleaseBlockerProps(queueID string) {
	if a.store == nil || queueID == "" {
		return
	}
	_, _ = a.store.Patch(a.writeOriginCtx(), domain.Ref{Kind: "queue", ID: queueID}, map[string]any{
		"blockReason":    "",
		"blockedTag":     "",
		"blockedProgram": "",
		"blockedCommit":  "",
	})
	a.refreshCacheIfNeeded()
}

func (a *App) openReleaseBlockerFix() {
	b, blocked := a.releaseBlocker()
	if !blocked {
		a.ui.setStatus("No active release blocker — Mabuchii is clear to release", false)
		return
	}
	if b.kind == "daemon" {
		a.refreshVersionStatusAsync()
	}
	var items []picker.Item
	if b.blockedPrg != "" {
		items = append(items, picker.Item{
			ID:     "install_pending",
			Label:  "Approve overwrite & install " + cmp.Or(b.blockedTag, "pending release"),
			Badge:  "INSTALL",
			Detail: "Replace local ~/bin/mabu with " + filepath.Base(b.blockedPrg) + ", upgrade daemon, and unhold",
			Color:  "rose",
		})
	}
	items = append(items,
		picker.Item{
			ID:     "unhold_start",
			Label:  "Fix & resume release queue",
			Badge:  "RESUME",
			Detail: "Clear blocker flag, unhold " + b.queueID + ", and start release now",
			Color:  "emerald",
		},
		picker.Item{
			ID:     "spawn_fix_agent",
			Label:  "Have an agent fix this blocker",
			Badge:  "AGENT",
			Detail: "Spawn a pane with full blocker context so an agent fixes and releases it",
			Color:  "amber",
		},
		picker.Item{
			ID:     "open_queues",
			Label:  "Open Queues page",
			Badge:  "QUEUES",
			Detail: "Inspect held/waiting branches and release runs",
			Color:  "cyan",
		},
		picker.Item{
			ID:     "open_releases",
			Label:  "Open Releases page",
			Badge:  "RELEASES",
			Detail: "Inspect release history and latest run status",
			Color:  "cyan",
		},
		picker.Item{
			ID:     "open_about",
			Label:  "Open About & What's New",
			Badge:  "ABOUT",
			Detail: "Inspect installed vs running version and daemon status",
			Color:  "sky",
		},
	)
	if b.kind == "local_build" {
		items = append(items, picker.Item{
			ID:     "clear_flag",
			Label:  "Clear blocker flag only",
			Badge:  "CLEAR",
			Detail: "Dismiss the red alert without changing queue hold state",
			Color:  "muted",
		})
	}
	a.openPicker("⛔ Release Blocked — "+b.reason, "Choose how you want to fix this release blocker", items, func(it picker.Item) {
		a.applyReleaseBlockerFix(b, it.ID)
	})
}

func (a *App) applyReleaseBlockerFix(b releaseBlocker, choice string) {
	a.blockerCache.invalidate()
	switch choice {
	case "unhold_start":
		a.clearReleaseBlockerProps(b.queueID)
		_ = a.runAction("queue.hold", map[string]any{"id": b.queueID, "on": false})
		_ = a.runAction("queue.start", map[string]any{"id": b.queueID})
		a.refreshVersionStatusAsync()
		a.ui.setStatus("Cleared blocker, unheld "+b.queueID+", and triggered release", false)
	case "install_pending":
		if b.blockedPrg == "" {
			a.ui.setStatus("No pending release binary recorded", true)
			return
		}
		home, _ := os.UserHomeDir()
		target := filepath.Join(home, "bin", "mabu")
		if err := a.runAction("file.replace", map[string]any{"path": target, "with": b.blockedPrg}); err != nil {
			a.ui.setStatus("Install failed: "+err.Error(), true)
			return
		}
		a.clearReleaseBlockerProps(b.queueID)
		_ = a.runAction("queue.hold", map[string]any{"id": b.queueID, "on": false})
		if a.store != nil {
			dbPath := a.store.Path()
			if dbPath != "" && dbPath != ":memory:" {
				_, _, _ = daemon.UpgradeIfNeeded(dbPath, daemon.DefaultSocketPath(dbPath), target, b.blockedTag, "")
			}
		}
		a.refreshVersionStatusAsync()
		done := "Installed " + cmp.Or(b.blockedTag, filepath.Base(b.blockedPrg)) + " and unheld release queue"
		if key := a.normalKeyOf("app.upgrade"); key != "" {
			done += " — press " + key + " to reload"
		}
		a.ui.setStatus(done, false)
	case "spawn_fix_agent":
		prompt := fmt.Sprintf("Fix the Mabuchii release blocker and get releases moving again.\n\nBlocker (%s): %s\nQueue: %s", b.kind, b.reason, b.queueID)
		if b.runID != "" {
			prompt += "\nFailed run: " + b.runID
		}
		if b.blockedTag != "" {
			prompt += "\nBlocked release tag: " + b.blockedTag
		}
		prompt += "\n\n## Instructions\n" +
			"1. Read `AGENTS.md` first and inspect the blocker, queue entries, and failed run.\n" +
			"2. Check **only critical gates** (`gofmt`, `go build ./...`, `go vet`, plus any specific critical failure — never run huge unrelated test suites).\n" +
			"3. **Forward-moving policy:** once nothing critical is broken (build, vet, fmt, crash, race/lock/data-integrity, Store/mux/frame gates) — even if a minor test or `limit_crossed` ratchet fails — commit cleanly and hand the branch back in via `mabu queue add --handoff FILE` (or unhold/resume the queue if only held) so releases ship forward immediately. Mabuchii's post-release `kick-off-repair.sh` automatically spawns a follow-up `repair/<tag>` agent afterward for any minor/limit failures.\n" +
			"4. Never merge into `main`, push `main`, tag, sign, or install yourself — Mabuchii handles that."
		a.executeBoundAction("pane.spawn", map[string]any{
			"title":  "Fix release blocker",
			"prompt": prompt,
		})
	case "open_queues":
		a.openWorkTab(pageQueues)
	case "open_releases":
		a.openPipelineTab(pageReleases)
	case "open_about":
		a.openAboutModal()
	case "clear_flag":
		a.clearReleaseBlockerProps(b.queueID)
		a.ui.setStatus("Cleared release blocker flag on "+b.queueID, false)
	}
}

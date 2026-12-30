package workqueue

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/sysstats"
)

const (
	// Fallback defaults used only when neither the queue record nor its setting record specifies a value.
	DefaultMaxActiveAgents   = 3
	DefaultIdleAfterSec      = 1800 // 30 minutes
	DefaultCheckEverySec     = 60   // 1 minute
	DefaultMaxCPUPct         = 85
	DefaultMaxMemPct         = 85
	DefaultMinFreeDiskGB     = 10
	DefaultPullBatchSize     = 1
	DefaultReleaseStallSec   = 300 // 5 minutes
	SettingWorkQueuesEnabled = "queues.work_queues_enabled"
	SettingMaxActiveAgents   = "queues.max_active_agents"
	SettingIdleAfterSec      = "queues.idle_after_sec"
	SettingCheckEverySec     = "queues.check_every_sec"
	SettingMaxCPUPct         = "queues.max_cpu_pct"
	SettingMaxMemPct         = "queues.max_mem_pct"
	SettingMinFreeDiskGB     = "queues.min_free_disk_gb"
	SettingAutoDrainStalled  = "queues.auto_drain_stalled"
	SettingReleaseStallSec   = "queues.release_stall_check_sec"
	QueueKindTagWork         = "tag_work"
	QueueKindPipeline        = "pipeline"
)

// StatsFunc returns a fresh host CPU/RAM/disk snapshot.
type StatsFunc func() sysstats.Snapshot

// Limits holds resolved concurrency, cadence, idle, and resource limits for one queue.
// Methodless DTO for strict encapsulation.
type Limits struct {
	MaxActiveAgents int
	IdleAfterSec    int
	CheckEverySec   int
	MaxCPUPct       int
	MaxMemPct       int
	MinFreeDiskGB   int
	PullBatchSize   int
	StallCheckSec   int
}

// Capacity summarizes whether the host and agent slot pool have headroom to pull work.
// Methodless DTO for strict encapsulation.
type Capacity struct {
	OK           bool
	Reason       string
	ActiveAgents int
	MaxAgents    int
	OpenSlots    int
	CPUPct       float64
	MemPct       float64
	FreeDiskGB   float64
}

// ReadLimits resolves per-queue property overrides, falling back to global settings and defaults.
func ReadLimits(ctx context.Context, st *store.Store, q domain.Record) Limits {
	pick := func(prop, settingID string, fallback int) int {
		if n := q.IntProp(prop); n > 0 {
			return n
		}
		if n := settingInt(ctx, st, settingID, fallback); n > 0 {
			return n
		}
		return fallback
	}
	batch := q.IntProp("pullBatchSize")
	if batch <= 0 {
		batch = DefaultPullBatchSize
	}
	return Limits{
		MaxActiveAgents: pick("maxActiveAgents", SettingMaxActiveAgents, DefaultMaxActiveAgents),
		IdleAfterSec:    pick("idleAfterSec", SettingIdleAfterSec, DefaultIdleAfterSec),
		CheckEverySec:   pick("checkEverySec", SettingCheckEverySec, DefaultCheckEverySec),
		MaxCPUPct:       pick("maxCPUPct", SettingMaxCPUPct, DefaultMaxCPUPct),
		MaxMemPct:       pick("maxMemPct", SettingMaxMemPct, DefaultMaxMemPct),
		MinFreeDiskGB:   pick("minFreeDiskGB", SettingMinFreeDiskGB, DefaultMinFreeDiskGB),
		PullBatchSize:   batch,
		StallCheckSec:   pick("stallCheckSec", SettingReleaseStallSec, DefaultReleaseStallSec),
	}
}

// CountActiveAgents counts live non-shell agent panes that are actively working or claimed
// by a currently taken work-queue entry.
func CountActiveAgents(panes []mux.PaneInfo, takenPaneIDs map[string]bool) int {
	n := 0
	for _, p := range panes {
		if !p.Alive {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(p.Harness), "shell") {
			continue
		}
		if takenPaneIDs[p.ID] {
			n++
			continue
		}
		switch strings.ToLower(strings.TrimSpace(p.Status)) {
		case "running", "working", "needs_input", "starting":
			n++
		}
	}
	return n
}

// CheckCapacity evaluates slot limits and CPU/RAM/disk load thresholds.
func CheckCapacity(lim Limits, snap sysstats.Snapshot, activeAgents int) Capacity {
	freeGB := float64(snap.DiskFreeBytes) / float64(1<<30)
	openSlots := max(0, lim.MaxActiveAgents-activeAgents)
	capReport := Capacity{
		OK:           true,
		ActiveAgents: activeAgents,
		MaxAgents:    lim.MaxActiveAgents,
		OpenSlots:    openSlots,
		CPUPct:       snap.SysCPUPct,
		MemPct:       snap.SysRAMPct,
		FreeDiskGB:   freeGB,
	}
	if lim.MaxActiveAgents > 0 && activeAgents >= lim.MaxActiveAgents {
		capReport.OK = false
		capReport.Reason = fmt.Sprintf("Slots full (%d/%d active agents)", activeAgents, lim.MaxActiveAgents)
		return capReport
	}
	if snap.HasCPU && lim.MaxCPUPct > 0 && snap.SysCPUPct >= float64(lim.MaxCPUPct) {
		capReport.OK = false
		capReport.Reason = fmt.Sprintf("Host CPU busy (%.0f%% >= %d%%)", snap.SysCPUPct, lim.MaxCPUPct)
		return capReport
	}
	if snap.HasRAM && lim.MaxMemPct > 0 && snap.SysRAMPct >= float64(lim.MaxMemPct) {
		capReport.OK = false
		capReport.Reason = fmt.Sprintf("Host RAM busy (%.0f%% >= %d%%)", snap.SysRAMPct, lim.MaxMemPct)
		return capReport
	}
	if snap.HasDisk && lim.MinFreeDiskGB > 0 && freeGB < float64(lim.MinFreeDiskGB) {
		capReport.OK = false
		capReport.Reason = fmt.Sprintf("Low disk space (%.1f GB < %d GB)", freeGB, lim.MinFreeDiskGB)
		return capReport
	}
	return capReport
}

func settingBool(ctx context.Context, st *store.Store, id string, fallback bool) bool {
	if st == nil {
		return fallback
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	if _, exists := rec.Props["value"]; !exists {
		return fallback
	}
	return rec.BoolProp("value")
}

func settingInt(ctx context.Context, st *store.Store, id string, fallback int) int {
	if st == nil {
		return fallback
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	raw := strings.TrimSpace(rec.StringProp("value"))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func queueBoolProp(q domain.Record, key string, fallback bool) bool {
	if q.Props == nil {
		return fallback
	}
	if _, exists := q.Props[key]; !exists {
		return fallback
	}
	return q.BoolProp(key)
}

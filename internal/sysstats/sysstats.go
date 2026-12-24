// Package sysstats samples host and Bright-process-tree CPU, RAM, and disk
// statistics in a lightweight, encapsulated background sampler.
package sysstats

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultInterval is the default background polling cadence for Sampler.
const DefaultInterval = 3 * time.Second

const (
	primeWaitMax     = 350 * time.Millisecond
	psCommandTimeout = time.Second
)

// Snapshot is an immutable point-in-time reading of Bright's resource footprint
// alongside whole-machine CPU, memory, and disk utilization.
type Snapshot struct {
	HasCPU    bool
	AppCPUPct float64 // Bright process + child processes as % of total host CPU capacity (0..100)
	SysCPUPct float64 // Whole computer % of total host CPU capacity (0..100)
	CPUCores  int

	HasRAM        bool
	AppRAMPct     float64 // Bright + child processes RSS as % of total host RAM (0..100)
	SysRAMPct     float64 // Whole computer used RAM as % of total host RAM (0..100)
	RAMTotalBytes uint64
	AppRAMBytes   uint64
	SysRAMBytes   uint64

	HasDisk        bool
	DiskUsedPct    float64
	DiskUsedBytes  uint64
	DiskTotalBytes uint64
	DiskFreeBytes  uint64
	DiskPath       string

	SampledAt time.Time
}

// CPUTicks represents one reading of cumulative host CPU time counters.
type CPUTicks struct {
	Busy  uint64
	Total uint64
}

// BusyPercentSince returns the busy share (0..100) of ticks elapsed since prior.
func (t CPUTicks) BusyPercentSince(prior CPUTicks) float64 {
	if t.Total <= prior.Total || t.Busy < prior.Busy {
		return 0
	}
	busy := float64(t.Busy - prior.Busy)
	return ClampPct(busy / float64(t.Total-prior.Total) * 100)
}

// ProcessTreeStats aggregates Bright process + descendant usage from a ps snapshot.
type ProcessTreeStats struct {
	AppCPUPct   float64
	AppRAMBytes uint64
	SysCPUPct   float64
	HasApp      bool
	HasSys      bool
}

// Sampler polls system and Bright-tree statistics on a single background
// goroutine and exposes lock-free snapshots. Strictly encapsulated: zero
// exported fields and zero struct embedding.
type Sampler struct {
	mu            sync.Mutex
	interval      time.Duration
	diskPaths     []string
	deterministic bool
	started       bool
	stopped       bool
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	onUpdate      func()

	priorTicks CPUTicks
	primed     bool

	snap atomic.Pointer[Snapshot]
}

// New constructs a Sampler that polls every interval (defaulting to DefaultInterval).
// No goroutines or syscalls run until Start or SampleOnce is invoked.
func New(interval time.Duration) *Sampler {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Sampler{
		interval:  interval,
		diskPaths: DiskPaths(),
	}
}

// WithDeterministic constructs a Sampler preloaded with snap whose Start is a
// no-op, enabling fast deterministic tests without goroutines or subprocesses.
func WithDeterministic(snap Snapshot) *Sampler {
	s := &Sampler{
		interval:      DefaultInterval,
		deterministic: true,
	}
	cp := snap
	s.snap.Store(&cp)
	return s
}

// SetOnUpdate registers a callback invoked whenever background sampling stores
// a new snapshot.
func (s *Sampler) SetOnUpdate(fn func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onUpdate = fn
	s.mu.Unlock()
}

// SetSnapshot directly replaces the current snapshot (primarily for tests).
func (s *Sampler) SetSnapshot(snap Snapshot) {
	if s == nil {
		return
	}
	cp := snap
	s.snap.Store(&cp)
}

// Snapshot returns the most recent Snapshot without blocking or locking.
func (s *Sampler) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	if p := s.snap.Load(); p != nil {
		return *p
	}
	return Snapshot{}
}

// Start begins background sampling in a single goroutine. It is idempotent and
// skips background work when deterministic or when BRIGHT_NO_EXEC=1.
func (s *Sampler) Start() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.deterministic || s.started || s.stopped || os.Getenv("BRIGHT_NO_EXEC") == "1" {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.started = true
	interval := s.interval
	s.wg.Add(1)
	s.mu.Unlock()

	go s.loop(ctx, interval)
}

// Stop halts background sampling and waits for the sampler goroutine to exit.
// Safe to call multiple times or when Start was never called.
func (s *Sampler) Stop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	cancel := s.cancel
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *Sampler) loop(ctx context.Context, interval time.Duration) {
	defer s.wg.Done()

	s.primeCPU()
	firstWait := min(interval, primeWaitMax)
	first := time.NewTimer(firstWait)
	select {
	case <-ctx.Done():
		first.Stop()
		return
	case <-first.C:
		s.publishSample(ctx)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.publishSample(ctx)
		}
	}
}

func (s *Sampler) primeCPU() {
	ticks, err := readCPUTicks()
	if err != nil {
		return
	}
	s.mu.Lock()
	s.priorTicks = ticks
	s.primed = true
	s.mu.Unlock()
}

func (s *Sampler) swapCPUTicks(cur CPUTicks) (CPUTicks, bool) {
	s.mu.Lock()
	prior := s.priorTicks
	wasPrimed := s.primed
	s.priorTicks = cur
	s.primed = true
	s.mu.Unlock()
	return prior, wasPrimed
}

func (s *Sampler) notifyUpdate() {
	s.mu.Lock()
	fn := s.onUpdate
	s.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Sampler) publishSample(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	snap := s.SampleOnce(ctx)
	if ctx.Err() != nil {
		return
	}
	cp := snap
	s.snap.Store(&cp)
	s.notifyUpdate()
}

// SampleOnce collects a single synchronous Snapshot and updates the sampler's
// stored snapshot.
func (s *Sampler) SampleOnce(ctx context.Context) Snapshot {
	if s == nil {
		return Snapshot{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	deterministic := s.deterministic
	paths := append([]string(nil), s.diskPaths...)
	s.mu.Unlock()
	if deterministic {
		return s.Snapshot()
	}

	cores := runtime.NumCPU()
	snap := Snapshot{
		CPUCores:  cores,
		SampledAt: time.Now(),
	}

	tree, hasTree := readAppTreeUsage(ctx, os.Getpid(), cores)

	if ticks, err := readCPUTicks(); err == nil {
		prior, wasPrimed := s.swapCPUTicks(ticks)
		if wasPrimed {
			snap.SysCPUPct = ticks.BusyPercentSince(prior)
			snap.HasCPU = true
		} else if hasTree && tree.HasSys {
			snap.SysCPUPct = tree.SysCPUPct
			snap.HasCPU = true
		} else {
			snap.SysCPUPct = ticks.BusyPercentSince(CPUTicks{})
			snap.HasCPU = true
		}
	} else if hasTree && tree.HasSys {
		snap.SysCPUPct = tree.SysCPUPct
		snap.HasCPU = true
	}

	if hasTree && tree.HasApp {
		snap.AppCPUPct = ClampPct(tree.AppCPUPct)
		if snap.HasCPU && snap.AppCPUPct > snap.SysCPUPct {
			snap.AppCPUPct = snap.SysCPUPct
		}
		if !snap.HasCPU {
			snap.SysCPUPct = snap.AppCPUPct
			snap.HasCPU = true
		}
		snap.AppRAMBytes = tree.AppRAMBytes
	}

	if used, total, err := readMemory(); err == nil && total > 0 {
		snap.SysRAMBytes = min(used, total)
		snap.RAMTotalBytes = total
		snap.SysRAMPct = ClampPct(float64(snap.SysRAMBytes) / float64(total) * 100)
		if snap.AppRAMBytes > 0 {
			snap.AppRAMPct = ClampPct(float64(snap.AppRAMBytes) / float64(total) * 100)
			if snap.AppRAMPct > snap.SysRAMPct {
				snap.AppRAMPct = snap.SysRAMPct
			}
		}
		snap.HasRAM = true
	}

	if path, free, total, err := ReadDisk(paths); err == nil && total > 0 {
		clampedFree := min(free, total)
		used := total - clampedFree
		snap.DiskPath = path
		snap.DiskFreeBytes = clampedFree
		snap.DiskTotalBytes = total
		snap.DiskUsedBytes = used
		snap.DiskUsedPct = ClampPct(float64(used) / float64(total) * 100)
		snap.HasDisk = true
	}

	cp := snap
	s.snap.Store(&cp)
	return snap
}

// DiskPaths returns candidate filesystem paths in preference order ($HOME,
// macOS Data volume, root).
func DiskPaths() []string {
	var paths []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, home)
	}
	return append(paths, "/System/Volumes/Data", "/")
}

// ReadDisk returns free (user-available) and total bytes for the first readable
// path in paths.
func ReadDisk(paths []string) (path string, free, total uint64, err error) {
	if len(paths) == 0 {
		paths = DiskPaths()
	}
	for _, p := range paths {
		if p == "" {
			continue
		}
		free, total, err = volumeBytes(p)
		if err == nil && total > 0 {
			return p, free, total, nil
		}
	}
	if err == nil {
		err = os.ErrNotExist
	}
	return "", 0, 0, err
}

// ClampPct bounds a percentage to [0, 100], converting NaN/-Inf to 0 and +Inf to 100.
func ClampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, -1) || v <= 0 {
		return 0
	}
	if math.IsInf(v, 1) || v >= 100 {
		return 100
	}
	return v
}

// FormatBytesCompact formats a byte count into a compact label such as
// "512M", "36G", "926G", "1T", or "1.5T".
func FormatBytesCompact(b uint64) string {
	const unit = 1024.0
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	units := [...]string{"K", "M", "G", "T", "P", "E"}
	val := float64(b) / unit
	idx := 0
	for val >= unit && idx < len(units)-1 {
		val /= unit
		idx++
	}
	if val >= 9.95 && math.Round(val) >= unit && idx < len(units)-1 {
		val /= unit
		idx++
	}
	rounded := math.Round(val)
	if val >= 9.95 || math.Abs(val-rounded) < 0.05 {
		return fmt.Sprintf("%.0f%s", rounded, units[idx])
	}
	return fmt.Sprintf("%.1f%s", val, units[idx])
}

type psProcRow struct {
	pid  int
	ppid int
	cpu  float64
	rss  uint64
	comm string
}

func parsePSProcRow(line string) (psProcRow, bool) {
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return psProcRow{}, false
	}
	pid, err1 := strconv.Atoi(fields[0])
	ppid, err2 := strconv.Atoi(fields[1])
	cpu, err3 := strconv.ParseFloat(fields[2], 64)
	rssKB, err4 := strconv.ParseUint(fields[3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || math.IsNaN(cpu) || math.IsInf(cpu, 0) || cpu < 0 {
		return psProcRow{}, false
	}
	return psProcRow{
		pid:  pid,
		ppid: ppid,
		cpu:  cpu,
		rss:  rssKB * 1024,
		comm: strings.Join(fields[4:], " "),
	}, true
}

func isBrightRootProcess(pid int, comm string, selfPID int) bool {
	if selfPID > 0 && pid == selfPID {
		return true
	}
	base := filepath.Base(strings.TrimSpace(comm))
	base = strings.TrimPrefix(base, "-")
	return base == "bright"
}

// ParsePSProcesses parses `ps -A -o pid=,ppid=,%cpu=,rss=,comm=` output in one
// pass into whole-system CPU % and Bright (client + daemon + all spawned pane
// descendants) CPU % and RSS bytes.
func ParsePSProcesses(out string, selfPID, numCPU int) (ProcessTreeStats, bool) {
	if numCPU <= 0 {
		return ProcessTreeStats{}, false
	}
	procs := make(map[int]psProcRow, 256)
	children := make(map[int][]int, 64)
	var roots []int
	var sysCPUSum float64
	parsed := 0

	for line := range strings.SplitSeq(out, "\n") {
		row, ok := parsePSProcRow(line)
		if !ok {
			continue
		}
		parsed++
		sysCPUSum += row.cpu
		procs[row.pid] = row
		children[row.ppid] = append(children[row.ppid], row.pid)
		if isBrightRootProcess(row.pid, row.comm, selfPID) {
			roots = append(roots, row.pid)
		}
	}
	if parsed == 0 {
		return ProcessTreeStats{}, false
	}

	res := ProcessTreeStats{
		SysCPUPct: ClampPct(sysCPUSum / float64(numCPU)),
		HasSys:    true,
	}
	if len(roots) == 0 {
		return res, true
	}

	visited := make(map[int]bool, 64)
	stack := make([]int, 0, len(roots)*2)
	for _, r := range roots {
		stack = append(stack, r)
	}
	var appCPUSum float64
	var appRAM uint64
	for len(stack) > 0 {
		pid := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[pid] {
			continue
		}
		visited[pid] = true
		if row, ok := procs[pid]; ok {
			appCPUSum += row.cpu
			appRAM += row.rss
			res.HasApp = true
		}
		stack = append(stack, children[pid]...)
	}
	if res.HasApp {
		res.AppCPUPct = ClampPct(appCPUSum / float64(numCPU))
		res.AppRAMBytes = appRAM
	}
	return res, true
}

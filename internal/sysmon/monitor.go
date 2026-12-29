package sysmon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// openedFor is how long the answer about what leftovers have open is used again.
const openedFor = 20 * time.Second

// measured is the last answer of one source. Problem says why there is no newer one.
type measured struct {
	At      time.Time        `json:"at"`
	Facts   []fact           `json:"facts,omitempty"`
	Places  map[string]Usage `json:"places,omitempty"`
	Problem string           `json:"problem,omitempty"`
	Tried   time.Time        `json:"tried"`
}

// old reports whether it is time to measure again. A time in the future comes from a clock that
// was set back, and must not stop the measuring.
func (g measured) old(now time.Time, every time.Duration) bool {
	since := now.Sub(g.Tried)
	return since < 0 || since >= max(every, sizeAtLeast)
}

// Monitor measures the computer. The sizes on the disk are kept in one small file, because
// measuring them takes long; everything else is measured again each time.
type Monitor struct {
	machine Machine
	file    string
	cores   int

	mu       sync.Mutex
	sizes    map[string]measured
	sizing   map[string]bool
	opened   map[int]Opened
	openedAt time.Time
	openedOf []int
	dirs     map[int]string
	dirsAt   time.Time
	asked    map[int]time.Time // programs that were asked nicely, with their start
}

// New is a monitor that keeps the measured sizes in file, or nowhere when it is empty.
func New(machine Machine, file string) *Monitor {
	return &Monitor{machine: machine, file: file, cores: runtime.NumCPU(), sizes: map[string]measured{}, sizing: map[string]bool{}, asked: map[int]time.Time{}}
}

// Disk is what adds rows about places: the tools, and what Bright knows by itself.
type Disk struct {
	Sources []domain.SystemSource
	Tools   []Tool // sources that Bright did not bring, with the owner's yes or without
	Places  []Place
	Data    []string // the files and folders with Bright's own data
}

// View is everything as it is now, with the last known sizes.
func (m *Monitor) View(ctx context.Context, look Look, disk Disk) domain.SystemView {
	v := domain.SystemView{At: look.Now}
	t, err := m.tree(ctx, look)
	if err != nil {
		v.Problems = append(v.Problems, "The programs cannot be listed: "+err.Error())
	} else {
		v.Rows = t.rows()
	}
	m.load()
	g := m.guard(look, disk, t, m.workDirs(ctx, look.Now))
	if look.KeepProblem != "" {
		v.Problems = append(v.Problems, look.KeepProblem)
	}
	for _, src := range disk.Sources {
		if !src.Enabled {
			continue
		}
		got, sizing := m.last(src.ID)
		v.Sizing = v.Sizing || sizing
		switch {
		case got.Problem != "":
			v.Problems = append(v.Problems, src.Title+": "+got.Problem)
		case got.At.IsZero() && sizing:
			v.Problems = append(v.Problems, src.Title+": measuring for the first time")
		case got.At.IsZero():
			v.Problems = append(v.Problems, src.Title+": not measured yet")
		}
		for _, f := range got.Facts {
			row := g.judge(src, f)
			row.Measured = got.At
			v.Rows = append(v.Rows, row)
		}
	}
	for _, tool := range disk.Tools {
		v.Rows = append(v.Rows, tool.row())
	}
	own, sizing := m.last(domain.SystemBright)
	v.Sizing = v.Sizing || sizing
	for _, p := range disk.Places {
		u, known := own.Places[p.ID]
		row := g.judgePlace(p, u)
		if known {
			row.Measured = own.At
		} else if row.Safety == domain.SystemSafe {
			row.Safety, row.Reason = domain.SystemCareful, "Its size is not measured yet"
		}
		v.Rows = append(v.Rows, row)
	}
	return v
}

func (m *Monitor) tree(ctx context.Context, look Look) (*tree, error) {
	programs, err := m.machine.Programs(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	asked := maps.Clone(m.asked)
	m.mu.Unlock()
	t := newTree(look, programs, m.cores, asked)
	t.know(m.look(ctx, t.maybeLeft(), look.Now))
	return t, nil
}

// look asks what some programs have open. Without an answer nothing is known about them.
func (m *Monitor) look(ctx context.Context, pids []int, now time.Time) map[int]Opened {
	m.mu.Lock()
	if now.Sub(m.openedAt) < openedFor && slices.Equal(pids, m.openedOf) {
		defer m.mu.Unlock()
		return m.opened
	}
	m.mu.Unlock()
	opened, _ := m.machine.Opened(ctx, pids)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opened, m.openedAt, m.openedOf = opened, now, pids
	return opened
}

// workDirs is where every program works. It is asked again only now and then.
func (m *Monitor) workDirs(ctx context.Context, now time.Time) map[int]string {
	m.mu.Lock()
	dirs, fresh := m.dirs, now.Sub(m.dirsAt) < openedFor
	m.mu.Unlock()
	if fresh {
		return dirs
	}
	dirs, _ = m.machine.Dirs(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dirs, m.dirsAt = dirs, now
	return dirs
}

func (m *Monitor) guard(look Look, disk Disk, t *tree, dirs map[int]string) guard {
	where := newWhereabouts(m.machine)
	return guard{look: look, where: where, running: t.names(), uses: t.workplaces(dirs, where), data: disk.Data}
}

// Due reports whether some sizes are old enough to measure them again.
func (m *Monitor) Due(disk Disk, now time.Time) bool {
	m.load()
	for _, src := range disk.Sources {
		got, sizing := m.last(src.ID)
		if src.Enabled && !sizing && got.old(now, src.Every) {
			return true
		}
	}
	got, sizing := m.last(domain.SystemBright)
	return !sizing && len(disk.Places) > 0 && got.old(now, ownEvery)
}

const (
	ownEvery = 10 * time.Minute
	// sizeAtLeast is the time between two measurements of a source, also when somebody asks for one.
	sizeAtLeast = time.Minute
)

// Measure asks every tool for its rows and sizes. It takes as long as the tools do, so it belongs
// in the background. Without force it asks only for what is old.
func (m *Monitor) Measure(ctx context.Context, disk Disk, now time.Time, force bool) {
	m.load()
	var wait sync.WaitGroup
	for _, src := range disk.Sources {
		if !src.Enabled || !m.start(src.ID, src.Every, now, force) {
			continue
		}
		wait.Go(func() {
			facts, err := m.ask(ctx, src, src.List, "", src.Rows)
			m.finish(src.ID, measured{Facts: facts}, err)
		})
	}
	if len(disk.Places) > 0 && m.start(domain.SystemBright, ownEvery, now, force) {
		wait.Go(func() {
			got := measured{Places: map[string]Usage{}}
			for _, p := range disk.Places {
				if u, err := m.size(ctx, p.Paths); err == nil {
					got.Places[p.ID] = u
				}
			}
			m.finish(domain.SystemBright, got, ctx.Err())
		})
	}
	wait.Wait()
}

func (m *Monitor) size(ctx context.Context, paths []string) (Usage, error) {
	var sum Usage
	var problems []error
	for _, path := range paths {
		u, err := m.machine.Size(ctx, path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			problems = append(problems, err)
		}
		sum.Bytes += u.Bytes
		if u.Changed.After(sum.Changed) {
			sum.Changed = u.Changed
		}
	}
	return sum, errors.Join(problems...)
}

// ask runs a command of a source and reads the rows in its answer.
func (m *Monitor) ask(ctx context.Context, src domain.SystemSource, command []string, id, rowsAt string) ([]fact, error) {
	answer, err := m.run(ctx, src, command, id)
	if err != nil {
		return nil, err
	}
	return readFacts(answer, rowsAt, src.Fields)
}

func (m *Monitor) run(ctx context.Context, src domain.SystemSource, command []string, id string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, src.Timeout)
	defer cancel()
	return m.machine.Run(ctx, fill(command, id))
}

func fill(command []string, id string) []string {
	out := slices.Clone(command)
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], "{id}", id)
	}
	return out
}

func (m *Monitor) start(id string, every time.Duration, now time.Time, force bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if force {
		every = 0
	}
	if m.sizing[id] || !m.sizes[id].old(now, every) {
		return false
	}
	m.sizing[id] = true
	return true
}

// finish keeps the last good rows when a tool did not answer.
func (m *Monitor) finish(id string, got measured, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sizing, id)
	got.At = time.Now()
	if err != nil {
		got = m.sizes[id]
		got.Problem = err.Error()
	}
	got.Tried = time.Now()
	m.sizes[id] = got
	m.save()
}

func (m *Monitor) last(id string) (measured, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sizes[id], m.sizing[id]
}

// load takes over what another Bright measured since.
func (m *Monitor) load() {
	if m.file == "" {
		return
	}
	raw, err := os.ReadFile(m.file)
	if err != nil {
		return
	}
	var kept map[string]measured
	if json.Unmarshal(raw, &kept) != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, got := range kept {
		if got.Tried.After(m.sizes[id].Tried) {
			m.sizes[id] = got
		}
	}
}

// save replaces the file as a whole, so that nobody reads half of it. The caller holds the lock.
func (m *Monitor) save() {
	if m.file == "" {
		return
	}
	raw, err := json.Marshal(m.sizes)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(m.file), filepath.Base(m.file)+".*")
	if err != nil {
		return
	}
	_, err = tmp.Write(raw)
	if err = cmp.Or(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), m.file)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
}

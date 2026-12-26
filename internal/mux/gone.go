package mux

import (
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// leaving follows the programs of a pane that has ended or was stopped, until the last one is gone. A
// pane counts as not alive before that: its program can still be saving something.
type leaving struct {
	once sync.Once
	over atomic.Bool
}

// follow looks until nobody is left in the process group. It notes that at once, because the number of
// a group is given to others later.
func (l *leaving) follow(group int) {
	l.once.Do(func() {
		go func() {
			const often, seldom, soon = 20 * time.Millisecond, time.Second, 10 * time.Second
			for began := time.Now(); group > 0 && !errors.Is(syscall.Kill(-group, 0), syscall.ESRCH); {
				if time.Since(began) < soon {
					time.Sleep(often)
				} else {
					time.Sleep(seldom)
				}
			}
			l.over.Store(true)
		}()
	})
}

func (l *leaving) done() bool { return l.over.Load() }

func (s *paneSession) gone() bool { return s.leaving.done() }

// leftBefore is for a pane that ended before this daemon had it. When its programs were gone by then,
// its number can belong to others now, so nobody looks at that.
func (s *paneSession) leftBefore(stillLeaves bool) {
	group := 0
	if stillLeaves {
		s.mu.RLock()
		group = s.pid
		s.mu.RUnlock()
	}
	s.leaving.follow(group)
}

// Gone reports whether no program of a pane is left. What one of them started in a process group of its
// own is not looked at: Offspring has that.
func (m *Multiplexer) Gone(paneID string) bool {
	sess, err := m.session(paneID)
	return err != nil || sess.gone()
}

// Program is one that runs on this Mac.
type Program struct {
	pid, parent int
	since       string // with the number it names one program for ever
	command     string
}

// String is what a person or an agent needs to find it.
func (p Program) String() string { return p.command + " (process " + strconv.Itoa(p.pid) + ")" }

func (p Program) id() int               { return p.pid }
func (p Program) isOf(pid int) bool     { return p.parent == pid }
func (p Program) is(other Program) bool { return p.pid == other.pid && p.since == other.since }

// Offspring are the programs that the program of a pane started, and those that they started.
func (m *Multiplexer) Offspring(paneID string) []Program {
	sess, err := m.session(paneID)
	if err != nil {
		return nil
	}
	pid := sess.info().PID
	if pid <= 0 {
		return nil
	}
	all := programs()
	var under []Program
	for todo := []int{pid}; len(todo) > 0; todo = todo[1:] {
		for _, p := range all {
			if p.isOf(todo[0]) && !slices.ContainsFunc(under, p.is) {
				under, todo = append(under, p), append(todo, p.id())
			}
		}
	}
	return under
}

// StillRun are those of some programs that have not ended.
func (m *Multiplexer) StillRun(some []Program) []Program {
	if len(some) == 0 {
		return nil
	}
	now := programs()
	return slices.DeleteFunc(slices.Clone(some), func(p Program) bool {
		return !slices.ContainsFunc(now, p.is)
	})
}

// programs are all that run. One that has ended and that nobody asked about yet does not count.
func programs() []Program {
	cmd := exec.Command("ps", "-A", "-ww", "-o", "pid=,ppid=,stat=,lstart=,command=")
	cmd.Env = []string{"LC_ALL=C", "PATH=/bin:/usr/bin"}
	raw, err := cmd.Output()
	if err != nil {
		return nil
	}
	var out []Program
	for line := range strings.Lines(string(raw)) {
		const before = 8 // pid, parent, state and the five words of the time
		f := strings.Fields(line)
		if len(f) <= before || strings.HasPrefix(f[2], "Z") {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		parent, _ := strconv.Atoi(f[1])
		out = append(out, Program{pid: pid, parent: parent, since: strings.Join(f[3:before], " "), command: strings.Join(f[before:], " ")})
	}
	return out
}

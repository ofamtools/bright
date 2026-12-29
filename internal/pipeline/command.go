package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
)

// stopGrace is how long the programs of a step have to end by themselves at a stop. An upgrade of
// the daemon does not wait much longer than this.
const stopGrace = time.Second

// tailBytes is how much of the output is on the run while the command goes on.
const tailBytes = 1900

// runCommand runs the command of a step with sh and gives back what it wrote. When ctx ends, all
// programs that it started end too. gate is asked first whether it may start. tell gets the last
// lines while it runs, and can be nil.
func runCommand(ctx context.Context, gate startGate, step StepSpec, cwd string, env []string, tell func(tail string)) (string, error) {
	return runCommandInto(ctx, gate, step, cwd, env, newLiveOutput(tell))
}

func runCommandTimed(ctx context.Context, gate startGate, step StepSpec, cwd string, env []string, tell func(tail string)) (string, time.Duration, error) {
	out := newLiveOutput(tell)
	text, err := runCommandInto(ctx, gate, step, cwd, env, out)
	return text, out.waited(), err
}

func runCommandInto(ctx context.Context, gate startGate, step StepSpec, cwd string, env []string, out *liveOutput) (text string, err error) {
	defer func() { text = strings.TrimSpace(out.finish()) }()
	if err := domain.CheckCwd(cwd); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	gateStart := time.Now()
	if err := gate.mayStart(ctx, domain.ProgramStart{Text: step.Command}); err != nil {
		return "", err
	}
	if w := time.Since(gateStart); w >= 10*time.Millisecond {
		out.addWait(w)
	}
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	defer r.Close()
	cmd := exec.Command("sh", "-c", step.Command)
	cmd.Dir = cwd
	cmd.Env = commandEnv(step, env)
	cmd.Stdout, cmd.Stderr = w, w
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	_ = w.Close()
	if errors.Is(err, syscall.E2BIG) {
		return "", fmt.Errorf("the command and its values are too long to start: %w", err)
	}
	if err != nil {
		return "", err
	}

	ended := make(chan error, 1)
	go func() {
		// As ever, the step goes on until nobody can write to its output any more.
		_, _ = io.Copy(out, r)
		ended <- cmd.Wait()
	}()
	select {
	case err = <-ended:
	case <-ctx.Done():
		endPrograms(cmd.Process.Pid)
		_ = r.Close() // a program that went its own way can still hold it
		<-ended
		err = ctx.Err()
	}
	return "", err
}

// commandEnv is the environment of a command. The values of the run are in it, and with cleanEnv
// nothing of Bright.
func commandEnv(step StepSpec, env []string) []string {
	all := append(os.Environ(), env...)
	if step.CleanEnv {
		all = slices.DeleteFunc(all, func(kv string) bool {
			return strings.HasPrefix(kv, "BRIGHT_") || strings.HasPrefix(kv, "MAB_")
		})
	}
	return append(all, step.ValueEnv...)
}

// endPrograms ends the program with this ID, which has a process group of its own, and all that it
// started, also what made a group for itself. First they are asked.
func endPrograms(pid int) {
	groups := groupsUnder(pid)
	signalAll(groups, syscall.SIGTERM)
	for end := time.Now().Add(stopGrace); time.Now().Before(end) && signalAll(groups, 0); {
		time.Sleep(10 * time.Millisecond)
	}
	signalAll(groups, syscall.SIGKILL)
}

// signalAll is true when somebody was there to get it.
func signalAll(groups []int, sig syscall.Signal) bool {
	got := false
	for _, group := range groups {
		got = syscall.Kill(-group, sig) == nil || got
	}
	return got
}

// groupsUnder are the process groups of a program and of all programs under it.
func groupsUnder(pid int) []int {
	groups := []int{pid}
	raw, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,pgid=").Output()
	if err != nil {
		return groups
	}
	type program struct{ pid, group int }
	children := map[int][]program{}
	for line := range strings.Lines(string(raw)) {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		id, _ := strconv.Atoi(f[0])
		parent, _ := strconv.Atoi(f[1])
		group, _ := strconv.Atoi(f[2])
		children[parent] = append(children[parent], program{id, group})
	}
	for todo := []int{pid}; len(todo) > 0; todo = todo[1:] {
		for _, child := range children[todo[0]] {
			todo = append(todo, child.pid)
			if child.group > 1 && !slices.Contains(groups, child.group) {
				groups = append(groups, child.group)
			}
		}
	}
	return groups
}

// liveOutput keeps what a command writes, and tells the end of it now and then.
type liveOutput struct {
	mu             sync.Mutex
	buf            bytes.Buffer
	heavyWaitStart time.Time
	heavyWait      time.Duration
	news           chan struct{}
	over           chan struct{}
	told           chan struct{} // closed when nothing is told any more
}

func newLiveOutput(tell func(tail string)) *liveOutput {
	o := &liveOutput{news: make(chan struct{}, 1), over: make(chan struct{}), told: make(chan struct{})}
	if tell == nil {
		close(o.told)
	} else {
		go o.tellTo(tell)
	}
	return o
}

func (o *liveOutput) Write(b []byte) (int, error) {
	o.mu.Lock()
	if bytes.Contains(b, []byte("waiting for the heavy-check lock")) {
		if o.heavyWaitStart.IsZero() {
			o.heavyWaitStart = time.Now()
		}
	} else if !o.heavyWaitStart.IsZero() && len(bytes.TrimSpace(b)) > 0 {
		o.heavyWait += time.Since(o.heavyWaitStart)
		o.heavyWaitStart = time.Time{}
	}
	n, err := o.buf.Write(b)
	o.mu.Unlock()
	select {
	case o.news <- struct{}{}:
	default:
	}
	return n, err
}

func (o *liveOutput) addWait(d time.Duration) {
	o.mu.Lock()
	o.heavyWait += d
	o.mu.Unlock()
}

func (o *liveOutput) waited() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.heavyWaitStart.IsZero() {
		o.heavyWait += time.Since(o.heavyWaitStart)
		o.heavyWaitStart = time.Time{}
	}
	return o.heavyWait
}

var (
	heavyTimingRe = regexp.MustCompile(`waited\s+(\d+)(ms|s)\s+ran\s+(\d+)(ms|s)`)
	waitMsRe      = regexp.MustCompile(`(?i)\bwait_?ms[=:]\s*(\d+)`)
	workMsRe      = regexp.MustCompile(`(?i)\bwork_?ms[=:]\s*(\d+)`)
)

// parseStepTiming splits total attempt duration into waitMs (heavy/gate lock wait) and workMs.
func parseStepTiming(output string, total, observedWait time.Duration) (waitMs, workMs int64) {
	totalMs := max(int64(0), total.Milliseconds())
	toMs := func(raw, unit string) int64 {
		n, _ := strconv.ParseInt(raw, 10, 64)
		if unit == "s" {
			return n * 1000
		}
		return n
	}
	if m := heavyTimingRe.FindStringSubmatch(output); len(m) == 5 {
		return toMs(m[1], m[2]), toMs(m[3], m[4])
	}
	wm, rm := waitMsRe.FindStringSubmatch(output), workMsRe.FindStringSubmatch(output)
	if len(wm) == 2 || len(rm) == 2 {
		if len(wm) == 2 {
			waitMs = toMs(wm[1], "ms")
		}
		if len(rm) == 2 {
			workMs = toMs(rm[1], "ms")
		}
		if len(rm) != 2 && totalMs > 0 {
			workMs = max(int64(0), totalMs-waitMs)
		} else if len(wm) != 2 && totalMs > 0 {
			waitMs = max(int64(0), totalMs-workMs)
		}
		return max(int64(0), waitMs), max(int64(0), workMs)
	}
	waitMs = min(max(int64(0), observedWait.Milliseconds()), max(totalMs, int64(0)))
	if totalMs == 0 {
		waitMs = max(int64(0), observedWait.Milliseconds())
	}
	return waitMs, max(int64(0), totalMs-waitMs)
}

// tellTo tells the first output at once, and more of it every outputEvery.
func (o *liveOutput) tellTo(tell func(tail string)) {
	defer close(o.told)
	for {
		select {
		case <-o.over:
			return
		case <-o.news:
		}
		if tail := o.tail(); tail != "" {
			tell(tail)
		}
		select {
		case <-o.over:
			return
		case <-time.After(outputEvery):
		}
	}
}

// tail is the last lines, from the beginning of a line.
func (o *liveOutput) tail() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	raw := o.buf.Bytes()
	if len(raw) > tailBytes {
		raw = raw[len(raw)-tailBytes:]
		if _, rest, ok := bytes.Cut(raw, []byte("\n")); ok && len(rest) > 0 {
			raw = rest
		}
		for len(raw) > 0 && !utf8.RuneStart(raw[0]) {
			raw = raw[1:]
		}
	}
	return strings.TrimSpace(string(raw))
}

// finish is all of it. After that nothing is told.
func (o *liveOutput) finish() string {
	close(o.over)
	<-o.told
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

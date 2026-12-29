// Package sysmon says what uses the processor, the memory and the disk, and how safe it is to
// stop a program or to free a place. It knows nothing of the store or the screen: facts about
// panes, tasks and settings come in with a Look.
package sysmon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"ofam.dev/mabuchii/internal/domain"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Program is one running program.
type Program struct {
	PID, PPID, UID int
	CPU            float64 // percent of one core
	RSS            uint64
	Started        time.Time
	Terminal       bool   // it runs in a terminal
	Command        string // the file that runs, or the name that the program gave itself
	Args           string // the whole command line. It can hold secrets: it never leaves this package
}

// Opened is what a program has open that says if somebody needs it.
type Opened struct {
	Dir   string   // the folder it works in
	Ports []string // sockets of any kind, in words
}

// Usage is the room that a folder takes, and when something in it last changed.
type Usage struct {
	Bytes   uint64
	Changed time.Time
}

// Machine is the computer. Tests use one that is made up.
type Machine interface {
	Programs(ctx context.Context) ([]Program, error)
	// Opened looks at a few programs. One that it could not look at is missing in the answer.
	Opened(ctx context.Context, pids []int) (map[int]Opened, error)
	// Dirs is the folder that each program works in.
	Dirs(ctx context.Context) (map[int]string, error)
	Signal(pid int, force bool) error
	// Run runs a command without a shell and without input, and returns what it printed.
	Run(ctx context.Context, command []string) ([]byte, error)
	Size(ctx context.Context, path string) (Usage, error)
	// Real is where a path leads to when every link in it is followed.
	Real(path string) (string, error)
}

// Host is the computer that Bright runs on.
type Host struct{}

var errNoExec = errors.New("programs are not looked at while BRIGHT_NO_EXEC is set")

func (Host) Programs(ctx context.Context) ([]Program, error) {
	// ps gives the start in the words of the user's language, unless told otherwise.
	facts, err := run(ctx, []string{"LC_ALL=C"}, "ps", "-A", "-ww", "-o", "pid=,ppid=,uid=,stat=,tty=,%cpu=,rss=,lstart=,comm=")
	if err != nil {
		return nil, err
	}
	lines, err := run(ctx, nil, "ps", "-A", "-ww", "-o", "pid=,args=")
	if err != nil {
		return nil, err
	}
	return parsePrograms(facts, lines), nil
}

const (
	factFields = 12 // before the command: pid ppid uid stat tty cpu rss, and five for the start
	startForm  = "Mon Jan 2 15:04:05 2006"
)

func parsePrograms(facts, lines []byte) []Program {
	args := map[int]string{}
	eachLine(lines, func(line string) {
		pid, rest, _ := strings.Cut(line, " ")
		if n, err := strconv.Atoi(pid); err == nil {
			args[n] = strings.TrimSpace(rest)
		}
	})
	var out []Program
	eachLine(facts, func(line string) {
		f := strings.Fields(line)
		if len(f) <= factFields || strings.HasPrefix(f[3], "Z") { // Z has ended already
			return
		}
		var p Program
		var errs [6]error
		p.PID, errs[0] = strconv.Atoi(f[0])
		p.PPID, errs[1] = strconv.Atoi(f[1])
		p.UID, errs[2] = strconv.Atoi(f[2])
		p.CPU, errs[3] = strconv.ParseFloat(f[5], 64)
		kilobytes, err := strconv.ParseUint(f[6], 10, 64)
		errs[4] = err
		p.Started, errs[5] = time.ParseInLocation(startForm, strings.Join(f[7:factFields], " "), time.Local)
		if errors.Join(errs[:]...) != nil {
			return
		}
		p.Terminal = !strings.HasPrefix(f[4], "?") && f[4] != "-"
		p.RSS, p.Command, p.Args = kilobytes*1024, strings.Join(f[factFields:], " "), args[p.PID]
		out = append(out, p)
	})
	return out
}

func eachLine(text []byte, do func(string)) {
	scan := bufio.NewScanner(bytes.NewReader(text))
	scan.Buffer(nil, 4<<20)
	for scan.Scan() {
		do(strings.TrimSpace(scan.Text()))
	}
}

// Opened asks lsof, which macOS has and Linux often has. Without it nothing is known.
func (Host) Opened(ctx context.Context, pids []int) (map[int]Opened, error) {
	if len(pids) == 0 {
		return nil, nil
	}
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	// lsof also fails when one of the programs ended meanwhile, so its answer counts anyway.
	dirs, err := run(ctx, nil, "lsof", "-nP", "-a", "-p", strings.Join(list, ","), "-d", "cwd", "-Fpn")
	if len(dirs) == 0 {
		return nil, fmt.Errorf("lsof: %w", errors.Join(err, errors.New("no answer")))
	}
	out := map[int]Opened{}
	parseOpened(dirs, func(pid int, name string) { out[pid] = Opened{Dir: name} })
	for _, kind := range []string{"-i", "-U"} {
		sockets, err := run(ctx, nil, "lsof", "-nP", "-a", "-p", strings.Join(list, ","), kind, "-Fpn")
		if err != nil && !foundNone(err) {
			return nil, fmt.Errorf("lsof: %w", err) // no answer is not the same as no sockets
		}
		parseOpened(sockets, func(pid int, name string) {
			o, ok := out[pid]
			if text := socketText(name); ok && text != "" {
				o.Ports = append(o.Ports, text)
				out[pid] = o
			}
		})
	}
	return out, nil
}

// foundNone tells "there is nothing" from a failure: lsof ends with 1 for both, but it only
// explains a failure, and run keeps the plain exit code when there is no explanation.
func foundNone(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

func socketText(name string) string {
	switch {
	case strings.HasPrefix(name, "/"):
		return "a socket"
	case strings.Contains(name, "->0x") || !strings.Contains(name, ":"):
		return "" // a pair of pipes inside the program or with its parent
	case strings.Contains(name, "->"):
		return "a network connection"
	}
	return "port " + name[strings.LastIndex(name, ":")+1:]
}

func (Host) Dirs(ctx context.Context) (map[int]string, error) {
	text, err := run(ctx, nil, "lsof", "-nP", "-a", "-u", strconv.Itoa(os.Getuid()), "-d", "cwd", "-Fpn")
	if err != nil && !foundNone(err) {
		return nil, fmt.Errorf("lsof: %w", err)
	}
	out := map[int]string{}
	parseOpened(text, func(pid int, name string) { out[pid] = name })
	if len(out) == 0 {
		return nil, errors.New("lsof: no answer")
	}
	return out, nil
}

func parseOpened(text []byte, found func(pid int, name string)) {
	pid := 0
	eachLine(text, func(line string) {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid > 0:
			found(pid, line[1:])
		}
	})
}

func (Host) Signal(pid int, force bool) error {
	if pid <= 1 {
		return fmt.Errorf("pid %d is not a program that can be stopped", pid)
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	return syscall.Kill(pid, sig)
}

func (Host) Run(ctx context.Context, command []string) ([]byte, error) {
	if len(command) == 0 {
		return nil, errors.New("the tool names no command for this")
	}
	return run(ctx, nil, command[0], command[1:]...)
}

func run(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
	if domain.Env("NO_EXEC") == "1" {
		return nil, errNoExec
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.WaitDelay = time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	switch {
	case err == nil:
		return out.Bytes(), nil
	case errors.Is(err, exec.ErrNotFound):
		return nil, fmt.Errorf("%s is not installed, or not in the PATH", name)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s took too long", name)
	}
	if text := strings.TrimSpace(problem.String()); text != "" {
		err = errors.New(text[strings.LastIndex(text, "\n")+1:])
	}
	return out.Bytes(), fmt.Errorf("%s: %w", name, err)
}

// Size adds up the blocks on the disk, as du does. It follows no link and stays on one disk.
func (Host) Size(ctx context.Context, path string) (Usage, error) {
	var u Usage
	info, err := os.Lstat(path)
	if err != nil {
		return u, err
	}
	top, _ := info.Sys().(*syscall.Stat_t)
	type file struct{ dev, ino uint64 }
	seen := map[file]bool{}
	err = filepath.WalkDir(path, func(_ string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil // a folder that cannot be read, or that went away
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || top == nil {
			u.Bytes += uint64(info.Size())
			return nil
		}
		if st.Dev != top.Dev {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			f := file{uint64(st.Dev), uint64(st.Ino)}
			if seen[f] {
				return nil
			}
			seen[f] = true
		}
		u.Bytes += uint64(st.Blocks) * 512
		if info.ModTime().After(u.Changed) {
			u.Changed = info.ModTime()
		}
		return nil
	})
	return u, err
}

func (Host) Real(path string) (string, error) { return filepath.EvalSymlinks(path) }

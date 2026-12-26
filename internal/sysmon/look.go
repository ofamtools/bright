package sysmon

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Look is what Bright knows and what the settings say, at one moment.
type Look struct {
	Now      time.Time
	Self     int // the pid of the Bright that asks
	Daemon   int // the pid of Bright's daemon, or 0
	UID      int
	Panes    []Pane
	Services []Service
	Agents   []string // the names of agent programs

	KeepPaths   []string // nothing below these is ever offered
	SystemPaths []string // programs from here are part of the system
	TempPaths   []string // programs from here are leftovers once their parent is gone
	Quiet       time.Duration
	LeftoverAge time.Duration
	StopWait    time.Duration
}

// Pane is a running pane. PID is 0 when the daemon is too old to say.
type Pane struct {
	ID, Title, Agent, TaskID, Task string
	PID                            int
	Working                        bool
}

// Service is a program that Bright was told about.
type Service struct {
	Title string
	PID   int
	Port  string
}

// Folders reads a setting with one folder after the other, separated by commas. It knows ~ and
// $TMPDIR, and adds where a link leads to: /tmp is /private/tmp on macOS.
func Folders(text string) []string {
	var out []string
	for dir := range strings.SplitSeq(text, ",") {
		dir = os.ExpandEnv(strings.TrimSpace(dir))
		if rest, ok := strings.CutPrefix(dir, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				continue
			}
			dir = filepath.Join(home, rest)
		}
		if !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" {
			continue
		}
		dir = filepath.Clean(dir)
		out = append(out, dir)
		if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
			out = append(out, real)
		}
	}
	return out
}

// inside is the folder of dirs that holds path, or "".
func inside(path string, dirs []string) string {
	for _, dir := range dirs {
		if path == dir || strings.HasPrefix(path, dir+"/") {
			return dir
		}
	}
	return ""
}

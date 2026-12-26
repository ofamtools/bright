package sysmon

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	KeepProblem string   // why nobody knows what to keep: then no place is offered
	Waits       []string // names of programs that do nothing on purpose, such as a shell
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

// AlwaysKept is never freed, whatever the setting says.
const AlwaysKept = "/Volumes/yaba"

// KeptFolders reads the setting with the folders to keep. One that cannot be understood is an
// error: it may be the one that matters.
func KeptFolders(text string) ([]string, error) {
	kept := Folders(AlwaysKept)
	for _, dir := range strings.Split(text, ",") {
		got := Folders(dir)
		if len(got) == 0 {
			return kept, fmt.Errorf("it has no folder in %q", strings.TrimSpace(dir))
		}
		kept = append(kept, got...)
	}
	return kept, nil
}

// insideFold is inside for a disk that takes /volumes and /Volumes for the same.
func insideFold(path string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		return inside(strings.ToLower(path), []string{strings.ToLower(dir)}) != ""
	})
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

package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/defs/harnesses"
)

// Step is one tool call that works in a folder or writes a file. Calls that only read are left
// out: somebody who looks at a worktree does not work there.
type Step struct {
	Start time.Time
	End   time.Time // zero while it runs, or when the tool does not say
	Dirs  []string  // the folders that its command goes into
	Files []string  // the files that an edit tool wrote
}

// OpenSteps names a conversation of which only the steps are read. helper is true for a
// conversation of a subagent.
func OpenSteps(tool, path string, helper bool) (*Reader, error) {
	r, err := Open(tool, path)
	if err != nil {
		return nil, err
	}
	if formats[r.tool].steps == nil {
		return nil, errors.New("Bright cannot tell where " + tool + " works")
	}
	r.work = &workLog{helper: helper, running: map[string]int{}}
	return r, nil
}

// Steps are the steps that were read so far, the oldest first.
func (r *Reader) Steps() []Step {
	if r.work == nil {
		return nil
	}
	return r.work.all()
}

// Helpers are the conversations of the subagents of one, with their names where the tool saves
// them. Claude keeps them in a folder beside it.
func Helpers(tool, path string) map[string]string {
	if Tool(tool) != "claude" {
		return nil
	}
	out := map[string]string{}
	dir := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	_ = filepath.WalkDir(dir, func(file string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(file) == ".jsonl" {
			out[file] = ""
			var about struct {
				Description string `json:"description"`
			}
			if raw, err := os.ReadFile(strings.TrimSuffix(file, ".jsonl") + ".meta.json"); err == nil && json.Unmarshal(raw, &about) == nil {
				out[file] = strings.TrimSpace(about.Description)
			}
		}
		return nil
	})
	return out
}

// workLog collects the steps of one conversation.
type workLog struct {
	helper  bool
	steps   []Step
	running map[string]int // the call to its step
}

func (w *workLog) all() []Step { return slices.Clone(w.steps) }

func (w *workLog) anew() *workLog {
	if w == nil {
		return nil
	}
	return &workLog{helper: w.helper, running: map[string]int{}}
}

func (w *workLog) begin(call string, s Step) {
	if s.Start.IsZero() || len(s.Dirs)+len(s.Files) == 0 {
		return
	}
	w.steps = append(w.steps, s)
	w.running[call] = len(w.steps) - 1
}

func (w *workLog) end(call string, at time.Time) {
	if i, ok := w.running[call]; ok {
		w.steps[i].End = at
		delete(w.running, call)
	}
}

// reFullPath finds a full path in a command, but not /dev/null.
var reFullPath = regexp.MustCompile(`(?:^|[\s"'=(:,>])(?:~|\$HOME|\$\{HOME\}|/(?:[a-ce-zA-Z]|d[^e])[\w.-]*)`)

func (w *workLog) endAll(at time.Time) {
	for call := range w.running {
		w.end(call, at)
	}
}

func (w *workLog) busy() bool { return len(w.running) > 0 }

// here is the folder that a command starts in, when that says something. A subagent is often put
// in the worktree of somebody else, and then names its own folder in each command. Only a command
// without any full path must mean the folder it is in.
func (w *workLog) here(cwd, command string) string {
	if w.helper && reFullPath.MatchString(command) {
		return ""
	}
	return cwd
}

var (
	keyCall  = []byte(`"tool_use_id":"`)
	keyTime  = []byte(`"timestamp":"`)
	useMark  = []byte(`"type":"tool_use"`)
	fromTool = []byte(`"type":"assistant"`)
	fromUser = []byte(`"type":"user"`)
)

func stepsClaude(w *workLog, line []byte) {
	// Most lines are the output of tools. They are long, so only their marks are looked at.
	if bytes.Contains(line, keyCall) && bytes.Contains(line, fromUser) {
		if !w.busy() {
			return
		}
		at, _ := time.Parse(time.RFC3339, textAfter(line[max(0, bytes.LastIndex(line, keyTime)):], keyTime))
		for rest := line; ; {
			i := bytes.Index(rest, keyCall)
			if i < 0 {
				return
			}
			w.end(textAfter(rest[i:], keyCall), at)
			rest = rest[i+len(keyCall):]
		}
	}
	if !bytes.Contains(line, useMark) || !bytes.Contains(line, fromTool) {
		return
	}
	var l struct {
		Type    string    `json:"type"`
		At      time.Time `json:"timestamp"`
		Cwd     string    `json:"cwd"`
		Message struct {
			Content []struct {
				Type  string `json:"type"`
				ID    string `json:"id"`
				Name  string `json:"name"`
				Input struct {
					File     string `json:"file_path"`
					Notebook string `json:"notebook_path"`
					Command  string `json:"command"`
				} `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &l) != nil || l.Type != "assistant" {
		return
	}
	for _, b := range l.Message.Content {
		if b.Type != "tool_use" {
			continue
		}
		s := Step{Start: l.At}
		switch {
		case harnesses.ToolCategory("claude", "edit", b.Name):
			s.Files = paths(firstOf(b.Input.File, b.Input.Notebook))
		case harnesses.ToolCategory("claude", "shell", b.Name):
			s.Dirs = shellDirs(b.Input.Command, w.here(l.Cwd, b.Input.Command))
		}
		w.begin(b.ID, s)
	}
}

func stepsAntigravity(w *workLog, line []byte) {
	var l struct {
		At    time.Time `json:"created_at"`
		Calls []struct {
			Name string `json:"name"`
			Args struct {
				Path    string `json:"Path"`
				Command string `json:"CommandLine"`
				Cwd     string `json:"Cwd"`
			} `json:"args"`
		} `json:"tool_calls"`
	}
	if at, err := time.Parse(time.RFC3339, textAfter(line, []byte(`"created_at":"`))); err == nil {
		w.endAll(at) // the next line is written when the call has ended
	}
	if !bytes.Contains(line, []byte(`"tool_calls"`)) || json.Unmarshal(line, &l) != nil {
		return
	}
	for i, c := range l.Calls {
		s := Step{Start: l.At}
		switch {
		case harnesses.ToolCategory("antigravity", "edit", c.Name):
			s.Files = paths(c.Args.Path)
		case harnesses.ToolCategory("antigravity", "shell", c.Name):
			s.Dirs = shellDirs(c.Args.Command, c.Args.Cwd)
		}
		w.begin(strconv.Itoa(i), s)
	}
}

var (
	reWorkdir = regexp.MustCompile(`\bworkdir\\?["']?\s*:\s*\\?["']([^"'\\]+)`)
	rePatched = regexp.MustCompile(`\*\*\* (?:Add|Update|Delete) File: ([^\n\\]+)`)
)

func stepsCodex(w *workLog, line []byte) {
	if !bytes.Contains(line, []byte(`_call`)) {
		return
	}
	var l struct {
		At      time.Time `json:"timestamp"`
		Payload struct {
			Type      string `json:"type"`
			Call      string `json:"call_id"`
			Input     string `json:"input"`
			Arguments string `json:"arguments"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	switch p := l.Payload; {
	case harnesses.ToolCategory("codex", "output", p.Type):
		w.end(p.Call, l.At)
	case harnesses.ToolCategory("codex", "call", p.Type):
		text, s := p.Input+"\n"+p.Arguments, Step{Start: l.At}
		s.Dirs = shellDirs(text, "")
		for _, m := range reWorkdir.FindAllStringSubmatch(text, -1) {
			s.Dirs = append(s.Dirs, paths(m[1])...)
		}
		for _, m := range rePatched.FindAllStringSubmatch(text, -1) {
			s.Files = append(s.Files, paths(strings.TrimSpace(m[1]))...)
		}
		w.begin(p.Call, s)
	}
}

var (
	reGoesTo   = regexp.MustCompile(`(?:^|[\s;&|({"'])(?:cd|-C|--cwd|worktree add(?:\s+-{1,2}\w+(?:\s+[^\s/~]\S*)?)*)\s+("[^"]+"|'[^']+'|[^\s;&|)"']+)`)
	reWritesTo = regexp.MustCompile(`>\s*("[^"]+"|'[^']+'|[^\s;&|)"']+)`)
	reNamed    = regexp.MustCompile(`(?:^|[\s;&(])(\w+)=("[^"]+"|'[^']+'|[^\s;&|)"']+)`)
	reHeredoc  = regexp.MustCompile(`<<-?\s*["']?(\w+)["']?`)
)

// shellDirs are the folders that a command goes into or writes to. cwd is where it starts, if
// that is known.
func shellDirs(command, cwd string) []string {
	command = withoutHeredocs(command)
	var names []string
	for _, m := range reNamed.FindAllStringSubmatch(command, -1) {
		if value := strings.Trim(m[2], `"'`); strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~/") || strings.HasPrefix(value, "$HOME/") {
			names = append(names, "${"+m[1]+"}", value, "$"+m[1], value)
		}
	}
	fill := strings.NewReplacer(names...)
	var out []string
	add := func(text string) bool {
		found := paths(fill.Replace(strings.Trim(text, `"'`)))
		out = append(out, found...)
		return len(found) > 0
	}
	moved := false
	for _, m := range reGoesTo.FindAllStringSubmatch(command, -1) {
		moved = add(m[1]) || moved
	}
	if !moved && cwd != "" {
		out = append(out, paths(cwd)...)
	}
	for _, m := range reWritesTo.FindAllStringSubmatch(command, -1) {
		if text := strings.Trim(m[1], `"'`); !strings.HasPrefix(text, "/dev/") {
			add(text)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// withoutHeredocs leaves out texts that a command hands to a program: they can hold anything.
func withoutHeredocs(command string) string {
	if !strings.Contains(command, "<<") {
		return command
	}
	var out []string
	until := ""
	for line := range strings.SplitSeq(command, "\n") {
		if until != "" {
			if strings.TrimSpace(line) == until {
				until = ""
			}
			continue
		}
		if m := reHeredoc.FindStringSubmatch(line); m != nil {
			until = m[1]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// paths is a full path as a list, or nothing for any other text.
func paths(text string) []string {
	home, _ := os.UserHomeDir()
	for _, sign := range []string{"~/", "$HOME/", "${HOME}/"} {
		if rest, ok := strings.CutPrefix(text, sign); ok && home != "" {
			text = filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(text) {
		return nil
	}
	return []string{filepath.Clean(text)}
}

// textAfter is the text between a mark and the next quote.
func textAfter(line, mark []byte) string {
	_, rest, ok := bytes.Cut(line, mark)
	if !ok {
		return ""
	}
	text, _, _ := bytes.Cut(rest, []byte(`"`))
	return string(text)
}

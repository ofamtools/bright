package sysmon

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
)

//go:embed purposes.json
var purposeJSON []byte

// purposes says what well known programs do. The second text has a place for the first word
// after the program, when that word says what it works on.
var purposes = func() map[string][]string {
	out := map[string][]string{}
	if err := json.Unmarshal(purposeJSON, &out); err != nil {
		panic(err)
	}
	return out
}()

const (
	brightName = "bright"
	// idleBelow is the share of one core that a program with nothing to do stays under.
	idleBelow = 1.0
)

// tree is every running program, with who started whom.
type tree struct {
	look     Look
	programs map[int]Program
	children map[int][]int
	cores    int
	panes    map[int]Pane
	services map[int]Service
	opened   map[int]Opened    // of leftovers only
	asked    map[int]time.Time // was asked to stop, with its start
	windows  map[int]bool      // programs that a window of Bright runs in
	oldPanes bool              // the daemon does not say which programs its panes are
}

func newTree(look Look, programs []Program, cores int, asked map[int]time.Time) *tree {
	t := &tree{
		look: look, asked: asked, programs: make(map[int]Program, len(programs)), children: map[int][]int{}, cores: max(1, cores),
		panes: map[int]Pane{}, services: map[int]Service{}, windows: map[int]bool{},
	}
	for _, p := range programs {
		t.programs[p.PID] = p
	}
	for _, p := range programs {
		if p.PPID != p.PID {
			t.children[p.PPID] = append(t.children[p.PPID], p.PID)
		}
	}
	for _, p := range look.Panes {
		if p.PID > 0 {
			t.panes[p.PID] = p
		} else {
			t.oldPanes = true
		}
	}
	for _, s := range look.Services {
		if s.PID > 0 {
			t.services[s.PID] = s
		}
	}
	for _, p := range programs {
		if t.isBright(p) && !t.inPane(p.PID) {
			for up := p.PPID; up > 1 && !t.windows[up]; up = t.programs[up].PPID {
				t.windows[up] = true
			}
		}
	}
	return t
}

// inPane reports whether a pane started the program, or something that it started did.
func (t *tree) inPane(pid int) bool {
	for steps := 0; pid > 1 && steps < 64; steps++ {
		if _, ok := t.panes[pid]; ok {
			return true
		}
		if pid == t.look.Daemon {
			return false
		}
		pid = t.programs[pid].PPID
	}
	return false
}

// isBright is true for the owner's Bright, not for a copy that somebody tries out.
func (t *tree) isBright(p Program) bool {
	if p.PID == t.look.Self || p.PID == t.look.Daemon {
		return true
	}
	return t.mine(p) && programName(p) == brightName && inside(executable(p), t.look.TempPaths) == ""
}

func (t *tree) mine(p Program) bool { return p.UID == t.look.UID }

func (t *tree) orphan(p Program) bool {
	_, parent := t.programs[p.PPID]
	return p.PPID <= 1 || !parent
}

// top reports whether a program gets a row of its own, and not one below its parent.
func (t *tree) top(p Program) bool {
	if _, pane := t.panes[p.PID]; pane || t.orphan(p) {
		return true
	}
	return p.PID == t.look.Daemon || t.isBright(p) && !t.inPane(p.PID)
}

func (t *tree) program(pid int) (Program, bool) {
	p, runs := t.programs[pid]
	return p, runs
}

// know takes in what the programs of maybeLeft have open.
func (t *tree) know(opened map[int]Opened) { t.opened = opened }

// names are the names of everything that runs, in small letters. It is nil without a list.
func (t *tree) names() map[string]bool {
	if t == nil {
		return nil
	}
	out := map[string]bool{}
	for _, p := range t.programs {
		out[strings.ToLower(programName(p))] = true
		if app := appName(executable(p)); app != "" {
			out[strings.ToLower(app)] = true
		}
	}
	return out
}

// maybeLeft are the programs that may be leftovers, with everything below them.
func (t *tree) maybeLeft() []int {
	var out []int
	var add func(pid int)
	add = func(pid int) {
		out = append(out, pid)
		for _, c := range t.children[pid] {
			if !t.top(t.programs[c]) {
				add(c)
			}
		}
	}
	for _, p := range t.programs {
		if p.PID > 1 && t.orphan(p) && t.mine(p) && !t.isBright(p) && t.panes[p.PID].ID == "" && appName(executable(p)) == "" && inside(executable(p), t.look.SystemPaths) == "" {
			add(p.PID)
		}
	}
	slices.Sort(out)
	return out
}

func (t *tree) rows() []domain.SystemRow {
	var out []domain.SystemRow
	for _, p := range t.programs {
		if t.top(p) {
			out = append(out, t.row(p, belongs{}))
		}
	}
	return out
}

// belongs is what a row and all that it started belong to.
type belongs struct {
	group, text string
	pane        Pane
	quiet       bool // a leftover that does nothing, is old enough, and that nobody can reach
	doubt       string
	kept        bool // the row above is one that a pane at work needs
}

func (t *tree) row(p Program, of belongs) domain.SystemRow {
	exe := executable(p)
	if of.group == "" {
		of = t.owner(p, exe)
	}
	r := domain.SystemRow{
		ID: "pid:" + strconv.Itoa(p.PID), Name: programName(p), Purpose: purpose(p, exe), Group: of.group, Belongs: of.text,
		PaneID: of.pane.ID, TaskID: of.pane.TaskID, PID: p.PID, Started: p.Started,
		CPU: p.CPU / float64(t.cores), Bytes: p.RSS, OwnBytes: p.RSS,
	}
	if app := appName(exe); app != "" && of.group == "app" && t.top(p) {
		r.Name = app
	}
	r.Safety, r.Reason, r.Loses = t.judge(p, exe, of)
	if r.Safety != domain.SystemKeep {
		r.Verbs = []string{domain.SystemStop}
		if at, ok := t.asked[p.PID]; ok && at.Equal(p.Started) {
			r.Verbs = []string{domain.SystemKill, domain.SystemStop}
			r.Reason = "It was asked to stop and still runs. " + r.Reason
		}
	}
	of.kept = r.Safety == domain.SystemKeep
	for _, pid := range t.children[p.PID] {
		child := t.programs[pid]
		if t.top(child) {
			continue
		}
		below := t.row(child, of)
		r.CPU += below.CPU
		r.Bytes += below.Bytes
		r.Children = append(r.Children, below)
	}
	return r
}

func (t *tree) owner(p Program, exe string) belongs {
	if pane, ok := t.panes[p.PID]; ok {
		text := pane.Title
		if pane.Agent != "" {
			text = pane.Agent + " in " + text
		}
		if pane.Task != "" {
			text += ", " + pane.Task
		}
		return belongs{group: "pane", text: text, pane: pane}
	}
	switch app := appName(exe); {
	case t.isBright(p):
		return belongs{group: "bright", text: "Bright"}
	case !t.mine(p) || inside(exe, t.look.SystemPaths) != "" || p.PID <= 1:
		return belongs{group: "system", text: "the system"}
	case app != "":
		return belongs{group: "app", text: app}
	}
	of := belongs{group: "other", text: "you"}
	from := inside(exe, t.look.TempPaths)
	if from == "" {
		from = inside(t.opened[p.PID].Dir, t.look.TempPaths)
	}
	if t.orphan(p) && from != "" {
		of.group, of.text = "leftover", "nobody, left over from "+domain.ShortCwd(from)
		of.doubt = t.doubt(p)
		of.quiet = of.doubt == ""
	}
	return of
}

// doubt is why somebody may still need a leftover, or "".
func (t *tree) doubt(p Program) string {
	if programName(p) == brightName {
		return "It is a copy of Bright that somebody tries out, and it can have panes"
	}
	if age := t.look.Now.Sub(p.Started); age < t.look.LeftoverAge {
		return "It started only " + ago(age) + " ago, so an agent may still use it"
	}
	busy := 0.0
	var walk func(pid int) string
	walk = func(pid int) string {
		busy += t.programs[pid].CPU
		o, known := t.opened[pid]
		if !known {
			return "Bright cannot see what it has open"
		}
		if len(o.Ports) > 0 {
			return "It answers on " + o.Ports[0] + ", so something may use it"
		}
		if t.programs[pid].Terminal {
			return "A terminal is open in it"
		}
		if slices.Contains(t.look.Agents, programName(t.programs[pid])) {
			return "An agent runs in it, and it may wait for you"
		}
		if s, ok := t.services[pid]; ok {
			return "It is the service " + s.Title
		}
		for _, c := range t.children[pid] {
			if why := walk(c); why != "" {
				return why
			}
		}
		return ""
	}
	if why := walk(p.PID); why != "" {
		return why
	}
	if busy >= idleBelow {
		return "Its parent is gone, but it still works on something"
	}
	return ""
}

func (t *tree) judge(p Program, exe string, of belongs) (safety, reason, loses string) {
	keep := func(why string) (string, string, string) { return domain.SystemKeep, why, "" }
	careful := func(why, loses string) (string, string, string) { return domain.SystemCareful, why, loses }
	switch {
	case p.PID == t.look.Daemon:
		return keep("Bright's daemon: every pane runs in it")
	case p.PID <= 1 || !t.mine(p):
		return keep("It runs for the system or for another user")
	case p.PID == t.look.Self || t.isBright(p) && of.group == "bright":
		return keep("It is a window of Bright, or works for one")
	case t.windows[p.PID] && of.group != "pane":
		return keep("A window of Bright runs in it")
	case of.group != "pane" && inside(exe, t.look.SystemPaths) != "":
		return keep("It is a part of the system")
	}
	if s, ok := t.services[p.PID]; ok {
		return careful("It is the service "+s.Title, "The service "+s.Title+" stops.")
	}
	switch of.group {
	case "pane":
		return t.judgePane(p, exe, of)
	case "bright":
		if t.oldPanes {
			return keep("It may be a pane at work: this daemon is too old to tell which program is which pane")
		}
		return careful("Bright's daemon started it", "A job or a check of Bright stops halfway.")
	case "app":
		if t.top(p) {
			return careful("An open app: it may ask to save, or lose what is not saved", "What is not saved in "+of.text+" can be lost.")
		}
		return careful("A part of "+of.text+", which may start it again", "A window or a tab of "+of.text+" can go away.")
	case "leftover":
		if of.quiet {
			return domain.SystemSafe, "Its parent is gone, it does nothing, and it came from a folder for temporary work", ""
		}
		return careful(of.doubt, "What it works on stops halfway.")
	}
	return careful("Bright does not know who needs it", "What it works on stops halfway.")
}

// judgePane keeps the pane and its agent while it is at work. What they started is careful.
func (t *tree) judgePane(p Program, exe string, of belongs) (safety, reason, loses string) {
	_, root := t.panes[p.PID]
	if of.pane.Working {
		agent := strings.ToLower(of.pane.Agent)
		isAgent := agent == "" || strings.Contains(strings.ToLower(exe), agent)
		if root || of.kept && isAgent {
			return domain.SystemKeep, "The pane is at work", ""
		}
		return domain.SystemCareful, "The pane is at work, and may wait for it", "The agent in the pane gets an error, or waits for nothing."
	}
	if root {
		return domain.SystemCareful, "The pane is open, and nothing runs in it now", "The pane ends. Its record and its turns stay."
	}
	return domain.SystemCareful, "It runs in an open pane", "What it does for the pane stops."
}

var versionName = regexp.MustCompile(`^v?\d+(\.\d+)+$`)

// executable is the file that runs. A program can give itself another name, and then its command
// line may still say where it is.
func executable(p Program) string {
	if filepath.IsAbs(p.Command) {
		return p.Command
	}
	if first, _, _ := strings.Cut(p.Args, " "); filepath.IsAbs(first) {
		return first
	}
	return p.Command
}

func programName(p Program) string {
	exe := executable(p)
	if !filepath.IsAbs(exe) {
		exe, _, _ = strings.Cut(exe, " ")
		return strings.TrimPrefix(strings.TrimSuffix(exe, ":"), "-")
	}
	name := filepath.Base(exe)
	if versionName.MatchString(name) { // claude/versions/2.1.3
		if up := filepath.Dir(filepath.Dir(exe)); len(up) > 1 {
			return filepath.Base(up)
		}
	}
	return name
}

// appName is the app that a file is a part of: the outermost bundle on macOS.
func appName(exe string) string {
	i := strings.Index(exe, ".app/")
	if i < 0 {
		return ""
	}
	return filepath.Base(exe[:i])
}

var plainWord = regexp.MustCompile(`^[\w@+][\w@.+-]{0,39}$`)

// purpose never shows more of the command line than one harmless word: the rest can hold secrets.
func purpose(p Program, exe string) string {
	name := programName(p)
	texts := purposes[name]
	if len(texts) == 2 {
		if _, rest, ok := strings.Cut(p.Args, " "); ok {
			word, _, _ := strings.Cut(rest, " ")
			if word = filepath.Base(word); plainWord.MatchString(word) && domain.HideSecrets(word) == word {
				return fmt.Sprintf(texts[1], word)
			}
		}
	}
	if len(texts) > 0 {
		return texts[0]
	}
	if app := appName(exe); app == name {
		return "App"
	} else if app != "" {
		return "Part of " + app
	}
	if filepath.IsAbs(exe) {
		return "Program in " + domain.ShortCwd(filepath.Dir(exe))
	}
	return "Program"
}

// ago is how long something runs, in words.
func ago(d time.Duration) string {
	n, unit := int(d.Minutes()), "minute"
	switch {
	case d < time.Minute:
		return "a moment"
	case d >= 48*time.Hour:
		n, unit = int(d.Hours()/24), "day"
	case d >= time.Hour:
		n, unit = int(d.Hours()), "hour"
	}
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

package sysmon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

var now = time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)

const me = 501

// fakeMachine is a made up computer. Nothing real is stopped or removed.
type fakeMachine struct {
	programs []Program
	opened   map[int]Opened
	dirs     map[int]string
	dirsErr  error
	stubborn bool // programs do not end when they are asked
	signals  []string
	runs     []string
	answers  map[string]string // by command
	links    map[string]string
	onRun    func(command string)
}

func (f *fakeMachine) Programs(context.Context) ([]Program, error) {
	return slices.Clone(f.programs), nil
}
func (f *fakeMachine) Opened(context.Context, []int) (map[int]Opened, error) { return f.opened, nil }
func (f *fakeMachine) Dirs(context.Context) (map[int]string, error)          { return f.dirs, f.dirsErr }
func (f *fakeMachine) Signal(pid int, force bool) error {
	f.signals = append(f.signals, fmt.Sprintf("%d force=%v", pid, force))
	if force || !f.stubborn {
		f.programs = slices.DeleteFunc(f.programs, func(p Program) bool { return p.PID == pid })
	}
	return nil
}
func (f *fakeMachine) Run(_ context.Context, command []string) ([]byte, error) {
	line := strings.Join(command, " ")
	f.runs = append(f.runs, line)
	answer, ok := f.answers[line]
	if !ok {
		return nil, errors.New("fakedf is not installed, or not in the PATH")
	}
	if f.onRun != nil {
		f.onRun(line)
	}
	return []byte(answer), nil
}
func (f *fakeMachine) Size(context.Context, string) (Usage, error) {
	return Usage{Bytes: 5 << 20, Changed: now.Add(-time.Hour)}, nil
}
func (f *fakeMachine) Real(path string) (string, error) {
	for from, to := range f.links {
		if rest, ok := strings.CutPrefix(path, from); ok {
			return to + rest, nil
		}
	}
	return path, nil
}

func program(pid, ppid int, command string, age time.Duration) Program {
	return Program{PID: pid, PPID: ppid, UID: me, Command: command, Args: command, RSS: 100 << 20, Started: now.Add(-age)}
}

func testLook() Look {
	return Look{
		Now: now, Self: 11, Daemon: 20, UID: me, SystemPaths: []string{"/System/Library"}, TempPaths: []string{"/tmp"}, KeepPaths: []string{"/Volumes/yaba"},
		Panes: []Pane{
			{ID: "p1", Title: "Cart", Agent: "claude", Task: "Make the cart", PID: 30, Working: true},
			{ID: "p2", Title: "Notes", Agent: "claude", PID: 40},
			{ID: "p3", Title: "Silent", Agent: "shell", PID: 41},
			{ID: "p4", Title: "Quiet", Agent: "antigravity", PID: 44},
		},
		Services: []Service{{Title: "Shop preview", PID: 52}},
		Agents:   []string{"agent", "claude", "agy"}, Waits: []string{"sh", "zsh", "python", "sleep"},
		Quiet: 10 * time.Minute, LeftoverAge: time.Hour, StopWait: 20 * time.Millisecond,
	}
}

func testPrograms() []Program {
	day := 24 * time.Hour
	root := program(5, 1, "/opt/other/thing", day)
	root.UID = 0
	hot := program(56, 1, "/tmp/a/hot", day)
	hot.CPU = 90
	shell := program(60, 1, "/tmp/a/shell", day)
	shell.Terminal = true
	return []Program{
		program(1, 0, "/sbin/launchd", day), root, program(6, 1, "/System/Library/Fake.framework/faked", day),
		program(10, 1, "/Applications/Term.app/Contents/MacOS/Term", day), program(11, 10, "/Users/x/bin/bright", day),
		program(12, 10, "/Applications/Term.app/Contents/MacOS/Helper", day),
		program(20, 1, "/Users/x/bin/bright", day), program(21, 20, "/usr/bin/git", time.Second),
		program(30, 20, "/bin/zsh", day), program(31, 30, "/opt/claude/versions/2.1.3", day), program(32, 31, "/usr/local/bin/node", time.Minute),
		program(40, 20, "/bin/zsh", day), program(41, 20, "/bin/zsh", day), program(42, 41, "/opt/bin/agy", day), program(43, 41, "/usr/bin/make", day), program(44, 20, "/opt/bin/agy", day),
		program(61, 1, "/tmp/a/script", day), program(62, 61, "/bin/sleep", day),
		program(50, 1, "/tmp/a/idle", day), program(51, 50, "/tmp/a/idle-child", day),
		program(52, 1, "/tmp/a/service", day), program(53, 1, "/tmp/a/young", time.Minute), program(54, 1, "/tmp/a/listens", day),
		program(55, 1, "/tmp/a/unknown", day), hot, program(57, 1, "/tmp/a/bright", day), program(58, 1, "/Users/x/bin/other", day),
		program(59, 1, "/tmp/a/agent", day), shell,
	}
}

func testOpened() map[int]Opened {
	out := map[int]Opened{}
	for _, pid := range []int{50, 51, 52, 53, 54, 56, 57, 58, 59, 60, 61, 62} {
		out[pid] = Opened{Dir: "/Users/x"}
	}
	out[54] = Opened{Dir: "/", Ports: []string{"port 3000"}}
	return out
}

// The safety word of a program comes from facts. When something is not known it is careful.
func TestHowSafeAProgramIs(t *testing.T) {
	m := New(&fakeMachine{programs: testPrograms(), opened: testOpened()}, "")
	rows := m.View(t.Context(), testLook(), Disk{}).Rows
	for pid, want := range map[int]struct{ safety, group, name, reason string }{
		1:  {"keep", "system", "launchd", "for the system"},
		5:  {"keep", "system", "thing", "another user"},
		6:  {"keep", "system", "faked", "part of the system"},
		10: {"keep", "app", "Term", "A window of Bright runs in it"},
		11: {"keep", "bright", "bright", "window of Bright"},
		12: {"careful", "app", "Helper", "start it again"},
		20: {"keep", "bright", "bright", "daemon"},
		21: {"careful", "bright", "git", "daemon started it"},
		30: {"keep", "pane", "zsh", "at work"},
		31: {"keep", "pane", "claude", "at work"},
		32: {"careful", "pane", "node", "at work"},
		40: {"careful", "pane", "zsh", "nothing runs in it"},
		41: {"keep", "pane", "zsh", "at work"},
		42: {"keep", "pane", "agy", "at work"},
		43: {"careful", "pane", "make", "at work"},
		44: {"keep", "pane", "agy", "may be thinking"},
		61: {"careful", "leftover", "script", "sleep runs in it"},
		50: {"safe", "leftover", "idle", "Its parent is gone"},
		51: {"safe", "leftover", "idle-child", "Its parent is gone"},
		52: {"careful", "leftover", "service", "Shop preview"},
		53: {"careful", "leftover", "young", "1 minute ago"},
		54: {"careful", "leftover", "listens", "port 3000"},
		55: {"careful", "leftover", "unknown", "cannot see"},
		56: {"careful", "leftover", "hot", "still works"},
		57: {"careful", "leftover", "bright", "tries out"},
		59: {"careful", "leftover", "agent", "may wait for you"},
		60: {"careful", "leftover", "shell", "terminal"},
		58: {"careful", "other", "other", "does not know"},
	} {
		r, ok := domain.FindSystemRow(rows, func(r domain.SystemRow) bool { return r.PID == pid })
		if !ok || r.Safety != want.safety || r.Group != want.group || r.Name != want.name || !strings.Contains(r.Reason, want.reason) {
			t.Errorf("pid %d: got %s %s %q %q, want %+v", pid, r.Safety, r.Group, r.Name, r.Reason, want)
		}
		if (r.Safety == "keep") == r.Offers(domain.SystemStop) {
			t.Errorf("pid %d is %s and offers %v", pid, r.Safety, r.Verbs)
		}
	}
	idle, _ := domain.FindSystemRow(rows, func(r domain.SystemRow) bool { return r.PID == 50 })
	if idle.Bytes != 200<<20 || idle.OwnBytes != 100<<20 || len(idle.Children) != 1 {
		t.Errorf("the child is not added up below its parent: %+v", idle)
	}

	// A daemon from before this version does not say which program is which pane.
	look := testLook()
	look.Panes[0].PID = 0
	r, _ := domain.FindSystemRow(m.View(t.Context(), look, Disk{}).Rows, func(r domain.SystemRow) bool { return r.PID == 31 })
	if r.Safety != "keep" {
		t.Errorf("a program that may be a pane at work is %s", r.Safety)
	}
}

// Stopping checks right before the signal that it is still the same program and may be stopped,
// and force comes only after asking.
func TestStopAProgram(t *testing.T) {
	ctx, look := t.Context(), testLook()
	f := &fakeMachine{programs: testPrograms(), opened: testOpened(), stubborn: true}
	m := New(f, "")
	ask := domain.SystemAsk{Verb: domain.SystemStop, PID: 50, Started: now.Add(-24 * time.Hour)}
	plan, err := m.Plan(ctx, look, Disk{}, ask)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pid 50 · runs 24 hours · nobody, left over from /tmp", "safe: its parent is gone, it seems to do nothing", "1 program below it"} {
		if !strings.Contains(plan.Head+plan.Text, want) {
			t.Errorf("the question does not say %q:\n%s\n%s", want, plan.Head, plan.Text)
		}
	}

	reused := *f
	reused.programs = testPrograms()
	for i := range reused.programs {
		if reused.programs[i].PID == 50 {
			reused.programs[i].Started = now.Add(-time.Minute)
		}
	}
	other := New(&reused, "")
	if _, err := other.Do(ctx, look, Disk{}, plan); err == nil || !strings.Contains(err.Error(), "another program now") {
		t.Errorf("a pid that was used again is not refused: %v", err)
	}
	for _, pid := range []int{1, 5, 20, 30, 31} {
		keep := domain.SystemPlan{Ask: domain.SystemAsk{Verb: domain.SystemStop, PID: pid}, Row: domain.SystemRow{PID: pid}}
		if _, err := other.Do(ctx, look, Disk{}, keep); err == nil || !strings.Contains(err.Error(), "does not stop") {
			t.Errorf("pid %d is kept, but: %v", pid, err)
		}
	}
	kill := ask
	kill.Verb = domain.SystemKill
	if _, err := m.Plan(ctx, look, Disk{}, kill); err == nil {
		t.Error("force is offered before the program was asked")
	}
	if len(reused.signals)+len(f.signals) > 0 {
		t.Fatalf("a refused program got a signal: %v %v", reused.signals, f.signals)
	}

	done, err := m.Do(ctx, look, Disk{}, plan)
	if err != nil || done.Again == nil || done.Again.Verb != domain.SystemKill {
		t.Fatalf("a program that does not end leads to the second question: %+v, %v", done, err)
	}
	if plan, err = m.Plan(ctx, look, Disk{}, *done.Again); err != nil {
		t.Fatal(err)
	}
	done, err = m.Do(ctx, look, Disk{}, plan)
	if err != nil || done.Failed || done.Freed != 100<<20 || !slices.Equal(f.signals, []string{"50 force=false", "50 force=true"}) {
		t.Errorf("got %+v, %v, signals %v", done, err, f.signals)
	}
}

func fakeSource() domain.SystemSource {
	return domain.ParseSystemSource(domain.Record{ID: "fakedf", Props: map[string]any{
		"title": "fake df", "part": "disk", "enabled": true, "list": []any{"fakedf", "list"}, "one": `["fakedf","show","{id}"]`, "rowsAt": "rows[]",
		"fields": map[string]any{"id": "id", "name": "title", "paths": "found[state=present].path", "bytes": "bytes", "used": "used", "rebuildable": "rebuildable", "advice": "advice", "rebuild": "rebuild", "note": "note", "trims": "keep|days"},
		"free":   []any{"fakedf", "clean", "{id}"}, "plan": []any{"fakedf", "plan", "{id}"}, "planFields": `{"paths":"remove[].path","bytes":"bytes"}`, "trim": []any{"fakedf", "trim", "{id}"},
		"busy": map[string]any{"busy": "compile, link"}, "careIf": "first",
	}})
}

func fakeRow(id, path, more string) string {
	return fmt.Sprintf(`{"id":%q,"title":%q,"bytes":1000000,"used":"2026-05-01T00:00:00Z","found":[{"path":%q,"state":"present"},{"path":"/no","state":"absent"}]%s}`, id, id, path, more)
}

const goes = `,"rebuildable":true,"advice":"delete","rebuild":"the next build"`

// The safety word of a place comes from what its tool says, from where it really is, and from
// what runs. A tool that is missing leaves the rest of the page as it is.
func TestHowSafeAPlaceIs(t *testing.T) {
	rows := strings.Join([]string{
		fakeRow("free", "/c/free", goes),
		fakeRow("busy", "/c/busy", goes),
		fakeRow("first", "/c/first", goes+`,"note":"quit the app first"`),
		fakeRow("advice", "/c/advice", `,"rebuildable":true,"advice":"keep","rebuild":"x"`),
		fakeRow("silent", "/c/silent", ""),
		fakeRow("lost", "/c/lost", `,"rebuildable":false`),
		fakeRow("trims", "/c/trims", `,"rebuildable":false,"days":14`),
		fakeRow("yaba", "/Volumes/yaba/x", goes),
		fakeRow("link", "/c/link/x", goes),
		fakeRow("data", "/data", goes),
		strings.Replace(fakeRow("used", "/c/used", goes), "2026-05-01T00:00:00Z", now.Add(-time.Minute).Format(time.RFC3339), 1),
		fakeRow("-rf", "/c/option", goes),
	}, ",")
	f := &fakeMachine{dirs: map[int]string{}, programs: []Program{program(9, 1, "/usr/local/go/compile", time.Second)}, links: map[string]string{"/c/link": "/Volumes/yaba/l"}, answers: map[string]string{"fakedf list": `{"rows":[` + rows + `]}`}}
	src := fakeSource()
	disk := Disk{Sources: []domain.SystemSource{src}, Data: []string{"/data/bright.db"}}
	file := filepath.Join(t.TempDir(), "sizes.json")
	m := New(f, file)
	m.Measure(t.Context(), disk, now, true)
	// Another Bright reads the sizes from the file.
	view := New(f, file).View(t.Context(), testLook(), disk)
	got := map[string]string{}
	for _, r := range view.Of(domain.PartDisk) {
		got[r.Name] = r.Safety + " " + strings.Join(r.Verbs, ",")
	}
	want := map[string]string{
		"free": "safe free", "busy": "careful free", "first": "careful free", "advice": "careful free", "silent": "careful free", "lost": "keep ",
		"trims": "careful trim", "yaba": "keep ", "link": "keep ", "data": "keep ", "used": "careful free",
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: got %q, want %q", name, got[name], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %d rows, want %d: %v", len(got), len(want), got)
	}

	// What a source does not declare is not known, and must not count as an answer.
	bare := fakeSource()
	bare.ID, bare.Fields = "bare", map[string]string{"id": "id", "bytes": "bytes", "rebuildable": "rebuildable", "advice": "advice"}
	some := New(f, "")
	some.Measure(t.Context(), Disk{Sources: []domain.SystemSource{bare}}, now, true)
	r, _ := domain.FindSystemRow(some.View(t.Context(), testLook(), Disk{Sources: []domain.SystemSource{bare}}).Rows, func(r domain.SystemRow) bool { return r.ID == "bare:free" })
	if r.Safety != domain.SystemCareful || len(r.Verbs) > 0 || r.Purpose+r.Loses != "" {
		t.Errorf("a source without paths and rebuild gives %+v", r)
	}

	f.answers = nil
	m.Measure(t.Context(), disk, now, true)
	view = m.View(t.Context(), testLook(), disk)
	if len(view.Problems) != 1 || !strings.Contains(view.Problems[0], "fake df: fakedf is not installed") {
		t.Errorf("the page does not say what is missing: %v", view.Problems)
	}
	if len(view.Of(domain.PartDisk)) != len(want) || len(view.Of(domain.PartCPU)) == 0 {
		t.Error("the last known sizes and the programs are gone with the tool")
	}
}

// Freeing measures again, refuses when something changed since the question, and says how much
// was really freed. Trimming goes by the dry run of the tool.
func TestFreeAndTrimAPlace(t *testing.T) {
	ctx, look := t.Context(), testLook()
	big, small := fakeRow("free", "/c/free", goes), strings.Replace(fakeRow("free", "/c/free", goes), "1000000", "200000", 1)
	f := &fakeMachine{dirs: map[int]string{}, links: map[string]string{}, answers: map[string]string{
		"fakedf show free": big, "fakedf clean free": "", "fakedf show lost": fakeRow("lost", "/c/lost", `,"rebuildable":false`),
		"fakedf show trims": fakeRow("trims", "/c/trims", `,"rebuildable":false,"days":14`), "fakedf plan trims": `{"remove":[{"path":"/c/trims/old"}],"bytes":5000}`, "fakedf trim trims": "",
	}}
	f.onRun = func(line string) {
		if line == "fakedf clean free" {
			f.answers["fakedf show free"] = small
		}
	}
	disk := Disk{Sources: []domain.SystemSource{fakeSource()}}
	m := New(f, "")
	changes := func() (n int) {
		for _, line := range f.runs {
			if strings.HasPrefix(line, "fakedf clean") || strings.HasPrefix(line, "fakedf trim") {
				n++
			}
		}
		return n
	}
	ask := func(verb, id string) domain.SystemPlan {
		t.Helper()
		plan, err := m.Plan(ctx, look, disk, domain.SystemAsk{Verb: verb, Row: "fakedf:" + id})
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	if _, err := m.Plan(ctx, look, disk, domain.SystemAsk{Verb: domain.SystemFree, Row: "fakedf:lost"}); err == nil {
		t.Error("a place that is kept is offered")
	}
	plan := ask(domain.SystemFree, "free")
	for _, want := range []string{"/c/free", "977K", "It comes back with: the next build", "Runs: fakedf clean free"} {
		if !strings.Contains(plan.Head+plan.Text, want) {
			t.Errorf("the question does not say %q:\n%s", want, plan.Text)
		}
	}
	f.links["/c/free"] = "/somewhere/else"
	if _, err := m.Do(ctx, look, disk, plan); !errors.Is(err, errChanged) {
		t.Errorf("a path that leads somewhere else now is not refused: %v", err)
	}
	delete(f.links, "/c/free")
	f.answers["fakedf show free"] = strings.Replace(big, "/c/free", "/c/other", 1)
	if _, err := m.Do(ctx, look, disk, plan); !errors.Is(err, errChanged) {
		t.Errorf("another path is not refused: %v", err)
	}
	f.answers["fakedf show free"] = big

	trim := ask(domain.SystemTrim, "trims")
	if trim.Bytes != 5000 || !slices.Equal(trim.Paths, []string{"/c/trims/old"}) {
		t.Errorf("the plan is not the dry run: %+v", trim)
	}
	f.answers["fakedf plan trims"] = `{"remove":[{"path":"/c/trims/old"},{"path":"/c/trims/new"}],"bytes":9000}`
	if _, err := m.Do(ctx, look, disk, trim); !errors.Is(err, errChanged) {
		t.Errorf("a longer plan is not refused: %v", err)
	}
	if changes() != 0 {
		t.Fatalf("something was removed without a yes: %v", f.runs)
	}
	done, err := m.Do(ctx, look, disk, plan)
	if err != nil || done.Freed != 800000 || changes() != 1 {
		t.Errorf("got %+v, %v after %v", done, err, f.runs)
	}
}

// The yes was for what the question said. Anything else there now, and nothing happens.
func TestAYesIsForWhatWasShown(t *testing.T) {
	for what, change := range map[string]func(*fakeMachine, *Program){
		"another program": func(_ *fakeMachine, p *Program) { p.Command, p.Args = "/tmp/b/idle", "/tmp/b/idle" },
		"still works":     func(_ *fakeMachine, p *Program) { p.CPU = 95 },
		"port 3000":       func(f *fakeMachine, _ *Program) { f.opened[50] = Opened{Ports: []string{"port 3000"}} },
		"other programs run": func(f *fakeMachine, _ *Program) {
			f.programs = append(f.programs, program(70, 50, "/tmp/a/new", time.Hour))
			f.opened[70] = Opened{}
		},
		"cannot see what it has": func(f *fakeMachine, _ *Program) { f.opened = nil },
	} {
		f := &fakeMachine{programs: testPrograms(), opened: testOpened()}
		m := New(f, "")
		plan, err := m.Plan(t.Context(), testLook(), Disk{}, domain.SystemAsk{Verb: domain.SystemStop, PID: 50})
		if err != nil {
			t.Fatal(err)
		}
		change(f, &f.programs[slices.IndexFunc(f.programs, func(p Program) bool { return p.PID == 50 })])
		if _, err = m.Do(t.Context(), testLook(), Disk{}, plan); !errors.Is(err, errChanged) || !strings.Contains(strings.ToLower(err.Error()), what) || len(f.signals) > 0 {
			t.Errorf("%s: got %v and %v", what, err, f.signals)
		}
	}
}

// A place is in use while something runs from it or works in it, and nobody knows without an answer.
func TestAPlaceInUseIsNotSafe(t *testing.T) {
	ask := domain.SystemAsk{Verb: domain.SystemFree, Row: "fakedf:free"}
	disk := Disk{Sources: []domain.SystemSource{fakeSource()}}
	for want, f := range map[string]*fakeMachine{
		"safe":          {dirs: map[int]string{}},
		"chrome runs":   {dirs: map[int]string{}, programs: []Program{program(90, 31, "/C/free/v1/chrome", time.Hour)}},
		"tool runs":     {dirs: map[int]string{91: "/c/free/x"}, programs: []Program{program(91, 1, "/bin/tool", time.Hour)}},
		"cannot see if": {dirsErr: errors.New("lsof failed")},
	} {
		f.answers = map[string]string{"fakedf show free": fakeRow("free", "/c/free", goes)}
		plan, err := New(f, "").Plan(t.Context(), testLook(), disk, ask)
		if err != nil || !strings.Contains(plan.Row.Safety+" "+plan.Row.Reason, want) || (want == "safe") != (plan.Row.Safety == "safe") {
			t.Errorf("%s: got %s %q %v", want, plan.Row.Safety, plan.Row.Reason, err)
		}
	}
	look := testLook()
	look.KeepProblem = "Nobody knows what to keep"
	f := &fakeMachine{dirs: map[int]string{}, answers: map[string]string{"fakedf show free": fakeRow("free", "/c/free", goes)}}
	if _, err := New(f, "").Plan(t.Context(), look, disk, ask); err == nil || !strings.Contains(err.Error(), "obody knows what to keep") {
		t.Errorf("a place is offered without knowing what to keep: %v", err)
	}
	if kept, err := KeptFolders("/x, ,/y"); err == nil || !slices.Contains(kept, AlwaysKept) {
		t.Errorf("a gap in the setting gives %v %v", kept, err)
	}
}

// linked is a made up computer with the real links of this one.
type linked struct{ *fakeMachine }

func (linked) Real(path string) (string, error) { return Host{}.Real(path) }

// A program can name a folder by another way than the tool does. /tmp is such a way on macOS.
func TestAPlaceInUseByAnotherName(t *testing.T) {
	real, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := errors.Join(os.Mkdir(filepath.Join(real, "x"), 0o755), os.Symlink(real, link)); err != nil {
		t.Fatal(err)
	}
	disk := Disk{Sources: []domain.SystemSource{fakeSource()}}
	for _, place := range []string{real + "/x", link + "/x"} {
		for _, args := range []string{link + "/x/server", real + "/x/server", "/bin/node " + link + "/x/gone/server.js", "/bin/node " + link + "/../" + filepath.Base(real) + "/none/../x/a.js", "/bin/node --dir=../x/a", "/bin/node /else/a.js"} {
			exe, _, _ := strings.Cut(args, " ")
			p := program(90, 1, exe, 24*time.Hour)
			p.Args = args
			f := &fakeMachine{dirs: map[int]string{90: link + "/y"}, programs: []Program{p}, answers: map[string]string{"fakedf show a": fakeRow("a", place, goes)}}
			plan, err := New(linked{f}, "").Plan(t.Context(), testLook(), disk, domain.SystemAsk{Verb: domain.SystemFree, Row: "fakedf:a"})
			if used := !strings.Contains(args, "/else"); err != nil || used != strings.Contains(plan.Row.Reason, "In use now") {
				t.Errorf("%s used by %q: %s %q %v", place, args, plan.Row.Safety, plan.Row.Reason, err)
			}
		}
	}
}

// Measuring takes a while. What starts to use the place meanwhile, after the yes, saves it.
func TestAPlaceTakenAfterTheYesStays(t *testing.T) {
	f := &fakeMachine{dirs: map[int]string{}, answers: map[string]string{"fakedf show free": fakeRow("free", "/c/free", goes), "fakedf clean free": ""}}
	m, disk := New(f, ""), Disk{Sources: []domain.SystemSource{fakeSource()}}
	plan, err := m.Plan(t.Context(), testLook(), disk, domain.SystemAsk{Verb: domain.SystemFree, Row: "fakedf:free"})
	if err != nil {
		t.Fatal(err)
	}
	f.onRun = func(string) { f.programs = []Program{program(91, 1, "/c/free/build", time.Second)} }
	if _, err = m.Do(t.Context(), testLook(), disk, plan); !errors.Is(err, errChanged) || !strings.Contains(err.Error(), "build runs from it") || slices.Contains(f.runs, "fakedf clean free") {
		t.Errorf("got %v after %v", err, f.runs)
	}
}

// lsof ends with 1 for "nothing found" and for a failure. Only the first means no sockets.
func TestLsofThatFailsIsNotNoSockets(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "0")
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for script, want := range map[string]string{
		"exit 1": "[]", "echo broken >&2; exit 1": "unknown", "exit 2": "unknown",
		"printf 'p50\\nn*:3000\\nn127.0.0.1:5->1.2.3.4:443\\n'": "[port 3000 a network connection port 3000 a network connection]",
	} {
		text := "#!/bin/sh\ncase \"$*\" in *'-d cwd'*) printf 'p50\\nn/tmp/a\\n';; *) " + script + ";; esac\n"
		if err := os.WriteFile(filepath.Join(dir, "lsof"), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
		got := "unknown"
		if o, err := (Host{}).Opened(t.Context(), []int{50}); err == nil {
			got = fmt.Sprint(o[50].Ports)
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", script, got, want)
		}
	}
}

// The real computer: ps is understood, and a program that this test started ends when it is asked.
func TestStopARealProgram(t *testing.T) {
	if os.Getenv("SYSMON_HELPER") == "1" {
		signal.Ignore(syscall.SIGTERM)
		fmt.Println("ready")
		time.Sleep(time.Minute)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestStopARealProgram")
	cmd.Env = append(os.Environ(), "SYSMON_HELPER=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	defer func() { _ = cmd.Process.Kill(); <-ended }()
	_, _ = out.Read(make([]byte, 16))
	go func() { _ = cmd.Wait(); close(ended) }()

	look := Look{Now: time.Now(), Self: os.Getpid(), UID: os.Getuid(), StopWait: 300 * time.Millisecond}
	m := New(Host{}, "")
	plan, err := m.Plan(t.Context(), look, Disk{}, domain.SystemAsk{Verb: domain.SystemStop, PID: cmd.Process.Pid})
	if err != nil {
		t.Skipf("this computer does not list programs: %v", err)
	}
	if plan.Row.Started.IsZero() || time.Since(plan.Row.Started) > time.Minute || plan.Bytes == 0 {
		t.Errorf("ps is not understood: %+v", plan.Row)
	}
	done, err := m.Do(t.Context(), look, Disk{}, plan)
	if err != nil || done.Again == nil {
		t.Fatalf("it ignores TERM, so force is the next question: %+v, %v", done, err)
	}
	if plan, err = m.Plan(t.Context(), look, Disk{}, *done.Again); err != nil {
		t.Fatal(err)
	}
	if done, err = m.Do(t.Context(), look, Disk{}, plan); err != nil || done.Failed || done.Freed == 0 {
		t.Errorf("got %+v, %v", done, err)
	}
}

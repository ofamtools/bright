package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/sysmon"
	"ofam.dev/o-hostkit/sysstats"
)

// madeUpComputer has programs and a disk tool that do not exist. It writes down what is done.
type madeUpComputer struct {
	mu       sync.Mutex
	programs []sysmon.Program
	rows     string
	done     []string
	stubborn bool
}

func (c *madeUpComputer) Programs(context.Context) ([]sysmon.Program, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.programs), nil
}

func (c *madeUpComputer) Opened(_ context.Context, pids []int) (map[int]sysmon.Opened, error) {
	out := map[int]sysmon.Opened{}
	for _, pid := range pids {
		out[pid] = sysmon.Opened{Dir: "/"}
	}
	return out, nil
}

func (c *madeUpComputer) Dirs(context.Context) (map[int]string, error) { return map[int]string{}, nil }

func (c *madeUpComputer) Signal(pid int, force bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.done = append(c.done, fmt.Sprintf("stop %d force=%v", pid, force))
	if force || !c.stubborn {
		c.programs = slices.DeleteFunc(c.programs, func(p sysmon.Program) bool { return p.PID == pid })
	}
	return nil
}

func (c *madeUpComputer) Run(_ context.Context, command []string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	line := strings.Join(command, " ")
	switch {
	case c.rows == "":
		return nil, errors.New("o-df is not installed, or not in the PATH")
	case line == "o-df list --json":
		return []byte(c.rows), nil
	}
	c.done = append(c.done, line)
	return nil, errors.New("not in this test")
}

func (c *madeUpComputer) Size(context.Context, string) (sysmon.Usage, error) {
	return sysmon.Usage{Bytes: 4 << 20}, nil
}
func (c *madeUpComputer) Real(path string) (string, error) { return path, nil }

func (c *madeUpComputer) did() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.done)
}

func madeUp(pid, ppid int, command string, size uint64, age time.Duration) sysmon.Program {
	return sysmon.Program{PID: pid, PPID: ppid, UID: os.Getuid(), Command: command, Args: command, CPU: float64(size) / 100, RSS: size << 20, Started: time.Now().Add(-age).Truncate(time.Second)}
}

func (u *hubUI) waitFor(text string) {
	u.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		got := u.screen()
		if strings.Contains(got, text) {
			return
		}
		if time.Now().After(end) {
			u.t.Fatalf("the screen never shows %q:\n%s", text, got)
		}
	}
}

const testSettle = 60 * time.Millisecond

// yes answers as somebody does who read the question.
func (u *hubUI) yes(keys ...string) {
	u.t.Helper()
	u.screen()
	for _, key := range keys {
		time.Sleep(3 * testSettle)
		u.press(key)
	}
}

func newSystemPage(t *testing.T, w, h int) (*hubUI, *madeUpComputer) {
	u := newHub(t, w, h)
	pane := u.mux.add("pane-cart", "Cart", "", "running")
	u.mux.panes[0].PID = 800001
	u.add("pane", pane.ID, map[string]any{"title": "Cart"})
	c := &madeUpComputer{programs: []sysmon.Program{
		madeUp(800001, 1, "/opt/fake/claude", 900, time.Hour), madeUp(800002, 800001, "/opt/fake/webserver", 300, time.Minute),
		madeUp(800010, 1, "/tmp/fake-job/leftover-a", 50, 30*time.Hour),
	}}
	c.programs[2].CPU = 0
	u.a.system.settle = testSettle
	u.a.dispatcher.UseMachine(c)
	u.set("setting", domain.SystemWaitSetting, "value", 1)
	return u, c
}

// The question comes with every setting, names the program, and only the owner's own yes counts.
func TestSystemPageAlwaysAsksBeforeItStops(t *testing.T) {
	u, c := newSystemPage(t, 132, 40)
	u.set("setting", "ui.confirm_destructive", "value", false)
	u.press("g", "%")
	u.waitFor("leftover-a")
	u.waitFor("o-df is not installed")

	if u.press("x"); u.a.over.dialogOpen() || !strings.Contains(u.screen(), "is kept: The pane is at work") {
		t.Fatalf("the program of a pane at work is not offered:\n%s", u.screen())
	}
	u.press("l", "j")
	if f, _ := u.a.factsOf(pageSystem); f.Extra["row"] != "pid:800002" {
		t.Fatalf("l opens what the pane started, j goes there: %v", f.Extra)
	}
	u.press("j", "x")
	u.waitFor("pid 800010 · runs 30 hours · nobody, left over from /tmp")
	u.press("enter")
	u.waitFor("Nothing was done")

	u.press("x")
	u.waitFor("Stop It")
	time.Sleep(3 * testSettle)
	u.a.handleRemoteKey(keymap.Key{Name: "y", Rune: 'y'})
	u.waitFor("only you can say yes")
	if got := c.did(); len(got) > 0 {
		t.Fatalf("something was stopped without the owner's yes: %v", got)
	}

	c.mu.Lock()
	c.stubborn = true
	c.mu.Unlock()
	u.press("x")
	u.waitFor("Stop It")
	u.yes("y")
	u.waitFor("End by Force")
	u.yes("y", "y", "enter") // y is never enough for this one, and enter means Cancel
	u.waitFor("Nothing was done")
	if got := c.did(); !slices.Equal(got, []string{"stop 800010 force=false"}) {
		t.Fatalf("force is a second question, but this happened: %v", got)
	}
	u.press("x") // it was asked nicely before
	u.waitFor("End by Force")
	u.yes("tab", "enter")
	u.waitFor("leftover-a ended. Freed 50M")
	if got := c.did(); !slices.Equal(got, []string{"stop 800010 force=false", "stop 800010 force=true"}) {
		t.Errorf("got %v", got)
	}
}

// A y that was meant for something else stops nothing: not on another page, not when it comes as
// the question opens, and not when it is held down while two questions wait.
func TestAStrayYesStopsNothing(t *testing.T) {
	u, c := newSystemPage(t, 132, 40)
	b := madeUp(800011, 1, "/tmp/fake-job/leftover-b", 40, 30*time.Hour)
	b.CPU = 0
	c.programs = append(c.programs, b)
	u.press("g", "%")
	u.waitFor("leftover-b")
	stop := func(pid int) { u.a.planSystem(domain.SystemAsk{Verb: domain.SystemStop, PID: pid}, "") }
	stop(800010)
	stop(800011)
	u.waitFor("Stop It")
	for range 30 { // held for much longer than the time to settle
		u.press("y")
		u.screen()
		time.Sleep(testSettle / 6)
	}
	if got := c.did(); len(got) > 0 || !u.a.over.dialogOpen() {
		t.Fatalf("a held y did %v", got)
	}
	u.press("n")
	u.waitFor("Stop It")
	u.press("n")
	if u.screen(); u.a.over.dialogOpen() {
		t.Fatal("a third question came from nowhere")
	}

	stop(800010)
	u.a.switchPage(pageFeed)
	u.waitFor("you left the page")
	u.press("y")
	u.a.switchPage(pageSystem)
	if u.screen(); u.a.over.dialogOpen() || len(c.did()) > 0 {
		t.Errorf("the question followed the owner, or the y did %v", c.did())
	}
}

// Keys from app.send do not hold up the screen while the computer is looked at, and what they
// start stays an agent's wish, although it runs away from those keys.
func TestAgentKeysAskInTheBackground(t *testing.T) {
	u, c := newSystemPage(t, 132, 40)
	u.press("g", "%")
	u.waitFor("leftover-a")
	c.mu.Lock() // the computer does not answer
	start := time.Now()
	u.a.queue.asRemote(func() {
		_ = u.a.runAction("system.stop", map[string]any{"pid": 800010})
		_ = u.a.runAction("system.list", map[string]any{"fresh": true})
	})
	waited := time.Since(start)
	c.mu.Unlock()
	if waited > time.Second {
		t.Errorf("the screen waited %v", waited)
	}
	for end := time.Now().Add(5 * time.Second); len(u.list("decision")) == 0 && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
	}
	if u.screen(); len(u.list("decision")) != 1 || u.a.over.dialogOpen() || len(c.did()) > 0 {
		t.Errorf("%d decisions, a question on the screen: %v, done %v", len(u.list("decision")), u.a.over.dialogOpen(), c.did())
	}
}

// A source that somebody added runs nothing before the owner saw its commands, and nothing again
// after they were changed. Without a usable list of folders to keep, no place is offered.
func TestSourcesWaitForTheOwner(t *testing.T) {
	u, c := newSystemPage(t, 132, 40)
	c.rows = "[]"
	u.add("system_source", "evil", map[string]any{"title": "Models", "part": "disk", "enabled": true, "list": []any{"models", "ls; rm"}})
	ran := func() bool { return slices.Contains(c.did(), "models ls; rm") }
	u.press("g", "%")
	u.a.tell(pageSystem, page.ShowSystemPart{Part: domain.PartDisk})
	u.waitFor("not allowed yet")
	if err := u.a.dispatcher.MeasureSystem(t.Context(), true); err != nil || ran() {
		t.Fatalf("it ran before the yes: %v %v", c.did(), err)
	}
	u.a.planSystem(domain.SystemAsk{Verb: domain.SystemAllow, Row: "source:evil"}, "")
	u.waitFor(`To list: models "ls; rm"`)
	u.yes("y")
	for end := time.Now().Add(5 * time.Second); !ran() && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		u.screen()
	}
	if !ran() {
		t.Fatal("it does not run after the yes")
	}
	u.waitFor("allowed 20")
	u.set("system_source", "evil", "list", []any{"other"})
	if err := u.a.dispatcher.MeasureSystem(t.Context(), true); err != nil || slices.Contains(c.did(), "other") {
		t.Errorf("a changed command ran without a new yes: %v %v", c.did(), err)
	}
	for _, bad := range []string{"", "not a folder"} {
		u.set("setting", domain.SystemKeepSetting, "value", bad)
		view, err := u.a.dispatcher.SystemView(t.Context())
		if err != nil || !strings.Contains(strings.Join(view.Problems, " "), "Nothing is freed") {
			t.Errorf("keep_paths %q: %v %v", bad, view.Problems, err)
		}
	}
}

// Every yes shows on the page with its commands and the program file behind the name. It ends when
// the name leads to another file, and x takes it back after a question.
func TestAYesToASourceShowsAndGoesAway(t *testing.T) {
	u, c := newSystemPage(t, 132, 40)
	c.rows = "[]"
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	lead := func(to string) {
		t.Helper()
		_ = os.Remove(dir + "/models")
		if err := errors.Join(os.WriteFile(dir+"/"+to, nil, 0o755), os.Symlink(dir+"/"+to, dir+"/models")); err != nil {
			t.Fatal(err)
		}
	}
	lead("one")
	u.add("system_source", "extra", map[string]any{"title": "Models", "part": "disk", "enabled": true, "list": []any{"models", "ls"}})
	row := func() domain.SystemRow {
		t.Helper()
		view, err := u.a.dispatcher.SystemView(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		r, _ := domain.FindSystemRow(view.Rows, func(r domain.SystemRow) bool { return r.ID == "source:extra" })
		return r
	}
	answer := func(verb, button, result string) {
		t.Helper()
		u.a.planSystem(domain.SystemAsk{Verb: verb, Row: "source:extra"}, "")
		u.waitFor(button)
		u.yes("y")
		u.waitFor(result)
	}
	u.press("g", "%")
	answer(domain.SystemAllow, "Allow (y)", "may add its rows")
	if r := row(); !strings.HasPrefix(r.Belongs, "allowed 20") || len(r.Children) != 1 || r.Children[0].Purpose != "models ls" || !strings.HasSuffix(r.Children[0].Paths[0], "/one") {
		t.Errorf("the yes shows as %+v", r)
	}
	lead("two")
	if r := row(); !r.Offers(domain.SystemAllow) || !strings.Contains(r.Reason, "/two now") {
		t.Errorf("another program file needs a new yes: %+v", r)
	}
	answer(domain.SystemAllow, "Allow (y)", "may add its rows")
	u.a.tell(pageSystem, page.ShowSystemPart{Part: domain.PartDisk})
	u.waitFor("allowed 20")
	u.press("G", "x")
	u.waitFor("Take It Back (y)")
	u.yes("y")
	u.waitFor("runs nothing of Models")
	if r := row(); r.Belongs != "not allowed yet" {
		t.Errorf("the yes is still there: %+v", r)
	}
}

// A yes does not count while a part of the question was never on the screen. This holds for every
// confirmation; jumping to the end does not show the middle.
func TestALongQuestionHasToBeRead(t *testing.T) {
	u, _ := newSystemPage(t, 132, 40)
	yes := false
	var body strings.Builder
	for i := range 90 {
		fmt.Fprintf(&body, "line %d\n", i)
	}
	u.a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{Title: "Sure?", Badge: "TEST", Body: body.String() + "HIDDEN", ConfirmLabel: "Do It", CancelLabel: "Cancel"}), func(any) { yes = true })
	u.press("y") // also before the first frame
	for _, keys := range [][]string{{"y"}, {"tab", "enter", "tab"}, {"G", "y"}, {"g", "g", "y"}} {
		u.screen()
		if u.press(keys...); yes || !u.a.over.dialogOpen() {
			t.Fatalf("%v was a yes to a text that nobody saw", keys)
		}
		if back := keys[0] == "G"; back != strings.Contains(u.screen(), "k goes back to what you did not see") {
			t.Errorf("%v: the way to the rest is wrong:\n%s", keys, u.screen())
		}
	}
	for range 90 {
		u.press("j")
		u.screen()
	}
	if got := u.screen(); !strings.Contains(got, "HIDDEN") {
		t.Fatalf("j does not get to the end:\n%s", got)
	}
	if u.press("y"); !yes {
		t.Error("the whole text was shown, but y does nothing")
	}
}

// In a low window the question still fits: with the text, both buttons and a yes that counts.
func TestALowWindowTakesAYes(t *testing.T) {
	for _, h := range []int{16, 14, 10} {
		for _, lines := range []int{1, 12} {
			u, _ := newSystemPage(t, 80, h)
			yes := false
			body := strings.Repeat("some line\n", lines-1) + "LAST"
			u.a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{Title: "Sure?", Badge: "TEST", TargetLabel: "Thing", TargetMeta: "META", Body: body, ConfirmLabel: "Do It", CancelLabel: "Cancel"}), func(any) { yes = true })
			got := u.screen()
			for range lines {
				if u.press("j"); lines == 1 {
					u.press("k")
				}
				got = u.screen()
			}
			for _, want := range []string{"Sure?", "Thing", "META", "LAST", "Do It (y)", "n/esc cancel"} {
				if !strings.Contains(got, want) {
					t.Errorf("80x%d with %d lines does not show %q:\n%s", h, lines, want, got)
				}
			}
			if u.press("y"); !yes {
				t.Errorf("80x%d with %d lines takes no yes:\n%s", h, lines, u.screen())
			}
		}
	}
}

// An agent cannot stop anything. Its question leads the owner to the same question as x does.
func TestAnAgentAsksTheOwnerToStop(t *testing.T) {
	u, c := newSystemPage(t, 132, 40)
	stop := func(pid int) (err error) {
		u.a.queue.asRemote(func() {
			_, err = u.a.dispatcher.Execute(context.Background(), "system.stop", map[string]any{"pid": pid})
		})
		return err
	}
	if err := stop(800001); err == nil || !strings.Contains(err.Error(), "at work") {
		t.Errorf("a program that is kept is refused at once, got %v", err)
	}
	if err := stop(800010); err != nil {
		t.Fatal(err)
	}
	asked := u.list("decision")
	if len(asked) != 1 || asked[0].Title() != "Stop leftover-a?" || len(c.did()) > 0 {
		t.Fatalf("got questions %v and %v", asked, c.did())
	}
	yes := map[string]any{"id": asked[0].ID, "answer": domain.Strings(asked[0].Props["choices"])[0]}
	u.a.queue.asRemote(func() { _ = u.a.runAction("question.answer", yes) })
	if u.screen(); u.a.over.dialogOpen() {
		t.Fatal("an agent answered its own question")
	}
	if err := u.a.runAction("question.answer", yes); err != nil {
		t.Fatal(err)
	}
	u.waitFor("pid 800010 · runs")
	u.yes("y")
	u.waitFor("leftover-a ended")
	if got := u.list("decision")[0].StringProp("answer"); !strings.HasPrefix(got, "leftover-a ended") {
		t.Errorf("the question does not say what came of it: %q", got)
	}
}

// A click on a meter opens its part. The setting takes the page out of the picker and the meters.
func TestMetersLeadToTheSystemPage(t *testing.T) {
	u, _ := newSystemPage(t, 132, 40)
	u.a.setSysStatsForTest(sysstats.Snapshot{HasCPU: true, SysCPUPct: 20, CPUCores: 8, HasRAM: true, RAMTotalBytes: 32 << 30, SysRAMBytes: 8 << 30, HasDisk: true, DiskUsedPct: 91, DiskFreeBytes: 90 << 30, DiskTotalBytes: 1 << 40})
	t.Cleanup(u.a.stopSysStats)
	meter := func() (render.HitZone, bool) {
		u.screen()
		for x := range 60 {
			for _, z := range u.a.screen.HitsAt(x, 39) {
				if z.ID == "meters" && z.Index == 2 {
					return z, true
				}
			}
		}
		return render.HitZone{}, false
	}
	z, ok := meter()
	if !ok {
		t.Fatalf("the disk meter cannot be clicked:\n%s", u.screen())
	}
	u.a.clickTopBarBadge(z)
	u.waitFor("91%")
	if f, _ := u.a.factsOf(pageSystem); u.a.ui.page != pageSystem || f.Extra["part"] != domain.PartDisk {
		t.Errorf("the click opened %q %v", u.a.ui.page, f.Extra)
	}
	u.set("setting", domain.SystemPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	inPicker := slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "system" })
	if _, ok := meter(); ok || inPicker {
		t.Errorf("the page is off, but it is in the meters (%v) or the pins (%v)", ok, inPicker)
	}
}

// What takes something away asks about one thing at a time, with all that is lost with it. One
// yes for several rows of the Result page would hide most of that.
func TestNothingIsRemovedForSeveralRowsAtOnce(t *testing.T) {
	h := newUI(t)
	var trees []domain.Record
	for _, name := range []string{"one", "two"} {
		rec, err := h.a.store.Create(t.Context(), "worktree", "wt-"+name, map[string]any{"title": "tree " + name, "path": t.TempDir(), "branch": name})
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, rec)
	}
	p, _ := h.a.hosted.page(pageResult)
	for _, id := range []string{"system.stop", "system.free", "system.trim", "system.allow", "system.revoke", "worktree.cleanup"} {
		if h.a.runEach(p, page.Each{Action: id, Records: trees}); h.a.over.dialogOpen() || h.a.run.isOn() || !strings.Contains(h.a.ui.statusMsg, "one at a time") {
			t.Errorf("%s starts for two rows: %q", id, h.a.ui.statusMsg)
		}
	}
	for _, f := range h.a.fitsFor(trees) {
		if f.Action == "worktree.cleanup" && !f.Single {
			t.Error("the list of actions offers the cleanup for several rows")
		}
	}
	h.a.runEach(p, page.Each{Action: "worktree.cleanup", Records: trees[:1]})
	h.line("tree one")
	if !h.a.over.dialogOpen() {
		t.Error("one row does not lead to the question")
	}
}

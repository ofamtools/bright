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

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page/picker"
	"bright/internal/render"
	"bright/internal/sysmon"
	"bright/internal/sysstats"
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

	if u.press("x"); u.a.dialogOpen() || !strings.Contains(u.screen(), "is kept: The pane is at work") {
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
	u.press("y")
	u.waitFor("End by Force")
	if got := c.did(); !slices.Equal(got, []string{"stop 800010 force=false"}) {
		t.Fatalf("force is a second question, but this happened: %v", got)
	}
	u.press("y")
	u.waitFor("leftover-a ended. Freed 50M")
	if got := c.did(); !slices.Equal(got, []string{"stop 800010 force=false", "stop 800010 force=true"}) {
		t.Errorf("got %v", got)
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
	if u.screen(); u.a.dialogOpen() {
		t.Fatal("an agent answered its own question")
	}
	if err := u.a.runAction("question.answer", yes); err != nil {
		t.Fatal(err)
	}
	u.waitFor("pid 800010 · runs")
	u.press("y")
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
	inPicker := slices.ContainsFunc(u.a.pagePinItems(), func(it picker.Item) bool { return it.ID == "system" })
	if _, ok := meter(); ok || inPicker {
		t.Errorf("the page is off, but it is in the meters (%v) or the pins (%v)", ok, inPicker)
	}
}

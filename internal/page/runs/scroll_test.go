package runs

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/releasebook"
)

func failedRun(d *store, output string) {
	d.run("broken", "failed", time.Minute, "Failed at Test: exit status 1", page.StepResult{ID: "test", Name: "Test", Kind: "shell", Status: "failed", Output: output})
}

func TestTheOutputScrollsByItsFirstLine(t *testing.T) {
	d := newStore()
	var said []string
	for i := range 100 {
		said = append(said, fmt.Sprintf("line-%03d", i))
	}
	failedRun(d, strings.Join(said, "\n"))
	for _, h := range []int{12, 23, 24, 40} {
		p, do := newPage(t, d)
		do(page.Settle{W: 140, H: h})
		do(page.Show{Record: d.recs["run"][0]})
		do(page.Command{Name: "activate"})
		do(page.Command{Name: "output"})
		if p.view != viewOutput {
			t.Fatalf("the view is %q", p.view)
		}
		rows := p.outputRows()
		sees := func(when string, first int) {
			t.Helper()
			got := screenAt(p, d, 140, h)
			if n := strings.Count(got, "line-"); n != rows {
				t.Errorf("height %d, %s: %d lines in sight, want %d", h, when, n, rows)
			}
			for _, i := range []int{first, first + rows - 1} {
				if !strings.Contains(got, said[i]) {
					t.Errorf("height %d, %s: no %s in:\n%s", h, when, said[i], got)
				}
			}
		}
		sees("at first", 0)
		do(page.Select{Index: 1})
		sees("after j", 1)
		do(page.Select{Index: p.Facts(d).Cursor.Size - 1})
		sees("after G", 100-rows)
		do(page.Wheel{Delta: -1})
		sees("after the wheel", 100-rows-3)
		do(page.Settle{W: 140, H: h + 6})
		do(page.Settle{W: 140, H: h})
		do(page.Select{Index: 0})
		sees("after gg", 0)
	}
}

func TestOutputScrollsPastEndUpToScrolloff(t *testing.T) {
	d := newStore()
	var said []string
	for i := range 100 {
		said = append(said, fmt.Sprintf("line-%03d", i))
	}
	failedRun(d, strings.Join(said, "\n"))

	p, do := newPage(t, d)
	do(page.Settle{W: 140, H: 24, Scrolloff: 3})
	do(page.Show{Record: d.recs["run"][0]})
	do(page.Command{Name: "activate"})
	do(page.Command{Name: "output"})

	// Wheel down past the last screen stops at last - scrolloff (99 - 3 = 96).
	do(page.Wheel{Delta: 50})
	if got := p.out.first(); got != 96 {
		t.Fatalf("wheel past end with scrolloff=3: top=%d, want 96", got)
	}
	got := screenAt(p, d, 140, 24)
	if !strings.Contains(got, "line-096") || !strings.Contains(got, "line-099") || strings.Contains(got, "line-095") {
		t.Fatalf("expected lines 096..099 visible at maxTop, got:\n%s", got)
	}

	// With scrolloff=0, wheel down stops at 99 (last line still visible at top row).
	do(page.Settle{W: 140, H: 24, Scrolloff: 0})
	do(page.Wheel{Delta: 10})
	if got := p.out.first(); got != 99 {
		t.Fatalf("wheel past end with scrolloff=0: top=%d, want 99", got)
	}

	// Opting out via ui.scroll_past_end=false clamps back to 100 - rows.
	d.off = domain.ScrollPastEndSetting
	do(page.Settle{W: 140, H: 24, Scrolloff: 3})
	if want := 100 - p.outputRows(); p.out.first() != want {
		t.Fatalf("scroll_past_end=false: top=%d, want %d", p.out.first(), want)
	}
}

func TestWhatWasClosedStaysClosedAfterAnUpdate(t *testing.T) {
	d := newStore()
	failedRun(d, "no")
	p, _ := newPage(t, d)
	reload := func() {
		raw, err := json.Marshal(p.Keep(d))
		if err != nil {
			t.Fatal(err)
		}
		p, _ = newPage(t, d)
		p.Resume(raw, d)
	}
	p.open[string(earlier)] = true
	reload()
	if !p.open[string(earlier)] {
		t.Fatal("what was open is closed")
	}
	p.open[string(earlier)] = false
	reload()
	if p.open[string(earlier)] {
		t.Error("what was closed is open again")
	}
}

func TestTheChoicesOfAPipelineFitAfterAResize(t *testing.T) {
	d := newStore()
	p, do := newPage(t, d)
	do(page.Command{Name: "activate"})
	for _, size := range [][2]int{{140, 40}, {60, 40}, {140, 23}, {60, 24}} {
		w, h := size[0], size[1]
		do(page.Settle{W: w, H: h})
		fresh, doFresh := newPage(t, d)
		doFresh(page.Settle{W: w, H: h})
		doFresh(page.Command{Name: "activate"})
		if gotW, gotH := p.changeHost.Size(); gotW != w || gotH != h {
			t.Errorf("the page is %dx%d, want %dx%d", gotW, gotH, w, h)
		}
		got := screenAt(p, d, w, h)
		if want := screenAt(fresh, d, w, h); got != want {
			t.Errorf("%dx%d after a resize:\n%s\nwant:\n%s", w, h, got, want)
		}
		if !strings.Contains(got, "the folder itself") || !strings.Contains(got, "Starts") {
			t.Errorf("%dx%d: a choice is cut off:\n%s", w, h, got)
		}
	}
}

func TestTheMarkedChoiceStaysInSight(t *testing.T) {
	d := newStore()
	failedRun(d, goTests)
	p, do := newPage(t, d)
	do(page.Settle{W: 80, H: 16})
	do(page.Show{Record: d.recs["run"][0]})
	do(page.Command{Name: "activate"})
	r, _ := p.onRun()
	first := screenAt(p, d, 80, 16)
	for i, ch := range r.choices() {
		do(page.Select{Index: i})
		if got := screenAt(p, d, 80, 16); !strings.Contains(got, ch.label()) {
			t.Errorf("no %q in:\n%s", ch.label(), got)
		}
	}
	do(page.Select{Index: 0})
	if got := screenAt(p, d, 80, 16); got != first {
		t.Errorf("back at the first choice:\n%s\nwant:\n%s", got, first)
	}
}

func TestExpandedRunStepsAreIndividuallyFocusable(t *testing.T) {
	d := newStore()
	d.add("release", "r1", time.Hour, map[string]any{
		"version": "v1.2.0", "tag": "v1.2.0", "summary": "Night comes",
		"state": "out", "tries": 1, "repoId": "bright", "madeBy": "queue",
		"releasedAt": now.Add(-time.Hour).Format(time.RFC3339),
	})
	d.run("try1", "failed", time.Hour, "Failed at Test: exit status 1",
		page.StepResult{ID: "build", Name: "1. Build it", Kind: "agent", Status: "passed"},
		page.StepResult{ID: "test", Name: "Test", Kind: "shell", Status: "failed", Output: goTests},
	)
	d.recs["run"][0].Props["releaseId"] = "r1"

	p, do := newPage(t, d)
	do(page.Show{Record: d.recs["release"][0]})
	// Expand the release bundle to reveal "1st try".
	do(page.Command{Name: "space"})
	rows := p.data.rows()
	tryIdx := -1
	for i, row := range rows {
		if r, ok := row.ofRun(); ok && r.id() == "try1" {
			tryIdx = i
			break
		}
	}
	if tryIdx < 0 {
		t.Fatalf("expected try1 row after expanding release bundle")
	}

	// Focus "1st try" and expand its steps.
	do(page.Select{Index: tryIdx})
	do(page.Command{Name: "space"})
	rows = p.data.rows()
	if tryIdx+2 >= len(rows) {
		t.Fatalf("expected 2 step rows under try1, got %d total rows", len(rows))
	}
	if idx, ok := rows[tryIdx+1].ofStep(); !ok || idx != 0 {
		t.Fatalf("row %d: got step (%d, %v), want (0, true)", tryIdx+1, idx, ok)
	}
	if idx, ok := rows[tryIdx+2].ofStep(); !ok || idx != 1 {
		t.Fatalf("row %d: got step (%d, %v), want (1, true)", tryIdx+2, idx, ok)
	}

	// Focus the second step ("Test") and press enter: should open run detail focused on step 1.
	do(page.Select{Index: tryIdx + 2})
	do(page.Command{Name: "activate"})
	if p.view != viewRun {
		t.Fatalf("enter on step row: view = %q, want %q", p.view, viewRun)
	}
	r, ok := p.onRun()
	if !ok || p.partIdx(r) != 1 {
		t.Fatalf("enter on step 1: focused step = %d (ok=%v), want 1", p.partIdx(r), ok)
	}

	// Return to list, re-focus step 1, and press h: should jump back to parent run row.
	do(page.Command{Name: "back"})
	do(page.Select{Index: tryIdx + 2})
	do(page.Column{Step: -1})
	cur, ok := p.current()
	if !ok {
		t.Fatalf("expected current row after h from step")
	}
	if gotRun, ok := cur.ofRun(); !ok || gotRun.id() != "try1" {
		t.Fatalf("h from step: focused %q, want run:try1", cur.id())
	}

	// The first step is not where the run failed: enter still opens that one, and it stays.
	do(page.Select{Index: tryIdx + 1})
	do(page.Command{Name: "activate"})
	do(page.Settle{W: 140, H: 40})
	if r, ok := p.onRun(); !ok || r.at() != 1 || p.partIdx(r) != 0 {
		t.Fatalf("enter on step 0: focused step = %d of a run at %d (ok=%v), want 0 of a run at 1", p.partIdx(r), r.at(), ok)
	}
}

func TestExpandedPipelineStepsOpenInTheEditor(t *testing.T) {
	d := newStore()
	p, do := newPage(t, d)
	do(page.Command{Name: "space"})
	for i, rec := range d.recs["step"] {
		do(page.Select{Index: 1 + i})
		do(page.Command{Name: "activate"})
		if got, ok := p.edit.step(); p.view != viewChange || !ok || got.ID != rec.ID {
			t.Fatalf("enter on step %d: view %q, step %q, want %q", i, p.view, got.ID, rec.ID)
		}
		do(page.Command{Name: "back"})
	}
	do(page.Command{Name: "space"})
	if l, _ := p.current(); l.id() != "pipeline:p" || len(p.data.rows()) != 1 {
		t.Errorf("space on a step: on %q with %d rows, want the folded pipeline", l.id(), len(p.data.rows()))
	}
}

func TestTheTreeOfStepsKeepsTheBarsOfWhatIsAroundIt(t *testing.T) {
	runs := func(ids ...string) []run {
		var out []run
		for _, id := range ids {
			out = append(out, run{rec: domain.Record{ID: id}, steps: make([]page.StepResult, 2)})
		}
		return out
	}
	whole, ok := wholeBundle(t)
	if !ok {
		t.Fatal("the release is no bundle")
	}
	for _, c := range []struct {
		name        string
		ready, more []run
		want        []string
	}{
		{"tries below", runs("a", "b"), runs("c", "d"), []string{
			"├─", "│  ├─", "│  │  ├─", "│  │  └─", "│  └─", "│     ├─", "│     └─",
			"├─", "│  ├─", "│  └─", "└─", "   ├─", "   └─",
		}},
		{"nothing below", runs("a", "b"), nil, []string{
			"└─", "   ├─", "   │  ├─", "   │  └─", "   └─", "      ├─", "      └─",
		}},
	} {
		g := &bundle{of: whole, ready: c.ready, more: c.more}
		var got []string
		for _, l := range g.innerLines(today, map[string]bool{g.ID(): true, g.setID(): true}) {
			got = append(got, l.arms())
			for _, step := range l.stepLines() {
				got = append(got, step.arms())
			}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
}

func wholeBundle(t *testing.T) (releasebook.Bundle, bool) {
	t.Helper()
	d := newStore()
	d.add("release", "r1", time.Hour, map[string]any{"version": "v1.2.0", "tag": "v1.2.0", "state": "out", "repoId": "bright", "madeBy": "queue"})
	d.run("try1", "passed", time.Hour, "", page.StepResult{ID: "test", Name: "Test", Kind: "shell", Status: "passed"})
	d.recs["run"][0].Props["releaseId"] = "r1"
	return releasebook.Read(d).BundleOf("try1")
}

// j and the wheel go on past the last full screen, k comes back line by line, and G stops at a full screen.
func TestStepsInTheOutputGoPastTheEndAndBack(t *testing.T) {
	d := newStore()
	failedRun(d, strings.TrimSuffix(strings.Repeat("a line\n", 100), "\n"))
	p, do := newPage(t, d)
	do(page.Settle{W: 140, H: 24, Scrolloff: 3})
	do(page.Show{Record: d.recs["run"][0]})
	do(page.Command{Name: "activate"})
	do(page.Command{Name: "output"})
	at := func(when string, want int) {
		t.Helper()
		if c := p.Facts(d).Cursor; c.At != want || c.ViewTop != want || !c.HasViewport || c.Size != 97 {
			t.Fatalf("%s: %+v, want line %d of 97 at the top", when, c, want)
		}
	}
	step := func(by int) { do(page.Select{Index: p.Facts(d).Cursor.At + by}) }
	full := 100 - p.outputRows()
	do(page.Select{Index: p.Facts(d).Cursor.Size - 1})
	at("G", full)
	step(1)
	at("j", full+1)
	do(page.Wheel{Delta: 50})
	at("the wheel", 96)
	step(-1)
	at("k", 95)
}

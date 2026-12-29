package runs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/page"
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
		do(page.Command{Name: "enter"})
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
	do(page.Command{Name: "enter"})
	for _, size := range [][2]int{{140, 40}, {60, 40}, {140, 23}, {60, 24}} {
		w, h := size[0], size[1]
		do(page.Settle{W: w, H: h})
		fresh, doFresh := newPage(t, d)
		doFresh(page.Settle{W: w, H: h})
		doFresh(page.Command{Name: "enter"})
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
	do(page.Command{Name: "enter"})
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

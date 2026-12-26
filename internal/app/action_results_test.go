package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/form"
)

// TestEveryActionShowsSomething starts each action as the palette does. It must change the
// page, open something or leave a message. A list that comes back must be on the Result page.
func TestEveryActionShowsSomething(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", "/usr/bin:/bin")
	leaves := map[string]bool{"ui.quit": true, "app.upgrade": true, "attachment.paste": true} // they leave or need a real machine
	h := newUI(t)
	for _, sp := range h.a.catalog.All() {
		if leaves[sp.ID] {
			continue
		}
		h := newUI(t)
		h.press("g", "4")
		before := h.screen()
		h.a.ui.statusMsg = ""
		h.a.paletteAction(sp)
		opened := h.a.ui.page != pageTasks || h.a.ui.overlay != overlayNone
		if !opened && h.a.ui.statusMsg == "" && h.screen() == before {
			t.Errorf("%s does nothing that a person can see", sp.ID)
		}
		if sp.Answers || opened || h.a.ui.statusIsErr {
			continue
		}
		res, err := h.a.dispatcher.Execute(context.Background(), sp.ID, nil)
		if recs, ok := res.Data.([]domain.Record); err == nil && ok {
			t.Errorf("%s returns a list of %d but is not marked as answering", sp.ID, len(recs))
		}
	}
}

func TestListOpensOnTheResultPage(t *testing.T) {
	h := newUI(t)
	h.palette("task.list")
	if h.a.ui.page != pageResult {
		t.Fatalf("page is %q, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
	tasks := h.list("task")
	h.line(tasks[0].Title())

	h.press("/")
	h.text("qxjqxj")
	h.press("enter")
	h.line("No row has that in it")
	h.press("esc")

	h.press("J")
	h.line(tasks[0].Ref().String())
	h.press("esc")
	want, _ := h.a.focusedRecord()
	h.press("enter")
	if got, _ := h.a.focusedRecord(); h.a.ui.page != pageTasks || got.Ref() != want.Ref() {
		t.Fatalf("enter went to %q with %v, want %v", h.a.ui.page, got.Ref(), want.Ref())
	}
}

func TestResultWithoutRowsIsAMessage(t *testing.T) {
	h := newUI(t)
	h.palette("service.list")
	if h.a.ui.page == pageResult || !strings.Contains(h.a.ui.statusMsg, "there are none") {
		t.Fatalf("page %q, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
}

func TestActionResultsOff(t *testing.T) {
	h := newUI(t)
	h.setSetting(domain.ActionResultsSetting, false)
	h.palette("task.list")
	if h.a.ui.page == pageResult || !strings.Contains(h.a.ui.statusMsg, "task(s)") {
		t.Fatalf("page %q, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
}

// Each shape of an answer has one way to be shown, whatever action gave it.
func TestShapesOfAnswers(t *testing.T) {
	h := newUI(t)
	task := h.list("task")[0]
	for name, c := range map[string]struct {
		data any
		want string
	}{
		"text":     {"first line\nsecond line", "second line"},
		"fields":   {map[string]any{"totalCost": 3, "warnings": []string{"near the limit"}}, "Total Cost: 3"},
		"relation": {[]domain.Relation{{From: domain.Ref{Kind: "pane", ID: "x"}, Edge: "works_on", To: task.Ref()}}, "works_on"},
		"parts":    {map[string]any{"open": []domain.Record{task}, "closed": []domain.Record{task}}, "Closed"},
	} {
		h.a.tell(pageResult, page.Answered{Answer: page.Answer{Action: name, Title: name, Data: c.data}})
		if h.a.ui.page != pageResult {
			t.Errorf("%s: page %q", name, h.a.ui.page)
		}
		h.line(c.want)
	}
}

// Several selected rows go through one action. Each row says how it went, and one that did
// not work is not reported as a success.
func TestActionOnSelectedRows(t *testing.T) {
	h := newUI(t)
	h.palette("task.list")
	h.press("space", "space", "tab")
	h.line("DO WITH 2 tasks")
	h.a.tell(pageResult, page.Command{Name: "act", Arg: "record.delete"})
	if h.a.ui.overlay != overlayConfirm {
		t.Fatalf("overlay %q: archiving several must ask first", h.a.ui.overlay)
	}
	h.line("all 2 of them")
	h.press("y")
	h.runEnds()
	h.line(": all 2 worked")

	p, _ := h.a.hosted.page(pageResult)
	recs := h.list("task")[:1]
	sp, _ := h.a.catalog.Get("record.toggle_star")
	gone := domain.Record{Kind: "task", ID: "no-such-task"}
	h.a.runOnAll(p, sp, append(recs, gone), nil)
	h.runEnds()
	h.line("1 of 2 worked, 1 did not")
}

// runEnds draws frames until the run in the background is over.
func (h *uiHarness) runEnds() {
	h.t.Helper()
	h.waitFor(func() bool { return !h.a.run.isOn() })
}

func (h *uiHarness) waitFor(ok func() bool) {
	h.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if h.screen(); time.Now().After(end) {
			h.t.Fatalf("it did not happen:\n%s", h.screen())
		}
	}
}

// slowRun selects three tasks and runs on them an action that waits for the test each time.
func slowRun(t *testing.T) (h *uiHarness, step chan struct{}, ran *atomic.Int32) {
	h, step, ran = newUI(t), make(chan struct{}), &atomic.Int32{}
	h.palette("task.list")
	var recs []domain.Record
	for range 3 {
		rec, _ := h.a.focusedRecord()
		recs = append(recs, rec)
		h.press("space")
	}
	p, _ := h.a.hosted.page(pageResult)
	h.a.startRun(p, "task.slow", "Slow", recs, func(domain.Record) error {
		<-step
		ran.Add(1)
		return nil
	})
	step <- struct{}{}
	h.waitFor(func() bool { return strings.Contains(h.screen(), "Slow: 1 of 3 done") })
	return h, step, ran
}

func TestEscStopsTheRest(t *testing.T) {
	h, step, ran := slowRun(t)
	h.a.tell(pageResult, page.Command{Name: "act", Arg: "record.toggle_star"})
	h.wantStatus("still runs", true)
	h.press("esc")
	h.line("stops after this one")
	step <- struct{}{}
	h.runEnds()
	h.line("Slow: stopped, 2 of 3 done, 1 not run")
	if scr := h.screen(); ran.Load() != 2 || strings.Count(scr, "✓ done") != 2 || !strings.Contains(scr, "DO WITH “") {
		t.Fatalf("ran %d times; the rows must say it, and the one left stays selected:\n%s", ran.Load(), scr)
	}
}

func TestRunGoesOnWithoutThePage(t *testing.T) {
	h, step, ran := slowRun(t)
	h.press("g", "4")
	step <- struct{}{}
	step <- struct{}{}
	h.runEnds()
	if h.a.ui.page != pageTasks || ran.Load() != 3 {
		t.Fatalf("page %q, ran %d times", h.a.ui.page, ran.Load())
	}
	h.wantStatus("Slow: all 3 worked", false)
}

// An action that takes a selection must run without the page of its noun.
func TestActionsForSeveralHaveAHandler(t *testing.T) {
	h := newUI(t)
	for _, sp := range h.a.catalog.All() {
		args := commandArgs(sp, domain.Record{Kind: sp.Noun, ID: "no-such-record"}, true)
		if args["id"] == nil || sp.Single || sp.Answers {
			continue
		}
		if _, err := h.a.dispatcher.Execute(context.Background(), sp.ID, args); err != nil && strings.Contains(err.Error(), "no handler") {
			t.Errorf("%s: %v (mark it Single)", sp.ID, err)
		}
	}
}

// An action from the palette that lacks values has its form on the Result page. What it made
// stays there, and it can run again with other values. Without an answer the owner is back.
func TestFormOnTheResultPage(t *testing.T) {
	h := newUI(t)
	h.press("g", "4")
	h.palette("task.create")
	if h.a.ui.page != pageResult || h.a.ui.overlay != overlayForm {
		t.Fatalf("page %q, overlay %q", h.a.ui.page, h.a.ui.overlay)
	}
	h.line("Title *")
	h.press("esc")
	h.screen()
	if h.a.ui.page != pageTasks {
		t.Fatalf("esc in the form went to %q", h.a.ui.page)
	}

	h.palette("task.create")
	h.a.tellOpenModal(form.SetField(0, "Write the release notes"))
	h.press("ctrl+s")
	if h.a.ui.page != pageResult || h.a.ui.overlay != overlayNone {
		t.Fatalf("page %q, overlay %q, status %q", h.a.ui.page, h.a.ui.overlay, h.a.ui.statusMsg)
	}
	if rec, ok := h.a.focusedRecord(); !ok || rec.Title() != "Write the release notes" {
		t.Fatalf("the new task is not a row: %v", rec)
	}
	h.press("N")
	if fp, ok := h.a.activeFormPage(); !ok || fp.Fields()[0].Value != "Write the release notes" {
		t.Fatal("running again does not keep the values")
	}
}

// An action that fails for a value nobody was asked for asks for it.
func TestFailedActionAsksForItsValues(t *testing.T) {
	h := newUI(t)
	h.palette("question.ask")
	h.line("title is required")
	if h.a.ui.overlay != overlayForm {
		t.Fatalf("overlay %q", h.a.ui.overlay)
	}
}

package app

import (
	"testing"
	"time"
)

// invent adds an action that Mabuchii does not know, with one step.
func (h *uiHarness) invent(id, step string, args map[string]any) {
	h.t.Helper()
	verb := map[string]any{"title": "Invented", "actionId": id, "enabled": true, "steps": []any{map[string]any{"id": "one", "action": step, "args": args}}}
	if _, err := h.st.Create(h.t.Context(), "verb", id, verb); err != nil {
		h.t.Fatal(err)
	}
}

// What an action gives back decides whether it opens a page. Nothing about the action says it.
func TestAnswerOpensAndChangeDoesNot(t *testing.T) {
	h := newUI(t)
	h.press("g", "5")
	tasks := h.list("task")
	h.invent("mine.change", "bulk.apply", map[string]any{"operation": "star", "refs": tasks[0].Ref().String() + "," + tasks[1].Ref().String()})
	if err := h.a.runAction("mine.change", nil); err != nil {
		t.Fatal(err)
	}
	if !h.get("task", tasks[1].ID).BoolProp("starred") || h.a.ui.page != pageTasks {
		t.Fatalf("page %q, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
	h.invent("mine.list", "task.list", nil)
	if err := h.a.runAction("mine.list", nil); err != nil {
		t.Fatal(err)
	}
	if h.a.ui.page != pageResult {
		t.Fatalf("page %q, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
	h.line(tasks[0].Title())
}

func TestAnswerFromTheBackground(t *testing.T) {
	h := newUI(t)
	h.invent("mine.list", "task.list", nil)
	title := h.list("task")[0].Title()
	come := func() { // the outcome is there, and waits for the next frame
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !h.a.calls.waiting(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no outcome")
			}
		}
		h.screen()
	}
	start := func(page pageID) {
		h.a.switchPage(page)
		h.a.runAway("mine.list", nil, time.Minute)
	}

	start(pageTasks)
	come()
	if h.a.ui.page != pageResult {
		t.Fatalf("still here, but the page is %q, status %q", h.a.ui.page, h.a.ui.statusMsg)
	}
	h.line(title)

	for name, busy := range map[string]func(){
		"another page": func() { h.a.switchPage(pageFeed) },
		"typing":       func() { h.press("/") },
	} {
		h.a.ui.keepAnswer(nil)
		start(pageTasks)
		busy()
		at := h.a.ui.page
		come()
		if h.a.ui.page != at {
			t.Fatalf("%s: the owner was taken to %q", name, h.a.ui.page)
		}
		h.wantStatus("Invented has answered: "+h.a.wayToPage(pageResult)+" opens it", false)
		h.press("esc")
		h.a.switchPage(pageResult)
		h.screen()
		if h.a.ui.keptAnswer() != nil {
			t.Fatalf("%s: the answer still waits", name)
		}
		h.line(title)
	}

	// He is on the Result page, and types there: the page stays until he asks for the answer.
	h.a.switchPage(pageResult)
	h.a.runAway("mine.list", nil, time.Minute)
	h.press("/")
	come()
	h.press("esc")
	if h.screen(); h.a.ui.keptAnswer() == nil {
		t.Fatal("the page changed by itself")
	}
	h.press("g", "j")
	h.text("Result")
	pickFocused(h.a)
	if h.line(title); h.a.ui.keptAnswer() != nil {
		t.Fatal("the key does not open it")
	}

	h.a.switchPage(pageTasks)
	h.a.queue.asRemote(func() { h.a.runAway("mine.list", nil, time.Minute) })
	come()
	if h.a.ui.page != pageTasks {
		t.Fatalf("an agent took the owner to %q", h.a.ui.page)
	}
}

func TestListOfTheComputerOpens(t *testing.T) {
	h, _ := newSystemPage(t, 132, 40)
	h.a.switchPage(pageTasks)
	h.palette("system.list")
	h.waitFor("webserver")
	if h.a.ui.page != pageResult {
		t.Fatalf("page %q", h.a.ui.page)
	}
}

// An action on several records that answers for each does not lose that.
func TestAnswersOfSeveral(t *testing.T) {
	h := newUI(t)
	h.palette("task.list")
	p, _ := h.a.hosted.page(pageResult)
	tasks := h.list("task")[:2]
	sp, _ := h.a.actionSpec("task.tree")
	h.a.runOnAll(p, sp, tasks, nil)
	h.runEnds()
	h.screen()
	h.line(tasks[0].Title())
	if answer := h.a.run.given(); len(answer) != 2 {
		t.Fatalf("%d answers", len(answer))
	}
}

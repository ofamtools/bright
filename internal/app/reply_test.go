package app

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page/data"
	"bright/internal/page/feed"
	"bright/internal/page/reply"
	"bright/internal/page/tasks"
	"bright/internal/store"
)

// newReplyRig has one task with eight threads, each in its own live pane, newest last.
func newReplyRig(t *testing.T, w, h int) (*App, *store.Store, *hubMux) {
	t.Helper()
	a, st, m := newFeedTestRig(t)
	mustCreate(t, st, "task", "task-1", map[string]any{"title": "Ship replies", "status": "in_progress"})
	for i := range 8 {
		pane := fmt.Sprintf("pane-%d", i)
		m.add(pane, fmt.Sprintf("Agent %d", i), "task-1", "idle")
		mustCreate(t, st, "turn", fmt.Sprintf("turn-%d", i), map[string]any{
			"prompt": fmt.Sprintf("Question %d", i), "response": fmt.Sprintf("Answer %d", i),
			"status": "answered", "paneId": pane, "taskId": "task-1", "harness": "claude",
		})
		time.Sleep(2 * time.Millisecond)
	}
	a.SetSize(w, h)
	a.ui.inspectorOpen = false
	a.refreshCacheIfNeeded()
	return a, st, m
}

func mustCreate(t *testing.T, st *store.Store, kind, id string, props map[string]any) {
	t.Helper()
	if _, err := st.Create(context.Background(), kind, id, props); err != nil {
		t.Fatal(err)
	}
}

func press(a *App, names ...string) {
	for _, name := range names {
		k := keymap.Key{Name: name}
		if r := []rune(name); len(r) == 1 {
			k.Rune = r[0]
		}
		a.HandleKeyForTest(k)
	}
}

// showAt opens a page with the cursor on a thread.
func showAt(t *testing.T, a *App, id pageID, thread string) {
	t.Helper()
	a.ui.page = id
	switch id {
	case pageTasks:
		a.tell(pageTasks, tasks.FocusHub(4))
	case pageData:
		schemas := a.nounSchemas()
		a.tellShown(data.Noun(slices.IndexFunc(schemas, func(n domain.NounSchema) bool { return n.Kind == "turn" })))
	case pageShow:
		a.openRecordShow(domain.Ref{Kind: "task", ID: "task-1"})
	}
	a.refreshCacheIfNeeded()
	a.selectThread(reply.Target{Host: a.replyHost(), Thread: domain.Ref{Kind: "turn", ID: thread}})
	if rec, _ := a.focusedRecord(); rec.ID != thread {
		t.Fatalf("%s: cursor is on %s, want %s", id, rec.Ref(), thread)
	}
}

func frameRows(a *App) []string {
	a.RenderFrame(&bytes.Buffer{})
	return strings.Split(screenText(a), "\n")
}

func rowWith(rows []string, text string) int {
	for i, row := range rows {
		if strings.Contains(row, text) {
			return i
		}
	}
	return -1
}

func TestReplyBoxOpensBelowItsThreadOnEveryPage(t *testing.T) {
	for _, tc := range []struct {
		page   pageID
		thread int
		w, h   int
		tail   string // the last thing drawn of the thread
	}{
		{pageFeed, 7, 140, 42, "╰"},
		{pageFeed, 0, 80, 24, "╰"},
		{pageTasks, 7, 140, 42, "Answer 7"},
		{pageTasks, 3, 140, 42, "Answer 3"},
		{pageFocus, 5, 80, 24, "Question 5"},
		{pageData, 0, 80, 24, "turn-0"},
		{pageShow, 2, 80, 24, "Question 2"},
	} {
		t.Run(fmt.Sprintf("%s/%d/%d", tc.page, tc.thread, tc.w), func(t *testing.T) {
			a, _, m := newReplyRig(t, tc.w, tc.h)
			id := fmt.Sprintf("turn-%d", tc.thread)
			showAt(t, a, tc.page, id)
			press(a, "r")
			typeText(a, "go on")
			a.reply.Tick(time.Now().Add(time.Second))

			rows := frameRows(a)
			head, hint := rowWith(rows, "REPLY  to ▸ "+fmt.Sprintf("Agent %d", tc.thread)), rowWith(rows, "esc close")
			if head < 2 || !strings.Contains(rows[head+1], "go on") || !strings.Contains(rows[hint+1], "╰") {
				t.Fatalf("the box is not fully in view:\n%s", strings.Join(rows, "\n"))
			}
			if !strings.Contains(rows[head-2], tc.tail) {
				t.Errorf("above the box is %q, want the thread's end %q:\n%s", rows[head-2], tc.tail, strings.Join(rows, "\n"))
			}
			if a.ui.page != tc.page || a.ui.overlay != overlayNone {
				t.Errorf("page=%s overlay=%q, want to stay", a.ui.page, a.ui.overlay)
			}

			press(a, "enter")
			if want := fmt.Sprintf("pane-%d|go on", tc.thread); len(m.sent) != 1 || m.sent[0] != want {
				t.Errorf("sent %v, want %s", m.sent, want)
			}
			if rec, _ := a.focusedRecord(); a.ui.page != tc.page || rec.ID != id {
				t.Errorf("after sending: page=%s cursor on %s, want %s", a.ui.page, rec.Ref(), id)
			}
		})
	}
}

func TestReplyBoxFollowsItsThreadUntilItIsGone(t *testing.T) {
	a, st, _ := newReplyRig(t, 140, 42)
	showAt(t, a, pageFeed, "turn-7")
	press(a, "r")
	typeText(a, "wait")

	// A newer thread takes the first place, and the pane being answered gets a new turn.
	mustCreate(t, st, "turn", "turn-new", map[string]any{"prompt": "New", "status": "answered"})
	mustCreate(t, st, "turn", "turn-7b", map[string]any{"prompt": "Later", "status": "working", "paneId": "pane-6"})
	mustCreate(t, st, "turn", "turn-7c", map[string]any{"prompt": "Later", "status": "working", "paneId": "pane-7"})
	mustCreate(t, st, "turn", "turn-new2", map[string]any{"prompt": "New", "status": "answered"})
	frameRows(a)
	typeText(a, "!")
	if rec, _ := a.focusedRecord(); rec.ID != "turn-7" || a.reply.Text() != "wait!" {
		t.Fatalf("cursor on %s with %q, want the box to stay with turn-7", rec.Ref(), a.reply.Text())
	}

	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "turn", ID: "turn-7"}, "archived", true); err != nil {
		t.Fatal(err)
	}
	press(a, "d", "d") // meant for the box: they must not delete the record under the cursor
	if _, open := a.reply.Target(); open || a.ui.majorMode != "normal" || a.ui.overlay != overlayNone {
		t.Fatalf("open=%v mode=%s overlay=%q, want the box closed and nothing else", open, a.ui.majorMode, a.ui.overlay)
	}

	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "turn", ID: "turn-7"}, "archived", false); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.tell(pageFeed, feed.SetPaneTurn("pane-7", 1))
	showAt(t, a, pageFeed, "turn-7")
	rec, _ := a.focusedRecord()
	a.startReply(rec)
	if a.reply.Text() != "wait!" {
		t.Errorf("text = %q, want the draft back", a.reply.Text())
	}
}

func TestReplySlideSettingOffOpensAtOnce(t *testing.T) {
	a, st, _ := newReplyRig(t, 140, 42)
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: "ui.reply_slide"}, "value", false); err != nil {
		t.Fatal(err)
	}
	showAt(t, a, pageFeed, "turn-7")
	press(a, "r")
	if rowWith(frameRows(a), "enter send · alt+enter newline · esc close") < 0 || a.reply.Tick(time.Now().Add(time.Second)) {
		t.Error("want the whole box in the first frame and no slide")
	}
}

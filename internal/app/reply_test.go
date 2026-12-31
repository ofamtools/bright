package app

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/reply"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/store"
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
		schemas := a.ui.nounSchemas()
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
		tail   string // the last thing drawn of the thread: its dots, where the page has them (panes are none)
	}{
		{pageFeed, 7, 140, 42, "◆"},
		{pageFeed, 0, 80, 24, "◆"},
		{pageTasks, 7, 140, 42, "◆"},
		{pageTasks, 3, 140, 42, "◆"},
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

// dashboardPane is the Dashboard with the cursor on its only pane.
func dashboardPane(t *testing.T) (*hubUI, domain.Record) {
	t.Helper()
	u := newHub(t, 200, 50)
	u.mux.add("pane-0", "Agent 0", "", "idle")
	u.add("pane", "pane-0", map[string]any{"title": "Agent 0", "harness": "claude"})
	if err := u.a.runAction("ui.page.dashboard", nil); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		u.a.tell(pageDashboard, dashboard.Act("focus_list", board.Panes))
		got := u.screen()
		if rec, _ := u.a.focusedRecord(); rec.ID == "pane-0" && strings.Contains(got, "Agent 0") {
			return u, rec
		}
	}
	t.Fatalf("the cursor never gets to the pane:\n%s", u.screen())
	return nil, domain.Record{}
}

func TestReplyToAPaneOpensTheSameBox(t *testing.T) {
	for _, tc := range []struct {
		name, place string
		over        overlayKind
	}{
		{"row", replyDocked + string(pageDashboard), overlayNone},
		{"card", replyInCard, overlayCard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, rec := dashboardPane(t)
			if tc.over == overlayCard {
				u.a.openCardModal(rec)
			}
			u.press("r")
			u.a.reply.Tick(time.Now().Add(time.Second))
			got := u.screen()
			if to, _ := u.a.reply.Target(); to.Thread != rec.Ref() || to.Place != tc.place || !u.a.replyFocused() || u.a.ui.overlay != tc.over {
				t.Fatalf("box %+v, typing %v, overlay %q", to, u.a.replyFocused(), u.a.ui.overlay)
			}
			if !strings.Contains(got, "REPLY  to ▸ Agent 0") {
				t.Fatalf("the box is not in view:\n%s", got)
			}
			typeText(u.a, "go on")
			u.press("enter")
			if want := []string{"pane-0|go on"}; !slices.Equal(u.mux.sent, want) || u.a.reply.Editing() || u.a.ui.overlay != tc.over {
				t.Errorf("sent %v, want %v; still typing %v, overlay %q", u.mux.sent, want, u.a.reply.Editing(), u.a.ui.overlay)
			}
		})
	}
}

func TestReplyToAPaneThatExitedSpawnsOne(t *testing.T) {
	u, rec := dashboardPane(t)
	u.mux.panes[0].Alive, u.mux.panes[0].Status = false, "exited"
	u.a.startReply(rec)
	typeText(u.a, "carry on")
	u.press("enter")
	if len(u.mux.sent) != 0 || len(u.mux.spawned) != 1 || u.mux.spawned[0].Harness != "claude" {
		t.Errorf("sent %v, spawned %+v, want one new claude", u.mux.sent, u.mux.spawned)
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

func feedRawKeys(a *App, seqs ...string) {
	for _, s := range seqs {
		for _, k := range keymap.DecodeKeys([]byte(s)) {
			a.HandleKeyForTest(k)
		}
	}
}

func TestShiftEnterMatchesAltEnterAcrossTextBoxes(t *testing.T) {
	shiftSeqs := []string{
		"\x1b[13;2u",    // Kitty CSI-u
		"\x1b[13;2:1u",  // Kitty CSI-u press event
		"\x1b[27;2;13~", // xterm modifyOtherKeys
	}
	altSeq := "\x1b\r"

	t.Run("reply box", func(t *testing.T) {
		a, _, m := newReplyRig(t, 140, 42)
		showAt(t, a, pageFeed, "turn-7")
		press(a, "r")
		feedRawKeys(a, "L1", shiftSeqs[0], "\x1b[13;2:3u", "L2", shiftSeqs[1], "L3", shiftSeqs[2], "L4", altSeq, "L5")
		const want = "L1\nL2\nL3\nL4\nL5"
		if got := a.reply.Text(); got != want {
			t.Fatalf("reply text = %q, want %q", got, want)
		}
		if !a.reply.Editing() || len(m.sent) != 0 {
			t.Fatalf("shift+enter submitted prematurely: editing=%v sent=%v", a.reply.Editing(), m.sent)
		}
		press(a, "enter")
		if len(m.sent) != 1 || m.sent[0] != "pane-7|"+want {
			t.Fatalf("sent = %v, want [pane-7|%q]", m.sent, want)
		}
	})

	t.Run("feed composer", func(t *testing.T) {
		a, _, _ := newReplyRig(t, 140, 42)
		a.ui.page = pageFeed
		press(a, "i")
		feedRawKeys(a, "A", shiftSeqs[0], "B", shiftSeqs[2], "C", altSeq, "D")
		const want = "A\nB\nC\nD"
		if got := a.composer.Text(); got != want || a.ui.majorMode != "insert" {
			t.Fatalf("composer text=%q mode=%q, want %q insert", got, a.ui.majorMode, want)
		}
	})

	t.Run("tasks hub composer", func(t *testing.T) {
		a, _, m := newReplyRig(t, 180, 42)
		tabsAtTop(t, a)
		a.ui.page = pageTasks
		a.refreshCacheIfNeeded()
		press(a, "m")
		feedRawKeys(a, "P1", shiftSeqs[0], "P2", shiftSeqs[2], "P3", altSeq, "P4")
		if a.ui.majorMode != "insert" || len(m.sent) != 0 {
			t.Fatalf("hub composer submitted prematurely: mode=%q sent=%v", a.ui.majorMode, m.sent)
		}
		rows := frameRows(a)
		if rowWith(rows, "shift+enter / alt+enter newline") < 0 {
			t.Fatalf("expected hub composer hint to advertise shift+enter:\n%s", strings.Join(rows, "\n"))
		}
		press(a, "enter")
		const want = "P1\nP2\nP3\nP4"
		if len(m.sent) != 1 || !strings.HasSuffix(m.sent[0], "|"+want) {
			t.Fatalf("hub composer sent = %v, want suffix |%q", m.sent, want)
		}
	})

	t.Run("input dialog", func(t *testing.T) {
		a, _, _ := newReplyRig(t, 140, 42)
		var submitted string
		a.openInputDialog("Ask", "hint", "", func(v string) { submitted = v })
		feedRawKeys(a, "X", shiftSeqs[0], "Y", shiftSeqs[2], "Z", altSeq, "W")
		if a.ui.overlay != overlayInput || submitted != "" {
			t.Fatalf("input dialog closed prematurely: overlay=%q submitted=%q", a.ui.overlay, submitted)
		}
		press(a, "enter")
		const want = "X\nY\nZ\nW"
		if submitted != want {
			t.Fatalf("input dialog submitted %q, want %q", submitted, want)
		}
	})

	t.Run("form text field", func(t *testing.T) {
		a, st, _ := newReplyRig(t, 140, 42)
		rec, err := st.Get(context.Background(), domain.Ref{Kind: "task", ID: "task-1"})
		if err != nil {
			t.Fatal(err)
		}
		a.openRecordForm(rec)
		press(a, "i")
		feedRawKeys(a, shiftSeqs[0], "note1", shiftSeqs[2], "note2", altSeq, "note3")
		fp, ok := a.over.activeFormPage()
		if !ok || !fp.EditingText() {
			t.Fatalf("form text field left edit mode prematurely: ok=%v", ok)
		}
		if got := fp.EditText(); !strings.HasSuffix(got, "\nnote1\nnote2\nnote3") {
			t.Fatalf("form field text = %q, want multiline suffix", got)
		}
	})
}

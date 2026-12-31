package app

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/store"
)

type queueRig struct {
	t     *testing.T
	a     *App
	st    *store.Store
	panes *mux.Multiplexer
	agent *dispatch.Dispatcher // as an agent's command line has it
}

func newQueueRig(t *testing.T) *queueRig {
	t.Helper()
	t.Setenv("MABUCHII_PANE_ID", "")
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueAsk); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.PanesReplacesAgentsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	panes, cat := mux.New(nil), catalog.NewDefault()
	t.Cleanup(panes.StopAll)
	for _, title := range []string{"Worker", "Other"} {
		if _, err := panes.Spawn(mux.SpawnOptions{ID: strings.ToLower(title), Title: title, Harness: "shell", Command: "cat"}); err != nil {
			t.Fatal(err)
		}
	}
	d := dispatch.New(st, cat, panes, nil)
	r := &queueRig{t: t, st: st, panes: panes, agent: dispatch.New(st, cat, panes, nil)}
	r.a = New(Options{Store: st, Catalog: cat, Mux: panes, Dispatcher: d})
	t.Cleanup(d.StartCourier(panes).Stop)
	r.a.SetSize(120, 36)
	r.a.switchPage(pageAgents)
	r.screen()
	return r
}

func (r *queueRig) keys(names ...string) {
	for _, name := range names {
		k := keymap.Key{Name: name}
		if len(name) == 1 {
			k.Rune, k.Raw = rune(name[0]), []byte(name)
		}
		r.a.HandleKeyForTest(k)
	}
}

func (r *queueRig) attach() {
	r.a.tell(pageAgents, agents.Jump("worker"))
	r.a.attachLivePane("worker")
	r.a.settlePaneQueue()
}

func (r *queueRig) screen() string {
	r.t.Helper()
	if _, _, err := r.a.RenderFrame(io.Discard); err != nil {
		r.t.Fatal(err)
	}
	w, h := r.a.screen.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			if c := r.a.screen.CellAt(x, y); c.Width > 0 {
				b.WriteRune(max(c.Rune, ' '))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (r *queueRig) sendAsAgent(text string) string {
	r.t.Helper()
	res, err := r.agent.Execute(r.t.Context(), "pane.send", map[string]any{"id": "worker", "text": text})
	if err != nil {
		r.t.Fatal(err)
	}
	return res.Data.(domain.Record).ID
}

func (r *queueRig) state(id, want string) {
	r.t.Helper()
	got := ""
	for range 60 {
		rec, err := r.st.Get(r.t.Context(), domain.Ref{Kind: "message", ID: id})
		if err != nil {
			r.t.Fatal(err)
		}
		if got = rec.StringProp("state"); got == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.t.Fatalf("message is %s, want %s", got, want)
}

func (r *queueRig) asks(want bool) {
	r.t.Helper()
	if got := r.a.ui.currentOverlay() == overlayMessages; got != want {
		r.t.Fatalf("asks = %v, want %v:\n%s", got, want, r.screen())
	}
}

func (r *queueRig) ready() { time.Sleep(550 * time.Millisecond) } // sending is off at first

func TestLeavingAPaneAsksAboutItsMessages(t *testing.T) {
	r := newQueueRig(t)
	r.attach()
	r.keys("h", "a", "l", "f")
	id := r.sendAsAgent("Ready to release, may I go?")
	if got := r.screen(); !strings.Contains(got, "✉ 1 waiting") || !strings.Contains(got, "✉ from Command line: “Ready") {
		t.Fatalf("the pane shows no message:\n%s", got)
	}
	r.asks(false)

	r.keys("ctrl+a", "d")
	r.asks(true)
	if got := r.screen(); !strings.Contains(got, "1 message is waiting for Worker") || !strings.Contains(got, "Your unsent text stays: “half”") {
		t.Fatalf("the question:\n%s", got)
	}
	r.ready()
	r.keys("enter")
	r.asks(true)
	r.keys("esc", "esc") // from the text, and then wait
	r.asks(false)
	r.state(id, domain.MessageWaiting)
	r.a.switchPage(pageFeed)
	r.keys("j", "j")
	r.asks(false) // not in a loop

	r.a.switchPage(pageAgents)
	r.attach()
	r.keys("ctrl+a", "d")
	r.asks(true)
	r.ready()
	r.keys("s")
	// Pressing `s` on a non-LIVE pane with unsent box text opens the interactive resolver
	// prefilled with the draft instead of mixing the waiting message into the box.
	if r.a.ui.overlay != overlayInput {
		t.Fatalf("expected unsent-text resolver overlayInput, got %q", r.a.ui.overlay)
	}
	if got := r.screen(); !strings.Contains(got, "Unsent text in Worker") || !strings.Contains(got, "half") {
		t.Fatalf("unsent-text resolver missing draft:\n%s", got)
	}
	if text, _ := r.panes.SnapshotText("worker"); strings.Contains(text, "Ready") {
		t.Fatalf("mixed with the unsent text:\n%s", text)
	}
	r.keys("esc", "esc")
	r.state(id, domain.MessageWaiting)

	// Approving the message directly while unsent text remains holds it as approved until the box clears.
	if _, err := r.a.dispatcher.Execute(t.Context(), "message.approve", map[string]any{"id": id}); err != nil {
		t.Fatal(err)
	}
	r.a.refreshCacheIfNeeded()
	time.Sleep(3 * time.Second) // its output makes the pane look busy at first
	r.state(id, domain.MessageApproved)
	r.a.tickPaneQueue(time.Now())
	if err := r.a.runAction("ui.message.review", nil); err != nil {
		t.Fatal(err)
	}
	r.asks(true) // it is not sent, so the window stays and says why
	if got := r.screen(); !strings.Contains(got, "Not sent yet. It has your okay for Worker. Unsent text is in that") {
		t.Fatalf("no reason:\n%s", got)
	}
	if text, _ := r.panes.SnapshotText("worker"); strings.Contains(text, "Ready") {
		t.Fatalf("mixed with the unsent text:\n%s", text)
	}
	if err := r.panes.Write("worker", []byte("\r")); err != nil {
		t.Fatal(err)
	}
	r.state(id, domain.MessageSent)
	r.a.refreshCacheIfNeeded()
	r.a.tickPaneQueue(time.Now())
	r.asks(false)
}

func TestMovingToAnotherTerminalAsksAndReturnsThere(t *testing.T) {
	r := newQueueRig(t)
	r.attach()
	first, second := r.sendAsAgent("one"), r.sendAsAgent("two")
	r.a.attachLivePane("other")
	r.a.refreshCacheIfNeeded()
	r.a.settlePaneQueue()
	r.asks(true)
	r.keys("space", "j", "x") // the second one is dropped
	r.state(second, domain.MessageDropped)
	r.keys("w")
	if id, on := r.a.ui.attachedTerminal(); id != "other" || !on {
		t.Fatalf("the keys go to %q (%v), not to the terminal the user went to", id, on)
	}
	r.state(first, domain.MessageWaiting)
}

func TestInjectedKeysCannotGiveTheOkay(t *testing.T) {
	r := newQueueRig(t)
	id := r.sendAsAgent("let me in")
	r.a.refreshCacheIfNeeded()
	if _, _, err := r.a.reviewMessages("worker"); err != nil {
		t.Fatal(err)
	}
	r.ready()
	r.a.handleRemoteKey(keymap.Key{Name: "s", Rune: 's'})
	r.asks(true)
	if got := r.screen(); !strings.Contains(got, "Not sent: only the owner") {
		t.Fatalf("no reason:\n%s", got)
	}
	r.state(id, domain.MessageWaiting)
}

func TestNewMessageElsewhereIsOnlyANotice(t *testing.T) {
	r := newQueueRig(t)
	r.a.switchPage(pageFeed)
	r.screen()
	r.sendAsAgent("psst")
	got := r.screen()
	if !strings.Contains(got, "Command line → Worker") || !strings.Contains(got, " ✉ 1 ") {
		t.Fatalf("no notice:\n%s", got)
	}
	r.asks(false)
}

func TestLetThroughEndsWhenTheUserIsBack(t *testing.T) {
	r := newQueueRig(t)
	r.keys("j")
	if !r.a.messageAction("message.let_through", nil) || !r.a.ui.lettingThrough() {
		t.Fatal("it is not on")
	}
	r.a.noteUserKey(time.Now().Add(time.Minute))
	if !r.a.ui.lettingThrough() {
		t.Fatal("it went off while the user was still there")
	}
	r.a.noteUserKey(time.Now().Add(awayTime + 2*time.Minute))
	if r.a.ui.lettingThrough() {
		t.Fatal("it is still on after the user came back")
	}
}

func TestQueueThemeSetting(t *testing.T) {
	r := newQueueRig(t)
	r.a.tell(pageAgents, agents.Jump("worker"))
	r.sendAsAgent("hi")
	r.screen()
	pal := r.a.ui.currentPalette()
	if own, ok := r.a.ui.queuePalette(pal); !ok || r.a.mail.queueBg("worker", pal) != own.Bg || own.Bg == pal.Bg {
		t.Fatal("the theme does not change the pane")
	}
	if _, err := r.st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.PaneQueueThemeSetting}, "value", ""); err != nil {
		t.Fatal(err)
	}
	if got := r.screen(); r.a.mail.queueBg("worker", pal) != pal.Bg || !strings.Contains(got, "✉ 1 waiting") {
		t.Fatalf("without a theme only the count stays:\n%s", got)
	}
}

func TestWhenAwayNothingAsksAndAnOpenAppIsNoUser(t *testing.T) {
	r := newQueueRig(t)
	if _, err := r.st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueAway); err != nil {
		t.Fatal(err)
	}
	r.attach()
	r.keys("h", "a", "l", "f")
	id := r.sendAsAgent("done, your turn")
	if got := r.screen(); !strings.Contains(got, "✉ 1 waiting") {
		t.Fatalf("no mark:\n%s", got)
	}
	r.keys("ctrl+a", "d")
	r.asks(false)
	r.state(id, domain.MessageWaiting) // for the end of the unsent text

	now := time.Now()
	r.a.noteUserKey(now)
	if !r.a.queue.attendDue(now.Add(hereTime - time.Second)) {
		t.Fatal("the user just pressed a key and is not there")
	}
	r.a.queue.asRemote(func() { r.a.noteUserKey(now.Add(hereTime)) })
	if r.a.queue.attendDue(now.Add(hereTime + time.Second)) {
		t.Fatal("nobody touched the keys, and the app says that the user is in the pane")
	}
}

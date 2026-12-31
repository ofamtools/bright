package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

type resolveFakeMux struct {
	panes       map[string]mux.PaneInfo
	clearedText []string
	clearedSub  []bool
	delivered   []string
}

func (f *resolveFakeMux) SetDirtyCallback(func(string))              {}
func (f *resolveFakeMux) SetStateChangeCallback(mux.StateChangeFunc) {}
func (f *resolveFakeMux) Spawn(mux.SpawnOptions) (mux.PaneInfo, error) {
	return mux.PaneInfo{}, nil
}
func (f *resolveFakeMux) Stop(string) error  { return nil }
func (f *resolveFakeMux) Close(string) error { return nil }
func (f *resolveFakeMux) StopAll()           {}
func (f *resolveFakeMux) Detach() error      { return nil }
func (f *resolveFakeMux) IsRemote() bool     { return false }
func (f *resolveFakeMux) List() []mux.PaneInfo {
	out := make([]mux.PaneInfo, 0, len(f.panes))
	for _, p := range f.panes {
		out = append(out, p)
	}
	return out
}
func (f *resolveFakeMux) Get(id string) (mux.PaneInfo, bool) {
	p, ok := f.panes[id]
	return p, ok
}
func (f *resolveFakeMux) SnapshotCells(_ string, dst []vt.Cell) (vt.Snapshot, error) {
	return vt.New(40, 10).Snapshot(dst), nil
}
func (f *resolveFakeMux) SnapshotText(string) (string, error)       { return "", nil }
func (f *resolveFakeMux) RecentLines(string, int) ([]string, error) { return nil, nil }
func (f *resolveFakeMux) Write(string, []byte) error                { return nil }
func (f *resolveFakeMux) SendLine(paneID, text string, _ bool) error {
	f.delivered = append(f.delivered, paneID+":"+text)
	return nil
}
func (f *resolveFakeMux) Resize(string, int, int) error { return nil }
func (f *resolveFakeMux) Deliver(paneID, text string, _, force bool) (bool, error) {
	p, ok := f.panes[paneID]
	if !ok || !p.Alive {
		return false, nil
	}
	if !force && p.Box != mux.BoxEmpty {
		return false, nil
	}
	f.delivered = append(f.delivered, paneID+":"+text)
	return true, nil
}
func (f *resolveFakeMux) ClearAndDeliver(paneID, text string, submit bool) (bool, error) {
	p, ok := f.panes[paneID]
	if !ok || !p.Alive {
		return false, nil
	}
	f.clearedText = append(f.clearedText, text)
	f.clearedSub = append(f.clearedSub, submit)
	if submit {
		p.Box = mux.BoxEmpty
		p.Unsent = ""
	} else if text == "" {
		p.Box = mux.BoxEmpty
		p.Unsent = ""
	} else {
		p.Box = mux.BoxTyped
		p.Unsent = text
	}
	f.panes[paneID] = p
	return true, nil
}

func newResolveApp(t *testing.T, fm *resolveFakeMux) (*App, *store.Store) {
	t.Helper()
	t.Setenv("MABUCHII_PANE_ID", "")
	st, err := store.Open(t.TempDir() + "/b.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	d := dispatch.New(st, cat, fm, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: fm, Dispatcher: d})
	a.SetSize(120, 36)
	return a, st
}

func TestUnsentTextBlockedOpensResolverWhenNotLive(t *testing.T) {
	fm := &resolveFakeMux{
		panes: map[string]mux.PaneInfo{
			"pane-1": {ID: "pane-1", Title: "Worker", Harness: "antigravity", Alive: true, Status: "idle", Box: mux.BoxTyped, Unsent: "half typed draft"},
		},
	}
	a, st := newResolveApp(t, fm)
	res, err := a.dispatcher.Execute(t.Context(), "pane.send", map[string]any{"id": "pane-1", "text": "Please run tests"})
	if err != nil {
		t.Fatal(err)
	}
	msg, ok := res.Done.(domain.Record)
	if !ok || msg.Kind != "message" || msg.StringProp("state") != domain.MessageApproved {
		t.Fatalf("expected queued approved message, got %#v", res.Done)
	}

	// Non-LIVE: showOutcome opens the prefilled input modal instead of dead-ending.
	if err := a.showOutcome("pane.send", nil, res, nil); err != nil {
		t.Fatal(err)
	}
	if a.ui.currentOverlay() != overlayInput {
		t.Fatalf("overlay = %v, want %v", a.ui.currentOverlay(), overlayInput)
	}
	if a.over.dialogOpen() {
		// Verify clearing input and submitting immediately deletes box text and sends the message.
		if _, err := a.dispatcher.ResolveUnsentBox(t.Context(), msg.ID, "Please run tests", true); err != nil {
			t.Fatal(err)
		}
		if len(fm.clearedText) != 1 || fm.clearedText[0] != "Please run tests" || !fm.clearedSub[0] {
			t.Fatalf("ClearAndDeliver calls = %v submit=%v", fm.clearedText, fm.clearedSub)
		}
		got, err := st.Get(t.Context(), msg.Ref())
		if err != nil {
			t.Fatal(err)
		}
		if got.StringProp("state") != domain.MessageSent {
			t.Fatalf("message state = %q, want %q", got.StringProp("state"), domain.MessageSent)
		}
	}
}

func TestUnsentTextBlockedDoesNotInterruptLiveMode(t *testing.T) {
	fm := &resolveFakeMux{
		panes: map[string]mux.PaneInfo{
			"pane-1": {ID: "pane-1", Title: "Worker", Harness: "antigravity", Alive: true, Status: "idle", Box: mux.BoxTyped, Unsent: "typing live right now"},
		},
	}
	a, _ := newResolveApp(t, fm)
	a.ui.attachTerminal("pane-1")
	if !a.paneInLiveMode("pane-1") {
		t.Fatal("expected pane-1 to be in live mode")
	}

	res, err := a.dispatcher.Execute(t.Context(), "pane.send", map[string]any{"id": "pane-1", "text": "Do not interrupt"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.showOutcome("pane.send", nil, res, nil); err != nil {
		t.Fatal(err)
	}
	if a.ui.currentOverlay() == overlayInput {
		t.Fatal("unsent-text resolver must NOT open while user is in LIVE mode on that pane")
	}
	if len(fm.clearedText) != 0 || len(fm.delivered) != 0 {
		t.Fatalf("must NOT send or clear box in LIVE mode: cleared=%v delivered=%v", fm.clearedText, fm.delivered)
	}
}

func TestResolveUnsentBoxKeepDraftAndCombine(t *testing.T) {
	fm := &resolveFakeMux{
		panes: map[string]mux.PaneInfo{
			"pane-1": {ID: "pane-1", Title: "Worker", Harness: "antigravity", Alive: true, Status: "idle", Box: mux.BoxTyped, Unsent: "old draft"},
		},
	}
	a, st := newResolveApp(t, fm)
	res, err := a.dispatcher.Execute(t.Context(), "pane.send", map[string]any{"id": "pane-1", "text": "Original message"})
	if err != nil {
		t.Fatal(err)
	}
	msg := res.Done.(domain.Record)

	// Keep edited draft in box without sending.
	held, err := a.dispatcher.ResolveUnsentBox(t.Context(), msg.ID, "edited draft", false)
	if err != nil {
		t.Fatal(err)
	}
	if held.StringProp("state") != domain.MessageWaiting {
		t.Fatalf("held state = %q, want waiting", held.StringProp("state"))
	}
	if fm.panes["pane-1"].Unsent != "edited draft" || fm.clearedSub[0] {
		t.Fatalf("expected non-submitted draft in pane, got %+v submit=%v", fm.panes["pane-1"], fm.clearedSub)
	}

	// Combine edited draft + waiting message and send together.
	sent, err := a.dispatcher.ResolveUnsentBox(t.Context(), msg.ID, "edited draft\n\nOriginal message", true)
	if err != nil {
		t.Fatal(err)
	}
	if sent.StringProp("state") != domain.MessageSent {
		t.Fatalf("sent state = %q, want sent", sent.StringProp("state"))
	}
	if got := fm.clearedText[1]; !strings.Contains(got, "edited draft") || !strings.Contains(got, "Original message") {
		t.Fatalf("combined delivered text = %q", got)
	}
	stored, _ := st.Get(t.Context(), msg.Ref())
	if stored.StringProp("state") != domain.MessageSent {
		t.Fatalf("stored state = %q, want sent", stored.StringProp("state"))
	}
}

func TestOpenPaneNeedJumpsDirectlyToPlaceThatNeedsUser(t *testing.T) {
	t.Run("open decision navigates directly to decision", func(t *testing.T) {
		fm := &resolveFakeMux{
			panes: map[string]mux.PaneInfo{
				"pane-1": {ID: "pane-1", Title: "Worker", Harness: "antigravity", Alive: true, Status: "idle", Box: mux.BoxEmpty},
			},
		}
		a, st := newResolveApp(t, fm)
		dec, err := st.Create(t.Context(), "decision", "deci-need-1", map[string]any{
			"title":   "Pick shipping option",
			"paneId":  "pane-1",
			"status":  "open",
			"details": "Choose A or B",
		})
		if err != nil {
			t.Fatal(err)
		}
		a.reloadCache()
		a.switchPage(pageAgents)
		if !a.openPaneNeed("pane-1") {
			t.Fatal("expected openPaneNeed to handle open decision")
		}
		if a.ui.currentPage() != pageQuestions {
			t.Fatalf("page = %v, want %v (for %s)", a.ui.currentPage(), pageQuestions, dec.ID)
		}
	})

	t.Run("blocked message opens unsent-text resolver directly", func(t *testing.T) {
		fm := &resolveFakeMux{
			panes: map[string]mux.PaneInfo{
				"pane-2": {ID: "pane-2", Title: "Builder", Harness: "antigravity", Alive: true, Status: "idle", Box: mux.BoxTyped, Unsent: "partial note"},
			},
		}
		a, _ := newResolveApp(t, fm)
		if _, err := a.dispatcher.Execute(t.Context(), "pane.send", map[string]any{"id": "pane-2", "text": "Check status"}); err != nil {
			t.Fatal(err)
		}
		a.reloadCache()
		if !a.openPaneNeed("pane-2") {
			t.Fatal("expected openPaneNeed to handle blocked message")
		}
		if a.ui.currentOverlay() != overlayInput {
			t.Fatalf("overlay = %v, want %v", a.ui.currentOverlay(), overlayInput)
		}
	})

	t.Run("live needs_input pane attaches live terminal directly", func(t *testing.T) {
		fm := &resolveFakeMux{
			panes: map[string]mux.PaneInfo{
				"pane-3": {ID: "pane-3", Title: "Prompting", Harness: "antigravity", Alive: true, Status: "needs_input", Box: mux.BoxEmpty, StartedAt: time.Now()},
			},
		}
		a, _ := newResolveApp(t, fm)
		a.switchPage(pageAgents)
		if !a.openPaneNeed("pane-3") {
			t.Fatal("expected openPaneNeed to attach needs_input pane")
		}
		if attachedPane, attached := a.ui.attachedTerminal(); !attached || attachedPane != "pane-3" {
			t.Fatalf("attached = (%q, %v), want (pane-3, true)", attachedPane, attached)
		}
	})
}

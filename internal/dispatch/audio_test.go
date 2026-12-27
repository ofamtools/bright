package dispatch_test

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/mux"
)

func TestARoutedDictationNamesItsPane(t *testing.T) {
	f := newPromptFixture(t, false)
	pane, err := f.st.Create(t.Context(), "pane", "pane-live", map[string]any{"title": "Live Worker", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: pane.ID, Title: "Live Worker", Harness: "claude", Status: "idle", Alive: true})
	said, err := f.st.Create(t.Context(), domain.DictationKind, "", map[string]any{"title": "Hello", "transcript": "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.disp.Execute(t.Context(), "dictation.route", map[string]any{"id": said.ID, "route": "pane", "paneId": pane.ID}); err != nil {
		t.Fatal(err)
	}
	got, err := f.st.Get(t.Context(), said.Ref())
	if err != nil || got.StringProp("targetLabel") != "Live Worker" || got.StringProp("targetPaneId") != pane.ID {
		t.Errorf("routed to %q (%s): %v", got.StringProp("targetLabel"), got.StringProp("targetPaneId"), err)
	}
}

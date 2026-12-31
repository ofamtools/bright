package dispatch

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/store"
)

// surfaceBefore is what the two long conditions of perform said before Surface replaced them.
func surfaceBefore(id string) catalog.Surface {
	if slices.Contains([]string{"app.about", "app.send", "scope.pick", "view.edit", "view.open", "task.toggle_notes", "dictation.open", "prompt.send", "history.replay", "history.mark", "web.copy_token", "web.show_token"}, id) {
		return catalog.WindowWithBackendFallback
	}
	for _, prefix := range []string{"ui.", "feed.", "input."} {
		if strings.HasPrefix(id, prefix) {
			return catalog.WindowOnly
		}
	}
	if slices.Contains([]string{
		"register.pick", "artifacts.browse", "attachment.paste", "clipboard.capture", "file.pick",
		"pane.attach", "pane.detach", "pane.cycle_layout", "pane.zoom", "pane.switch_workspace", "pane.cycle_view", "pane.toggle_expand",
		"turn.toggle_expand", "turn.cycle_view", "turn.toggle_replies", "summary.toggle_replies", "turn.open_pane",
		"app.upgrade", "today.open_page", "today.open_modal",
		"task.fold", "task.open_list", "task.leave_list", "checklist_item.fold", "checklist.new_modal",
		"picker.open", "picker.pick", "picker.cycle_start_mode", "picker.toggle_noun_view", "history.pick", "project.open_review",
		"prompt.new", "record.open",
		"write.list", "write.open", "write.retry", "write.dismiss",
	}, id) {
		return catalog.WindowOnly
	}
	return catalog.BackendOnly
}

// Every action goes where it went before. A new ui., feed. or input. action has to name its
// surface too.
func TestEveryActionKeepsItsSurface(t *testing.T) {
	seen := map[catalog.Surface]int{}
	for _, spec := range catalog.NewDefault().All() {
		seen[spec.Surface]++
		if want := surfaceBefore(spec.ID); spec.Surface != want {
			t.Errorf("%s runs on %s, want %s", spec.ID, spec.Surface, want)
		}
	}
	if seen[catalog.WindowWithBackendFallback] != 12 || seen[catalog.WindowOnly] < 24 || seen[catalog.BackendOnly] == 0 {
		t.Errorf("surfaces in use: %v", seen)
	}
}

func TestSurfaceDecidesWhoRunsAnAction(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	broken := errors.New("the window broke")
	hooks := map[string]UIEffectHandler{
		"no window": nil,
		"takes it":  func(id string, _ map[string]any) (Result, bool, error) { return Result{Message: "window"}, true, nil },
		"leaves it": func(string, map[string]any) (Result, bool, error) { return Result{}, false, nil },
		"fails":     func(string, map[string]any) (Result, bool, error) { return Result{}, false, broken },
	}
	// view.list answers in the backend and has no answer of its own for a caller without a window,
	// so its result tells which of the two ran.
	for _, tc := range []struct {
		surface                          catalog.Surface
		noWindow, takes, leaves, failing string
	}{
		{catalog.BackendOnly, "backend", "backend", "backend", "backend"},
		{catalog.WindowOnly, "headless", "window", "headless", "error"},
		{catalog.WindowWithBackendFallback, "backend", "window", "backend", "error"},
	} {
		cat := catalog.New()
		if err := cat.Register(catalog.ActionSpec{ID: "view.list", Title: "List views", Surface: tc.surface}); err != nil {
			t.Fatal(err)
		}
		for name, want := range map[string]string{"no window": tc.noWindow, "takes it": tc.takes, "leaves it": tc.leaves, "fails": tc.failing} {
			d := New(st, cat, nil, nil)
			d.SetUIHandler(hooks[name])
			res, err := d.Execute(t.Context(), "view.list", nil)
			got := "backend"
			switch {
			case errors.Is(err, broken):
				got = "error"
			case err != nil:
				t.Errorf("%s, window %s: %v", tc.surface, name, err)
			case res.Message == "window":
				got = "window"
			case res.UIEffect == "view.list":
				got = "headless"
			}
			if got != want {
				t.Errorf("%s, window %s: %s ran it, want %s", tc.surface, name, got, want)
			}
		}
	}
}

// There are three surfaces and no fourth, in Go and in JSON.
func TestSurfaceIsClosed(t *testing.T) {
	for _, s := range []catalog.Surface{catalog.BackendOnly, catalog.WindowOnly, catalog.WindowWithBackendFallback} {
		raw, err := json.Marshal(catalog.ActionSpec{ID: "a.b", Surface: s})
		var back catalog.ActionSpec
		if err != nil || json.Unmarshal(raw, &back) != nil || back.Surface != s {
			t.Errorf("%s came back as %s from %s (%v)", s, back.Surface, raw, err)
		}
	}
	if err := catalog.New().Register(catalog.ActionSpec{ID: "a.b", Surface: catalog.WindowWithBackendFallback + 1}); err == nil {
		t.Error("the catalog took a fourth surface")
	}
	if err := json.Unmarshal([]byte(`{"id":"a.b","surface":"both"}`), new(catalog.ActionSpec)); err == nil {
		t.Error("JSON gave a surface that there is not")
	}
}

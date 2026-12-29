package keymap

import "testing"

func TestToolClashesSuggestTheFirstOpenKeys(t *testing.T) {
	existing := []Binding{
		{Key: "q", Mode: "normal", Action: "app.quit"},
		{Key: "q", Mode: "minor.task", Action: "a"}, {Key: "q", Mode: "minor.pane", Action: "b"},
		{Key: "q", Mode: "minor.tool.x", Action: "x.close"},
	}
	got := AnalyzeToolClashes("minor.tool.x", existing, []Binding{{Key: "q", Action: "x.close"}}, nil)
	if first := AnalyzeGaps(existing).OpenLower[0]; len(got) != 1 || got[0].Suggested != first {
		t.Fatalf("got %+v, want one clash that suggests %q", got, first)
	}
}

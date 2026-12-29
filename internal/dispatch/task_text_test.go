package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestTaskCreateActionsKeepGivenBody(t *testing.T) {
	ctx := context.Background()
	disp, _ := newProjectTestDispatcher(t)
	parentID := ""
	for _, action := range []string{"task.create", "task.add_subtask"} {
		res, err := disp.Execute(ctx, action, map[string]any{"id": parentID, "title": "Summary", "body": "my exact words"})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		tk := res.Data.(domain.Record)
		if tk.StringProp("title") != "Summary" || tk.StringProp("body") != "my exact words" {
			t.Errorf("%s: title=%q body=%q", action, tk.StringProp("title"), tk.StringProp("body"))
		}
		parentID = tk.ID
	}
}

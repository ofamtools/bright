package recent

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestPickerItemsShowTheArgumentsWithoutJSON(t *testing.T) {
	entries := []domain.ActionHistoryEntry{{ID: "a", ActionID: "task.create", ArgsJSON: `{"title":"Original Task"}`, Status: "ok"}}
	items := pickerItems(entries, func(string) string { return "Create task" })
	if len(items) != 1 || items[0].Label != "✓ Create task" || !strings.HasSuffix(items[0].Detail, "title=Original Task") {
		t.Fatalf("unexpected picker item: %+v", items)
	}
}

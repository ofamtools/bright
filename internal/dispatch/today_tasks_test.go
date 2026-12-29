package dispatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestTodaySweepWritesOnlyForMarkedTasks(t *testing.T) {
	ctx, st, now := context.Background(), openSummaryTestStore(t), time.Now()
	today := now.Local().Format(domain.DateISO)
	for id, props := range map[string]map[string]any{
		"parent": {"title": "Parent", "status": "todo", "todayDate": today, "todayHistory": []string{today}},
		"open":   {"title": "Open", "status": "todo", "parentId": "parent"},
		"done":   {"title": "Done", "status": "done", "parentId": "parent"},
	} {
		if _, err := st.Create(ctx, "task", id, props); err != nil {
			t.Fatal(err)
		}
	}
	res, err := RunTodaySweep(ctx, st, now)
	if err != nil || res["todayTasksUpdated"] != 1 {
		t.Fatalf("sweep: %v, %v", res, err)
	}
	var docs []string
	for _, d := range listKind(ctx, st, "document") {
		if strings.HasPrefix(d.ID, "doc-today-") {
			docs = append(docs, d.ID)
		}
	}
	if len(docs) != 1 || docs[0] != "doc-today-parent" {
		t.Errorf("checklists %v, want only the parent's", docs)
	}
	for _, id := range []string{"open", "done"} {
		if sub, _ := st.Get(ctx, domain.Ref{Kind: "task", ID: id}); sub.StringProp("todayCheckedAt") != "" || sub.StringProp("todayProgress") != "" {
			t.Errorf("%s must get no progress: %v", id, sub.Props)
		}
	}
}

package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestInspectorShowsTodayAssignedVsCreatedModifiedBreakdown(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)
	today := todayISO()

	if _, err := st.Create(ctx, "task", "tk-today-both", map[string]any{
		"title":        "Ship Today Inspection",
		"status":       "todo",
		"todayDate":    today,
		"todayHistory": []string{today},
	}); err != nil {
		t.Fatalf("create task: %v", err)
	}

	a.SetSize(160, 42)
	a.ui.inspectorOpen = true
	a.ui.page = pageToday
	a.refreshCacheIfNeeded()

	renderInspector := func() string {
		var sink bytes.Buffer
		a.RenderFrame(&sink)
		sw, sh := a.screen.Size()
		startX := sw - 36
		var sb strings.Builder
		for y := 0; y < sh; y++ {
			for x := startX; x < sw; x++ {
				r := a.screen.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				sb.WriteRune(r)
			}
			sb.WriteByte('\n')
		}
		return sb.String()
	}

	insp := renderInspector()
	for _, want := range []string{"TODAY · " + today, "☀ Assigned · ✎ Created & Mod", "[Assigned 1] · Created/Mod 1"} {
		if !strings.Contains(insp, want) {
			t.Fatalf("Inspector on Today page missing %q:\n%s", want, insp)
		}
	}

	// Opt-out setting hides the Today breakdown section.
	_, _ = st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.TodayViewsSetting}, map[string]any{"value": false})
	a.refreshCacheIfNeeded()
	inspOff := renderInspector()
	if strings.Contains(inspOff, "☀ Assigned · ✎ Created & Mod") {
		t.Fatalf("Inspector should hide Today breakdown when ui.tasks_today_views=false:\n%s", inspOff)
	}
}

package app

import (
	"context"
	"strings"
	"testing"
)

func TestProjectCaptureItemsBadgesHookPropsAndCleansANSI(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	rec, err := h.a.store.Create(ctx, "turn", "turn-cap-1", map[string]any{
		"title":         "Hook Turn",
		"summary":       "Captured cleanly via hook",
		"captureSource": "hook",
		"touchedFiles":  []string{"internal/signals/extractor.go"},
		"response":      "\x1b[32mAll tests green.\x1b[0m\n──────────\n❯ \n? for shortcuts\n",
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}

	items := h.a.captureItemsForRecord(rec)
	byProp := map[string]struct{ badge, label, detail string }{}
	for _, it := range items {
		parts := strings.Split(it.ID, ":")
		if len(parts) == 4 && parts[0] == "prop" {
			byProp[parts[3]] = struct{ badge, label, detail string }{it.Badge, it.Label, it.Detail}
		}
	}

	if got := byProp["touchedFiles"].badge; got != "FILES" {
		t.Errorf("touchedFiles badge = %q, want FILES", got)
	}
	if got := byProp["summary"].badge; got != "SUM" {
		t.Errorf("summary badge = %q, want SUM", got)
	}
	if got := byProp["captureSource"].badge; got != "SRC" {
		t.Errorf("captureSource badge = %q, want SRC", got)
	}
	resp := byProp["response"]
	if strings.Contains(resp.detail, "\x1b[") || strings.Contains(resp.detail, "for shortcuts") || strings.Contains(resp.detail, "❯") {
		t.Errorf("response preview leaked ANSI or prompt chrome: %q", resp.detail)
	}
	if !strings.Contains(resp.detail, "All tests green.") {
		t.Errorf("response preview missing cleaned text: %q", resp.detail)
	}
}

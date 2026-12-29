package branchquiet

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestCheckReportsPaneIDAndBlocksActiveTurn(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	shell := domain.Record{ID: "pane-shell-1", Kind: "pane", Props: map[string]any{"title": "My shell", "harness": "shell"}}
	if _, err := Check(ctx, st, nil, []domain.Record{shell}, "", "/tmp/wt"); err == nil || !strings.Contains(err.Error(), "pane-shell-1") || !strings.Contains(err.Error(), "My shell") {
		t.Fatalf("expected shell block with pane ID and title, got: %v", err)
	}
	agent := domain.Record{ID: "pane-agent-1", Kind: "pane", Props: map[string]any{"title": "Writer", "harness": "claude"}}
	if _, err := st.Create(ctx, "turn", "t1", map[string]any{"paneId": "pane-agent-1", "status": "working"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(ctx, st, nil, []domain.Record{agent}, "", "/tmp/wt"); err == nil || !strings.Contains(err.Error(), "pane-agent-1") || !strings.Contains(err.Error(), "Writer") {
		t.Fatalf("expected busy agent block with pane ID and title, got: %v", err)
	}
}

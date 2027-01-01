package redispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func TestBuildSpawnPromptOptionalCustomizableOnDone(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	// 1. Default task with no repo queue or overrides: neutral prompt, no hardcoded mabu queue add.
	tk, err := st.Create(ctx, "task", "tk-neutral", map[string]any{"title": "Neutral task", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	prompt, _, _ := BuildSpawnPrompt(ctx, st, tk, []domain.Record{tk}, mux.PaneInfo{}, false, "", nil)
	if strings.Contains(prompt, "mabu queue add") {
		t.Fatalf("neutral task prompt must not hardcode mabu queue add:\n%s", prompt)
	}
	if strings.Contains(prompt, "When done:") {
		t.Fatalf("neutral task prompt must omit When done when unconfigured:\n%s", prompt)
	}

	// 2. Task with custom onDone guidance includes When done line.
	tkCustom, _ := st.Patch(ctx, tk.Ref(), map[string]any{"onDone": "Open a draft PR and ping @owner."})
	prompt, _, _ = BuildSpawnPrompt(ctx, st, tkCustom, []domain.Record{tkCustom}, mux.PaneInfo{}, false, "", nil)
	if !strings.Contains(prompt, "When done: Open a draft PR and ping @owner.") {
		t.Fatalf("expected custom When done guidance in spawn prompt:\n%s", prompt)
	}

	// 3. Task suppressing global default omits When done line.
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "agent.on_done_default"}, "value", "Global fallback")
	tkSup, _ := st.Patch(ctx, tk.Ref(), map[string]any{"onDone": "none"})
	prompt, _, _ = BuildSpawnPrompt(ctx, st, tkSup, []domain.Record{tkSup}, mux.PaneInfo{}, false, "", nil)
	if strings.Contains(prompt, "Global fallback") || strings.Contains(prompt, "When done:") {
		t.Fatalf("expected suppressed task to omit When done:\n%s", prompt)
	}
}

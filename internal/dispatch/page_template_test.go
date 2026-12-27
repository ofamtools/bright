package dispatch_test

import (
	"context"
	"testing"
)

func TestPageTemplateCyclesAndRefusesUnknownOnes(t *testing.T) {
	ctx := context.Background()
	st, _, disp := newGateway(t, nil)
	mustCreate(t, st, "page", "plan", map[string]any{"title": "Plan", "body": "# A"})
	for _, want := range []string{"nav", "stack"} {
		if _, err := disp.Execute(ctx, "page.cycle_template", map[string]any{"id": "plan"}); err != nil || prop(t, st, "page", "plan", "template") != want {
			t.Fatalf("template = %q, %v; want %q", prop(t, st, "page", "plan", "template"), err, want)
		}
	}
	if _, err := disp.Execute(ctx, "page.cycle_template", map[string]any{"id": "plan", "template": "grid"}); err == nil {
		t.Error("an unknown template must be refused")
	}
}

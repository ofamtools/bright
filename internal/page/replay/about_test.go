package replay

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorAboutInEditorAndUnconfiguredPlayer(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "steps.json")
	if err := os.WriteFile(file, []byte(`{"steps":[{"id":"s1","title":"Plan","prompt":"Draft the plan"},{"id":"s2","title":"Verify","prompt":"Run vet"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	p, _ := newTestPage(t)
	snap := stubSnapshot{}
	p.Do(page.Settle{W: 110, H: 30}, snap)

	// Unconfigured player -> About card.
	if f := p.Facts(snap); f.HasFocused || f.About == nil || f.About.Title != "Replay Player" {
		t.Fatalf("empty player Facts = HasFocused:%v About:%+v", f.HasFocused, f.About)
	}

	// Load checklist and enter editor mode -> About card for focused step.
	p.Do(page.ReplayConfigured{File: file, PaneID: "pane-1"}, snap)
	p.Do(ToggleEditor(), snap)
	fe := p.Facts(snap)
	if fe.HasFocused {
		t.Fatalf("editor mode should expose step About card, got Focused=%+v", fe.Focused)
	}
	if fe.About == nil || fe.About.Title != "Plan" || !strings.Contains(fe.About.Line, "Step 1 of 2") {
		t.Fatalf("editor step 1 About = %+v", fe.About)
	}

	// Move to step 2 -> About updates to step 2.
	p.Do(page.Select{Index: 1}, snap)
	fe2 := p.Facts(snap)
	if fe2.About == nil || fe2.About.Title != "Verify" || !strings.Contains(fe2.About.Line, "Step 2 of 2") {
		t.Fatalf("editor step 2 About = %+v", fe2.About)
	}
}

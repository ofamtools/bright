package basekeys

import (
	"testing"

	"ofam.dev/mabuchii/internal/page/sandbox/audit"
)

func TestBuildBucketsStripsMinorModesAndExposesFreeAndClaimed(t *testing.T) {
	all := []audit.Binding{
		{ID: "bind.j", Key: "j", Mode: "normal", Action: "ui.motion", Enabled: true, Builtin: true},
		{ID: "bind.G", Key: "G", Mode: "normal", Action: "ui.motion", Enabled: true, Builtin: true},
		{ID: "bind.cd", Key: "ctrl+d", Mode: "normal", Action: "ui.motion", Enabled: true, Builtin: true},
		{ID: "bind.a1", Key: "alt+1", Mode: "global", Action: "ui.page.place", Enabled: true, Builtin: true},
		{ID: "bind.gq", Key: "g q", Mode: "normal", Action: "ui.page.goto", Enabled: true, Builtin: true},
		{ID: "bind.minor", Key: "q", Mode: "minor.task", Action: "task.archive", Enabled: true, Builtin: true},
	}

	bks := BuildBuckets(all)
	if len(bks) != 6 {
		t.Fatalf("expected 6 buckets (All + 5 modifiers), got %d", len(bks))
	}
	// Minor mode binding on "q" must NOT claim base key "q".
	_, freeRows := Filter(nil, all, 1, 1, "q")
	foundQ := false
	for _, r := range freeRows {
		if r.Key == "q" && r.Free {
			foundQ = true
		}
	}
	if !foundQ {
		t.Fatalf("expected 'q' to remain FREE in pure base keymap when only bound in minor.task")
	}
	// Chord bucket contains "g q".
	_, chords := Filter(nil, all, 5, 0, "g q")
	if len(chords) != 1 || chords[0].Key != "g q" || chords[0].Prefix != "g" {
		t.Fatalf("expected chord 'g q' in chord bucket, got %+v", chords)
	}
}

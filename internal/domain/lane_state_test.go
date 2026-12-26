package domain

import "testing"

func TestLaneStateSemanticsAndDoneVsMerged(t *testing.T) {
	done := ParseLaneState("done")
	if !done.WorkDone() || done.Merged() {
		t.Fatalf("done must be WorkDone=true, Merged=false; got workDone=%v merged=%v", done.WorkDone(), done.Merged())
	}
	if done.Open() || done.Active() || done.Running() || done.Attention() {
		t.Fatalf("done unexpected flags: open=%v active=%v running=%v attention=%v", done.Open(), done.Active(), done.Running(), done.Attention())
	}
	if done.Rank() != 4 || done.Glyph() != "✓" || done.ColorToken() != "emerald" {
		t.Fatalf("done metadata = rank:%d glyph:%q color:%q", done.Rank(), done.Glyph(), done.ColorToken())
	}
	if done.ArchiveSatisfied(false) || done.ArchiveSatisfied(true) {
		t.Fatal("done must NEVER satisfy ArchiveSatisfied under either policy")
	}

	merged := ParseLaneState("  MERGED ")
	if merged.Raw() != "  MERGED " || merged.String() != "merged" {
		t.Fatalf("merged raw=%q canonical=%q", merged.Raw(), merged.String())
	}
	if !merged.WorkDone() || !merged.Merged() {
		t.Fatalf("merged must be WorkDone=true, Merged=true; got workDone=%v merged=%v", merged.WorkDone(), merged.Merged())
	}
	if merged.Rank() != 5 || merged.Rank() <= done.Rank() {
		t.Fatalf("merged rank (%d) must be 5 and follow done (%d)", merged.Rank(), done.Rank())
	}
	if merged.Glyph() != "⎇" || merged.ColorToken() != "teal" {
		t.Fatalf("merged visuals = glyph:%q color:%q", merged.Glyph(), merged.ColorToken())
	}
	if !merged.ArchiveSatisfied(false) || !merged.ArchiveSatisfied(true) {
		t.Fatal("merged must satisfy ArchiveSatisfied")
	}

	cancelled := ParseLaneState("canceled")
	if cancelled.String() != "cancelled" || !cancelled.Cancelled() {
		t.Fatalf("canceled alias did not canonicalize: %+v", cancelled)
	}
	if cancelled.ArchiveSatisfied(false) {
		t.Fatal("cancelled must not satisfy strict archive policy")
	}
	if !cancelled.ArchiveSatisfied(true) {
		t.Fatal("cancelled must satisfy archive policy when allowCancelled=true")
	}

	// Empty defaults to planned.
	empty := ParseLaneState("")
	if empty.String() != "planned" || !empty.Open() || !empty.Active() || empty.Rank() != 2 {
		t.Fatalf("empty state = %+v", empty)
	}

	// Running aliases and attention states.
	for _, raw := range []string{"running", "working", "ACTIVE"} {
		st := ParseLaneState(raw)
		if !st.Running() || !st.Open() || !st.Active() || st.Rank() != 0 {
			t.Errorf("ParseLaneState(%q) unexpected running semantics", raw)
		}
	}
	for _, raw := range []string{"review", "blocked", "failed", "needs_input"} {
		st := ParseLaneState(raw)
		if !st.Attention() || !st.Open() || !st.Active() || st.Rank() != 1 {
			t.Errorf("ParseLaneState(%q) unexpected attention semantics", raw)
		}
	}
	parked := ParseLaneState("paused")
	if parked.String() != "parked" || parked.Open() || !parked.Active() || parked.Rank() != 3 {
		t.Errorf("paused alias unexpected: %+v", parked)
	}

	// Unknown status stays open/active with lowest display rank and is never archivable.
	unk := ParseLaneState("custom_stage")
	if !unk.Open() || !unk.Active() || unk.WorkDone() || unk.Merged() || unk.ArchiveSatisfied(true) || unk.Rank() != 7 {
		t.Errorf("unknown state unexpected: %+v", unk)
	}

	// LaneStateOf reads laneStatus first, then status fallback.
	rec := Record{Kind: "lane", ID: "l-1", Props: map[string]any{"laneStatus": "merged", "status": "running"}}
	if got := LaneStateOf(rec); !got.Merged() {
		t.Fatalf("LaneStateOf preferred status over laneStatus: %+v", got)
	}
}

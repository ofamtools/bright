package catalog

import (
	"slices"
	"testing"
)

func TestCatalogSearchAndLookup(t *testing.T) {
	cat := NewDefault()
	all := cat.All()
	if len(all) < 35 {
		t.Fatalf("expected rich built-in catalog, got %d actions", len(all))
	}
	spec, ok := cat.FindByNounVerb("pr", "review")
	if !ok || spec.ID != "pr.review" {
		t.Fatalf("expected pr.review, got %+v ok=%v", spec, ok)
	}
	hits := cat.Search("transcribe")
	if len(hits) == 0 || hits[0].ID != "video.transcribe" {
		t.Fatalf("expected video.transcribe search hit, got %+v", hits)
	}
	// Verify every minor mode has actions
	for _, mode := range []string{"minor.pr", "minor.slack_message", "minor.video", "minor.link", "minor.task", "minor.pane", "minor.turn", "minor.pipeline"} {
		if len(cat.ForMode(mode)) == 0 {
			t.Fatalf("expected actions for %s", mode)
		}
	}
}

func TestActionEffectAndExecIDs(t *testing.T) {
	c := New()
	if err := c.Register(ActionSpec{ID: "bad.effect", Effect: ActionEffect("bogus")}); err == nil {
		t.Fatal("expected Register to reject invalid ActionEffect")
	}
	specs := []ActionSpec{
		{ID: "demo.read", Effect: EffectRead},
		{ID: "demo.write"},
		{ID: "demo.ui", Surface: WindowOnly},
		{ID: "demo.exec", Effect: EffectExec},
		{ID: "demo.launch", Launch: "pane"},
		{ID: "demo.sends", Sends: true},
	}
	for _, sp := range specs {
		if err := c.Register(sp); err != nil {
			t.Fatalf("register %s: %v", sp.ID, err)
		}
	}
	if got := specs[0].EffectiveEffect(); got != EffectRead {
		t.Fatalf("demo.read EffectiveEffect = %q, want %q", got, EffectRead)
	}
	if got := specs[1].EffectiveEffect(); got != EffectWrite {
		t.Fatalf("demo.write EffectiveEffect = %q, want %q", got, EffectWrite)
	}
	if got := specs[2].EffectiveEffect(); got != EffectUI {
		t.Fatalf("demo.ui EffectiveEffect = %q, want %q", got, EffectUI)
	}
	if got := specs[4].EffectiveEffect(); got != EffectExec {
		t.Fatalf("demo.launch EffectiveEffect = %q, want %q", got, EffectExec)
	}
	if got := specs[5].EffectiveEffect(); got != EffectExec {
		t.Fatalf("demo.sends EffectiveEffect = %q, want %q", got, EffectExec)
	}
	execIDs := c.ExecActionIDs()
	for _, want := range []string{"demo.exec", "demo.launch", "demo.sends"} {
		if !slices.Contains(execIDs, want) {
			t.Errorf("ExecActionIDs missing %q (got %v)", want, execIDs)
		}
	}
	for _, omit := range []string{"demo.read", "demo.write", "demo.ui"} {
		if slices.Contains(execIDs, omit) {
			t.Errorf("ExecActionIDs unexpectedly included %q", omit)
		}
	}
}

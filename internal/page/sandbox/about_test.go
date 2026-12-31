package sandbox

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestInspectorExposesBindingRecordOrAboutCard(t *testing.T) {
	bindRec := domain.Record{
		Kind: "binding",
		ID:   "bind.custom.fa",
		Props: map[string]any{
			"key":     "F a",
			"mode":    "normal",
			"action":  "task.create",
			"label":   "Quick task",
			"enabled": true,
		},
	}
	s := fakeSnap{bindings: []domain.Record{bindRec}}

	p := New()
	p.Do(page.Settle{W: 120, H: 36}, s)

	// Bound pill in Key Boxes grid -> real binding record.
	sBound := fakeSnap{bindings: []domain.Record{bindRec}, search: "F a"}
	fBound := p.Facts(sBound)
	if !fBound.HasFocused || fBound.Focused.Kind != "binding" || fBound.Focused.ID != "bind.custom.fa" {
		t.Fatalf("bound Key Boxes pill Facts = HasFocused:%v Focused:%+v About:%+v", fBound.HasFocused, fBound.Focused, fBound.About)
	}

	// Unbound pill in Key Boxes grid -> About card describing slot.
	p.Do(page.Click{Kind: "sandbox_filter", ID: "open"}, s)
	fFree := p.Facts(s)
	if fFree.HasFocused {
		t.Fatalf("available pill should not focus a binding record, got %+v", fFree.Focused)
	}
	if fFree.About == nil || fFree.About.Title == "" || len(fFree.About.Facts) == 0 {
		t.Fatalf("available pill About = %+v, want rich About card", fFree.About)
	}

	// Capture history: empty -> About card; unbound key -> About card; bound key -> binding record.
	p.Do(OpenView("capture"), s)
	if fc := p.Facts(s); fc.HasFocused || fc.About == nil || fc.About.Title != "Key Capture" {
		t.Fatalf("empty capture Facts = HasFocused:%v About:%+v", fc.HasFocused, fc.About)
	}
	p.Do(RecordKey(KeyEvent{Name: "F z", Raw: []byte{'F', 'z'}}), s)
	p.Do(StopCapture(), s)
	if fu := p.Facts(s); fu.HasFocused || fu.About == nil || fu.About.Title != "F z" {
		t.Fatalf("unbound history Facts = HasFocused:%v About:%+v", fu.HasFocused, fu.About)
	}
	p.Do(RecordKey(KeyEvent{Name: "F a", Raw: []byte{'F', 'a'}}), s)
	if fb := p.Facts(s); !fb.HasFocused || fb.Focused.ID != "bind.custom.fa" {
		t.Fatalf("bound history Facts = HasFocused:%v Focused:%+v About:%+v", fb.HasFocused, fb.Focused, fb.About)
	}
}

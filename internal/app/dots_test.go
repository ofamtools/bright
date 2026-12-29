package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestDotStripLoading(t *testing.T) {
	strip := NewDotStrip()
	owner := domain.Ref{Kind: "task", ID: "first"}
	items := []domain.DotSpec{{Label: "target"}}
	strip.Sync(owner, items)
	strip.Step(1)
	strip.SetLoading(owner)
	if !strip.IsLoading() || strip.HasFocus() || strip.Step(1) || strip.Count() != 1 {
		t.Fatal("loading must retain the snapshot but disable interaction")
	}
	strip.SetError(owner, "offline")
	strip.SetLoading(domain.Ref{Kind: "task", ID: "second"})
	if !strip.IsLoading() || strip.Error() != "" || strip.Count() != 0 {
		t.Fatal("new owner inherited stale state")
	}
	strip.Sync(owner, items)
	if strip.IsLoading() || !strip.Step(1) || !strip.HasFocus() {
		t.Fatal("sync did not restore interaction")
	}
}

package optimistic

import (
	"errors"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

var at = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

func task(props map[string]any) domain.Record {
	return domain.Record{Kind: "task", ID: "t1", Props: props, CreatedAt: at.Add(-time.Hour), UpdatedAt: at.Add(-time.Hour)}
}

func TestWriteIsShownUntilTheSnapshotHasIt(t *testing.T) {
	var o OptimisticOverlay
	saved := task(map[string]any{"title": "One", "status": "todo"})
	op := o.Begin(Setting(saved, map[string]any{"status": "done", "starred": true}), 4, at)
	shown := o.Apply(saved)
	if !shown.BoolProp("starred") || shown.StringProp("completedAt") != "2026-12-30T12:00:00Z" || !shown.UpdatedAt.Equal(at) {
		t.Errorf("shown: %+v", shown)
	}
	if saved.BoolProp("starred") {
		t.Error("the record of the snapshot was written to")
	}
	o.Drawn()
	if got := o.List()[0].Phase(); got != OptimisticRendered {
		t.Errorf("after a frame it is %v", got)
	}
	o.CatchUp(9) // nobody said yet that it is saved
	o.Settle(Committed(op.ID(), 12))
	if o.CatchUp(11); len(o.List()) != 1 {
		t.Error("it went before the snapshot had it")
	}
	before := o.Revision()
	if o.CatchUp(12); len(o.List()) != 0 || o.Revision() == before {
		t.Error("it stayed though the snapshot has it")
	}
}

func TestFailedWriteIsTakenBackAndCanBeTriedAgain(t *testing.T) {
	var o OptimisticOverlay
	saved := task(map[string]any{"title": "One"})
	first := o.Begin(Setting(saved, map[string]any{"starred": true}), 1, at).ID()
	o.Begin(Setting(o.Apply(saved), map[string]any{"pinned": true}), 1, at)
	if failed := o.Settle(Refused(first, errors.New("disk full"))); failed == nil || failed.Err() == nil {
		t.Fatal("nobody hears that it failed")
	}
	if got := o.Apply(saved); got.BoolProp("starred") || !got.BoolProp("pinned") {
		t.Errorf("shown: %v", got.Props)
	}
	again, ok := o.Retry(first, func(domain.Ref) (domain.Record, bool) { return saved, true }, 2, at)
	if !ok || !o.Apply(saved).BoolProp("starred") || len(o.List()) != 2 {
		t.Fatalf("not tried again: %v", o.List())
	}
	o.Dismiss(again.ID())
	if len(o.List()) != 2 {
		t.Error("an open write was dismissed")
	}
}

func TestConflicts(t *testing.T) {
	for name, c := range map[string]struct {
		was, now, want any
		conflict       bool
	}{
		"nobody changed it":       {was: "todo", now: "todo", want: "done"},
		"somebody changed it":     {was: "todo", now: "blocked", want: "done", conflict: true},
		"somebody was quicker":    {was: "todo", now: "done", want: "done"},
		"1 is 1.0":                {was: 1, now: 1.0, want: 2},
		"numbers within a list":   {was: []any{1, 2}, now: []any{1.0, 2.0}, want: nil},
		"another number":          {was: 1, now: 3, want: 2, conflict: true},
		"large numbers":           {was: int64(9007199254740993), now: int64(9007199254740992), want: 1, conflict: true},
		"not there and off":       {was: nil, now: false, want: true},
		"on is not the same as 1": {was: true, now: 1, want: false, conflict: true},
	} {
		var o OptimisticOverlay
		req := o.Begin(Setting(task(map[string]any{"p": c.was}), map[string]any{"p": c.want}), 1, at).Request()
		if got := len(req.Conflicts(task(map[string]any{"p": c.now}), Same)) > 0; got != c.conflict {
			t.Errorf("%s: conflict is %v", name, got)
		}
	}
}

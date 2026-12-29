// Package dailyat is about schedules that run once a day at a local wall-clock time.
package dailyat

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Next computes the next occurrence of local wall-clock HH:MM strictly after now, in UTC.
func Next(atTime string, now time.Time) (time.Time, bool) {
	hStr, mStr, ok := strings.Cut(strings.TrimSpace(atTime), ":")
	h, e1 := strconv.Atoi(hStr)
	m, e2 := strconv.Atoi(mStr)
	if !ok || e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return time.Time{}, false
	}
	loc := now.Local()
	cand := time.Date(loc.Year(), loc.Month(), loc.Day(), h, m, 0, 0, loc.Location())
	if !cand.After(loc) {
		cand = time.Date(loc.Year(), loc.Month(), loc.Day()+1, h, m, 0, 0, loc.Location())
	}
	return cand.UTC(), true
}

// FirstRun is when a schedule runs next: at atTime, or without one after everySeconds (300 if that is not set).
func FirstRun(atTime string, everySeconds int, now time.Time) (time.Time, error) {
	if at := strings.TrimSpace(atTime); at != "" {
		if t, ok := Next(at, now); ok {
			return t, nil
		}
		return time.Time{}, fmt.Errorf("invalid atTime %q (expected HH:MM)", at)
	}
	return now.UTC().Add(time.Duration(cmp.Or(max(0, everySeconds), 300)) * time.Second), nil
}

// Is reports whether t is a run of atTime on its day. It asks Next, because on the
// day that the clocks change the run can be at another time than atTime says.
func Is(atTime string, t time.Time) bool {
	next, ok := Next(atTime, t.Add(-time.Second))
	return ok && next.Equal(t)
}

// FollowSetting keeps atTime of a schedule and the setting that atTimeSetting names the same.
// atTimeSynced is the time that both had last, so it shows which of the two was changed: that one
// counts, and the setting if both were.
func FollowSetting(ctx context.Context, st *store.Store, sc domain.Record, now time.Time) domain.Record {
	id := strings.TrimSpace(sc.StringProp("atTimeSetting"))
	if id == "" {
		return sc
	}
	setting, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return sc
	}
	at, want, synced := strings.TrimSpace(sc.StringProp("atTime")), strings.TrimSpace(setting.StringProp("value")), sc.StringProp("atTimeSynced")
	if at == want && want == synced {
		return sc
	}
	settingChanged := want != synced
	if settingChanged {
		at = want
	}
	if _, ok := Next(at, now); !ok {
		return sc
	}
	if !settingChanged {
		if _, err := st.SetProperty(ctx, setting.Ref(), "value", at); err != nil {
			return sc
		}
	}
	if updated, err := st.Patch(ctx, sc.Ref(), map[string]any{"atTime": at, "atTimeSynced": at}); err == nil {
		return updated
	}
	return sc
}

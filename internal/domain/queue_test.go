package domain

import (
	"testing"
	"time"
)

func TestQueueStartsAt(t *testing.T) {
	noon := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	entry := func(state string, handedIn, ready time.Duration, more ...string) Record {
		p := map[string]any{"state": state, "handedInAt": noon.Add(handedIn).Format(time.RFC3339Nano)}
		if state == EntryReady {
			p["readyAt"] = noon.Add(ready).Format(time.RFC3339Nano)
		}
		for _, name := range more {
			p[name] = true
		}
		return Record{Props: p}
	}
	min, wait := time.Minute, map[string]any{"waitForOthers": true}
	for name, c := range map[string]struct {
		queue   map[string]any
		entries []Record
		at      time.Duration
		never   bool
	}{
		"pause after the last hand-in":    {entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 90*time.Second, 0)}, at: 210 * time.Second},
		"ready later than the pause":      {entries: []Record{entry(EntryReady, 0, 7*min), entry(EntryGettingReady, min, 0)}, at: 7 * min},
		"longest wait":                    {entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 10*min, 0)}, at: 11 * min},
		"no longest wait":                 {queue: map[string]any{"longestSec": 0}, entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 10*min, 0)}, at: 12 * min},
		"own times":                       {queue: map[string]any{"pauseSec": 5, "longestSec": 7}, entries: []Record{entry(EntryReady, 0, time.Second)}, at: 5 * time.Second},
		"what left the queue counts not":  {entries: []Record{entry(EntryReady, 0, min), entry(EntryClosed, 5*min, 0), entry(EntryTaken, 5*min, 0)}, at: 2 * min},
		"nothing ready":                   {entries: []Record{entry(EntryGettingReady, 0, 0), entry(EntryWaitsForYou, 0, 0)}, never: true},
		"nothing ready at once":           {queue: map[string]any{"starts": QueueAtOnce}, entries: []Record{entry(EntryGettingReady, 0, 0)}, never: true},
		"asked, but nothing is ready":     {queue: map[string]any{"startNow": true, "startNowAt": noon.Format(time.RFC3339Nano)}, entries: []Record{entry(EntryGettingReady, 0, 0)}, never: true},
		"at once":                         {queue: map[string]any{"starts": QueueAtOnce}, entries: []Record{entry(EntryReady, 0, min)}, at: min},
		"by key":                          {queue: map[string]any{"starts": QueueByKey}, entries: []Record{entry(EntryReady, 0, min)}, never: true},
		"by key, asked":                   {queue: map[string]any{"starts": QueueByKey, "startNow": true, "startNowAt": noon.Add(3 * min).Format(time.RFC3339Nano)}, entries: []Record{entry(EntryReady, 0, min, "goesAlong")}, at: 3 * min},
		"held":                            {queue: map[string]any{"held": true, "startNow": true}, entries: []Record{entry(EntryReady, 0, min)}, never: true},
		"what goes along starts nothing":  {entries: []Record{entry(EntryReady, 0, min, "goesAlong")}, never: true},
		"it has no pipeline for the work": {queue: map[string]any{"runPipelineId": ""}, entries: []Record{entry(EntryReady, 0, min)}, never: true},
		"waits for what is made ready":    {queue: wait, entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 0, 0)}, at: 11 * min},
		"new ones do not move the limit":  {queue: wait, entries: []Record{entry(EntryReady, 0, min), entry(EntryReady, 0, 9*min), entry(EntryGettingReady, 9*min, 0)}, at: 11 * min},
		"waits without a limit":           {queue: map[string]any{"waitForOthers": true, "longestSec": 0}, entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 0, 0)}, never: true},
		"not for what stands still":       {queue: wait, entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 0, 0, "standsStill"), entry(EntryWaitsForYou, 0, 0)}, at: 2 * min},
		"at once waits for nothing":       {queue: map[string]any{"waitForOthers": true, "starts": QueueAtOnce}, entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 0, 0)}, at: min},
		"asked, so it does not wait":      {queue: map[string]any{"waitForOthers": true, "startNow": true, "startNowAt": noon.Add(3 * min).Format(time.RFC3339Nano)}, entries: []Record{entry(EntryReady, 0, min), entry(EntryGettingReady, 0, 0)}, at: 3 * min},
	} {
		props := map[string]any{"starts": QueueAfterPause, "runPipelineId": "dry", "waitForOthers": false}
		for k, v := range c.queue {
			props[k] = v
		}
		at, ok := QueueStartsAt(Record{Props: props}, c.entries, func(e Record) bool { return !e.BoolProp("standsStill") })
		if ok == c.never || ok && !at.Equal(noon.Add(c.at)) || !ok && !at.IsZero() {
			t.Errorf("%s: %v %v, want noon + %v", name, at, ok, c.at)
		}
	}
}

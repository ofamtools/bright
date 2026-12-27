package domain

import (
	"slices"
	"time"
)

// When a queue starts its pipeline.
const (
	QueueAtOnce     = "at_once"
	QueueAfterPause = "after_pause"
	QueueByKey      = "by_key"
)

// The states of an entry in a queue.
const (
	EntryGettingReady = "getting_ready"
	EntryReady        = "ready"
	EntryTaken        = "taken"
	EntryWaitsForYou  = "waits_for_you"
	EntryGivenBack    = "given_back"
	EntryStopped      = "stopped"
	EntryDone         = "done"
	EntryClosed       = "closed"
)

// QueueEntryStates are all of them, in the order of a normal life first.
func QueueEntryStates() []string {
	return []string{EntryGettingReady, EntryReady, EntryTaken, EntryDone, EntryWaitsForYou, EntryGivenBack, EntryStopped, EntryClosed}
}

// The pause and the longest wait of a queue that says nothing about them.
const (
	QueuePauseSec   = 120
	QueueLongestSec = 600
)

// EntryWaits is whether an entry in this state is still on its way into a run.
func EntryWaits(state string) bool {
	return state == EntryGettingReady || state == EntryReady || state == EntryWaitsForYou
}

// QueueStartsAt is when a queue starts with these entries, if nothing else comes and nothing
// of it is at work. It is false when it does not start by itself, or when nobody can say it yet because
// it waits for others without a limit. The time is zero then. entries are those of the queue, and goesOn is as for
// QueueWaitsFor.
func QueueStartsAt(queue Record, entries []Record, goesOn func(entry Record) bool) (time.Time, bool) {
	if queue.BoolProp("held") || queue.StringProp("runPipelineId") == "" {
		return time.Time{}, false
	}
	var last, first time.Time
	ready, starts := false, false
	for _, e := range entries {
		state := e.StringProp("state")
		if at := EntryTime(e, "handedInAt"); EntryWaits(state) && at.After(last) {
			last = at
		}
		if state != EntryReady {
			continue
		}
		ready = true
		if at := EntryTime(e, "readyAt"); !e.BoolProp("goesAlong") && (!starts || at.Before(first)) {
			first, starts = at, true
		}
	}
	if queue.BoolProp("startNow") && ready {
		return EntryTime(queue, "startNowAt"), true
	}
	if queue.BoolProp("startNow") || !starts {
		return time.Time{}, false
	}
	switch queue.StringProp("starts") {
	case QueueAtOnce:
		return first, true
	case QueueAfterPause:
		at, longest := last.Add(QueuePause(queue)), secondsOf(queue, "longestSec", QueueLongestSec)
		if len(QueueWaitsFor(queue, entries, goesOn)) > 0 {
			if longest <= 0 {
				return time.Time{}, false
			}
			return first.Add(longest), true
		}
		if longest > 0 && first.Add(longest).Before(at) {
			at = first.Add(longest)
		}
		if at.Before(first) {
			at = first
		}
		return at, true
	}
	return time.Time{}, false
}

// QueueWaitsFor are the entries that a queue has made ready before it starts with those that are,
// until its longest wait is over. goesOn says of one that is getting ready whether that goes on by
// itself: one that waits for a person, or stands behind something that stands still, holds up nobody.
func QueueWaitsFor(queue Record, entries []Record, goesOn func(entry Record) bool) []Record {
	if !QueueWaitsForOthers(queue) || queue.StringProp("starts") != QueueAfterPause || queue.StringProp("runPipelineId") == "" || queue.BoolProp("held") || queue.BoolProp("startNow") {
		return nil
	}
	if !slices.ContainsFunc(entries, func(e Record) bool { return e.StringProp("state") == EntryReady && !e.BoolProp("goesAlong") }) {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(entries), func(e Record) bool {
		return e.StringProp("state") != EntryGettingReady || !goesOn(e)
	})
}

// QueueWaitsForOthers is whether a queue waits for what is getting ready. One that says nothing does.
func QueueWaitsForOthers(queue Record) bool {
	return queue.StringProp("waitForOthers") == "" || queue.BoolProp("waitForOthers")
}

// QueuePause is how long nothing more may come in before a queue starts.
func QueuePause(queue Record) time.Duration { return secondsOf(queue, "pauseSec", QueuePauseSec) }

// secondsOf reads a number of seconds. 0 is a value too.
func secondsOf(rec Record, prop string, unset int) time.Duration {
	if rec.StringProp(prop) == "" {
		return time.Duration(unset) * time.Second
	}
	return time.Duration(rec.IntProp(prop)) * time.Second
}

// EntryTime reads a time that a queue or an entry keeps. It is zero when there is none.
func EntryTime(rec Record, prop string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, rec.StringProp(prop))
	return at
}

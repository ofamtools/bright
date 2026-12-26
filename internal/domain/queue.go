package domain

import "time"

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
// of it is at work. It is false when it does not start by itself. entries are those of the queue.
func QueueStartsAt(queue Record, entries []Record) (time.Time, bool) {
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
	if queue.BoolProp("startNow") {
		return EntryTime(queue, "startNowAt"), ready
	}
	switch queue.StringProp("starts") {
	case QueueAtOnce:
		return first, starts
	case QueueAfterPause:
		at := last.Add(QueuePause(queue))
		if longest := secondsOf(queue, "longestSec", QueueLongestSec); longest > 0 && first.Add(longest).Before(at) {
			at = first.Add(longest)
		}
		if at.Before(first) {
			at = first
		}
		return at, starts
	}
	return time.Time{}, false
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

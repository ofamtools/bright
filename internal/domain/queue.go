package domain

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

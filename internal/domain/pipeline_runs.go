package domain

import (
	"slices"
	"time"
)

// RunSilence is how long a run may write nothing before it counts as left behind. A run that
// was just started, or that another Mabuchii runs without the daemon, is heard of before that.
const RunSilence = 3 * time.Minute

// RunEnded is true for a run that says that it is over.
func RunEnded(run Record) bool {
	return slices.Contains([]string{"passed", "failed", "cancelled"}, run.StringProp("status"))
}

// RunLeftBehind is true for a run of a pipeline that says that it goes on, while the engine does
// not follow it and nothing has come from it for a while. followed is what the engine says.
func RunLeftBehind(run Record, followed bool, now time.Time) bool {
	return !followed && run.StringProp("pipelineId") != "" && !RunEnded(run) && now.Sub(run.UpdatedAt) > RunSilence
}

// RunsLeftBehind counts them, given the IDs of the runs that the engine follows.
func RunsLeftBehind(runs []Record, followed []string, now time.Time) int {
	n := 0
	for _, run := range runs {
		if RunLeftBehind(run, slices.Contains(followed, run.ID), now) {
			n++
		}
	}
	return n
}

// RunWaitsSince is when a run that waits for its turn began to wait, also when a restart gave it
// another record since.
func RunWaitsSince(run Record) time.Time {
	if at, err := time.Parse(time.RFC3339, run.StringProp("waitsSince")); err == nil {
		return at
	}
	return run.CreatedAt
}

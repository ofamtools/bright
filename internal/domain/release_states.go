package domain

// RecordReleasesSetting turns the records of releases on and off.
const RecordReleasesSetting = "releases.record"

// What the daemon does when it is asked for an update while a release runs.
const (
	WaitForReleaseSetting = "daemon.wait_for_release" // off: it restarts at once
	UpdatePipelineSetting = "daemon.update_pipeline"  // what it starts to update itself after the release
)

// PipelinesGroupSetting makes one row of all runs for the same version, and of those that make the same
// branch ready. Off: a row for each run.
const PipelinesGroupSetting = "ui.pipelines_group_releases"

// ReleaseQueueSetting is the queue that the alert about blocked releases looks at.
const ReleaseQueueSetting = "releases.queue"

// The properties that say in which release something went out.
const (
	RunOutIn   = "releaseId"  // of a run: the record of the release
	EntryOutIn = "releaseTag" // of an entry of a queue: the tag
)

// ReleasesPageSetting shows the tab Releases beside Pipelines.
const ReleasesPageSetting = "ui.releases_page"

// ReleaseTimingPageSetting shows the Release timing history page in navigation, picker, and pins.
const ReleaseTimingPageSetting = "ui.release_timing_page"

// ReleaseOnRecordsSetting has a task, a lane and other records say in which release their work went
// out, or why it is not out yet.
const ReleaseOnRecordsSetting = "ui.release_on_records"

// The states of a release.
const (
	ReleasePlanned = "planned"
	ReleaseAtWork  = "at_work"
	ReleaseWaits   = "waits"
	ReleaseOut     = "out"
	ReleaseGivenUp = "given_up"
)

// What became of a branch in one try of a release.
const (
	PartTaken    = "taken"
	PartWentOut  = "went_out"
	PartLeftOut  = "left_out"
	PartWentBack = "went_back"
	PartStopped  = "stopped"
)

// PartOutcomes are all of them.
func PartOutcomes() []string {
	return []string{PartTaken, PartWentOut, PartLeftOut, PartWentBack, PartStopped}
}

// ReleaseOpen is true while a release can still get another try.
func ReleaseOpen(rel Record) bool {
	state := rel.StringProp("state")
	return state != ReleaseOut && state != ReleaseGivenUp
}

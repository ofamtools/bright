package domain

// RecordReleasesSetting turns the records of releases on and off.
const RecordReleasesSetting = "releases.record"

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

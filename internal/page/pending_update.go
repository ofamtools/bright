package page

// PendingChange is one changelog entry belonging to a pending release.
type PendingChange struct {
	Title string
	Text  string
}

// PendingRelease groups the pending changelog entries for one release version.
type PendingRelease struct {
	Version string
	Changes []PendingChange
}

// PendingUpdate is a pure read-only snapshot of an available Mabuchii update,
// populated asynchronously off the render thread and safe to read on every frame.
type PendingUpdate struct {
	Available        bool
	ClientOutdated   bool
	DaemonOutdated   bool
	RunningVersion   string           // running client release or commit
	InstalledVersion string           // installed binary release or commit
	DaemonVersion    string           // running daemon release or commit
	Versions         []string         // pending release tags to pull in, oldest first
	Releases         []PendingRelease // per-version change breakdown, matching Versions order
	Changes          int              // total change entries across pending releases
	Summary          string           // formatted release summary (e.g. whatsnew.Coming.Gives())
	Later            string           // daemon waiting note when an upgrade is deferred
}

// PendingUpdates is an optional Snapshot capability exposing the cached pending update state.
type PendingUpdates interface {
	PendingUpdate() PendingUpdate
}

// PendingUpdateOf returns the cached PendingUpdate from s when available.
func PendingUpdateOf(s Snapshot) PendingUpdate {
	if p, ok := s.(PendingUpdates); ok {
		return p.PendingUpdate()
	}
	return PendingUpdate{}
}

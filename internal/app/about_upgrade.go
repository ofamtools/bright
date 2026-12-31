package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/mabuchii/internal/store"
)

var _ page.PendingUpdates = pageSnapshot{}

// ErrReloadExec is returned by App.Run when a local instance upgrade requests
// an in-place binary re-exec via syscall.Exec.
type ErrReloadExec struct {
	ExePath string
	kept    []byte // where the owner is, for the new program
}

// Error implements error.
func (e *ErrReloadExec) Error() string {
	if e == nil || e.ExePath == "" {
		return "reload exec requested"
	}
	return "reload exec: " + e.ExePath
}

type aboutState struct {
	mu              sync.Mutex
	status          buildinfo.VersionStatus
	hasStatus       bool
	verSeq          uint64
	harnesses       []mux.HarnessSpec
	storeStats      store.DiskStats
	probing         bool
	probeStarted    bool
	reexecRequested bool
	reexecPath      string
	list            *whatsnew.Page  // the What's new list below the versions
	coming          []domain.Record // changes that only the installed program has
	comingOf        string          // the installed version that was asked for them
	comingErr       string
	pending         page.PendingUpdate // cached pending update snapshot, safe for every frame
	pendingKey      string             // version tuple for which pending versions/changes were resolved
	saved           savedKeys
}

func newAboutState() *aboutState { return &aboutState{list: whatsnew.Inside()} }

func (s *aboutState) savedKeys() *savedKeys { return &s.saved }

func (s *aboutState) notes() *whatsnew.Page { return s.list }

// comingChanges are the changes that the installed program told, and why it did not.
func (s *aboutState) comingChanges() (recs []domain.Record, of, why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.coming, s.comingOf, s.comingErr
}

func (s *aboutState) setComing(recs []domain.Record, of string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.coming, s.comingOf, s.comingErr = recs, of, ""
	if err != nil {
		s.comingErr = err.Error()
	}
}

func (s *aboutState) snapshot() (buildinfo.VersionStatus, []mux.HarnessSpec) {
	s.mu.Lock()
	st, ok := s.status, s.hasStatus
	harnesses := append([]mux.HarnessSpec(nil), s.harnesses...)
	s.mu.Unlock()
	if !ok {
		st = buildinfo.VersionStatus{Running: buildinfo.Current()}
	}
	return st, harnesses
}

func pendingUpdateKey(st buildinfo.VersionStatus) string {
	return fmt.Sprintf("%t|%t|%s|%s|%s|%s|%s|%s",
		st.ClientOutdated, st.DaemonOutdated,
		st.Running.Version, st.Running.Commit,
		st.Installed.Version, st.Installed.Commit,
		st.DaemonVersion, st.DaemonCommit,
	)
}

func basePendingUpdate(st buildinfo.VersionStatus) page.PendingUpdate {
	if !st.ClientOutdated && !st.DaemonOutdated {
		return page.PendingUpdate{}
	}
	return page.PendingUpdate{
		Available:        true,
		ClientOutdated:   st.ClientOutdated,
		DaemonOutdated:   st.DaemonOutdated,
		RunningVersion:   cmp.Or(st.Running.Version, st.Running.Commit),
		InstalledVersion: cmp.Or(st.Installed.Version, st.Installed.Commit),
		DaemonVersion:    cmp.Or(st.DaemonVersion, st.DaemonCommit),
		Later:            st.Later,
	}
}

func clonePendingReleases(in []page.PendingRelease) []page.PendingRelease {
	if len(in) == 0 {
		return nil
	}
	out := make([]page.PendingRelease, len(in))
	for i, r := range in {
		out[i] = page.PendingRelease{
			Version: r.Version,
			Changes: slices.Clone(r.Changes),
		}
	}
	return out
}

func (s *aboutState) syncPendingLocked(st buildinfo.VersionStatus) {
	key := pendingUpdateKey(st)
	next := basePendingUpdate(st)
	if next.Available && key == s.pendingKey {
		next.Versions = slices.Clone(s.pending.Versions)
		next.Releases = clonePendingReleases(s.pending.Releases)
		next.Changes = s.pending.Changes
		next.Summary = s.pending.Summary
	} else if !next.Available || key != s.pendingKey {
		s.pendingKey = ""
	}
	s.pending = next
}

func (s *aboutState) setPendingUpdate(key string, p page.PendingUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pendingUpdateKey(s.status) != key {
		return
	}
	p.Versions = slices.Clone(p.Versions)
	p.Releases = clonePendingReleases(p.Releases)
	s.pending = p
	s.pendingKey = key
}

func (s *aboutState) hasResolvedPending(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pendingKey == key && (s.pending.Changes > 0 || len(s.pending.Versions) > 0)
}

// pendingUpdateSnapshot returns a pure read-only copy of the cached pending update state,
// safe to read on every render frame with zero I/O or database access.
func (s *aboutState) pendingUpdateSnapshot() page.PendingUpdate {
	s.mu.Lock()
	out := s.pending
	out.Versions = slices.Clone(s.pending.Versions)
	out.Releases = clonePendingReleases(s.pending.Releases)
	s.mu.Unlock()
	return out
}

func (s *aboutState) setCache(st buildinfo.VersionStatus, harnesses []mux.HarnessSpec) {
	s.mu.Lock()
	s.status = st
	s.hasStatus = true
	s.verSeq++
	if harnesses != nil {
		s.harnesses = append([]mux.HarnessSpec(nil), harnesses...)
	}
	s.syncPendingLocked(st)
	s.mu.Unlock()
}

func (s *aboutState) statusSeq() uint64 {
	s.mu.Lock()
	seq := s.verSeq
	s.mu.Unlock()
	return seq
}

func (s *aboutState) diskStats() store.DiskStats {
	s.mu.Lock()
	ds := s.storeStats
	s.mu.Unlock()
	return ds
}

func (s *aboutState) setDiskStats(ds store.DiskStats) {
	s.mu.Lock()
	s.storeStats = ds
	s.mu.Unlock()
}

// outdated is true while a newer Mabuchii is installed than the app or the daemon that runs.
func (s *aboutState) outdated() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status.ClientOutdated || s.status.DaemonOutdated
}

// needsDaemonCheck is true while the daemon version, readiness, or upgrade notice can still change.
func (s *aboutState) needsDaemonCheck() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status.ClientOutdated || s.status.DaemonOutdated ||
		s.status.DaemonWaiting || s.status.DataNotReady != "" ||
		s.status.NotUpgraded != "" || s.status.Later != ""
}

func (s *aboutState) probeFailed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.probing && s.status.CheckErr != ""
}

func (s *aboutState) claimFirstProbe() bool {
	s.mu.Lock()
	first := !s.probeStarted
	s.probeStarted = true
	s.mu.Unlock()
	return first
}

func (s *aboutState) beginProbe() bool {
	s.mu.Lock()
	if s.probing {
		s.mu.Unlock()
		return false
	}
	s.probing = true
	s.probeStarted = true
	s.mu.Unlock()
	return true
}

func (s *aboutState) finishProbe(st buildinfo.VersionStatus, harnesses []mux.HarnessSpec) {
	s.mu.Lock()
	s.status = st
	s.hasStatus = true
	s.verSeq++
	s.harnesses = harnesses
	s.syncPendingLocked(st)
	s.probing = false
	s.mu.Unlock()
}

func (s *aboutState) requestReload(exePath string) {
	s.mu.Lock()
	s.reexecRequested = true
	s.reexecPath = exePath
	s.mu.Unlock()
}

func (s *aboutState) reloadPath() (string, bool) {
	s.mu.Lock()
	ok := s.reexecRequested && s.reexecPath != ""
	path := s.reexecPath
	s.mu.Unlock()
	if !ok {
		return "", false
	}
	return path, true
}

func (a *App) ctxBG() context.Context {
	return context.Background()
}

// ReloadExecPath reports whether a local instance upgrade has requested binary re-exec.
func (a *App) ReloadExecPath() (string, bool) {
	if a == nil || a.about == nil {
		return "", false
	}
	return a.about.reloadPath()
}

func (a *App) versionStatusSnapshot() (buildinfo.VersionStatus, []mux.HarnessSpec) {
	return a.about.snapshot()
}

func (a *App) pendingUpdateSnapshot() page.PendingUpdate {
	if a == nil || a.about == nil {
		return page.PendingUpdate{}
	}
	return a.about.pendingUpdateSnapshot()
}

func (d pageSnapshot) PendingUpdate() page.PendingUpdate {
	return d.app.pendingUpdateSnapshot()
}

func (a *App) setVersionStatusCache(st buildinfo.VersionStatus, harnesses []mux.HarnessSpec) {
	a.about.setCache(st, harnesses)
}

func (a *App) ensureVersionProbeStarted() {
	if a.about.claimFirstProbe() {
		a.refreshVersionStatusAsync()
	}
}

// refreshVersionStatusAsync is false when the versions are being asked for already.
func (a *App) refreshVersionStatusAsync() bool {
	if !a.about.beginProbe() {
		return false
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()

		st, harnesses := a.probeVersionStatus(ctx)
		if a.store != nil {
			if ds, err := a.store.DiskStats(ctx); err == nil {
				a.about.setDiskStats(ds)
			}
		}
		a.about.finishProbe(st, harnesses)
		a.markDirty()
		a.readComing(st)
		a.refreshPendingUpdate(st)
	}()
	return true
}

// refreshPendingUpdate asynchronously resolves and caches the pending release versions and
// change count for an outdated client or daemon so frames never perform disk, subprocess, or
// SQLite reads.
func (a *App) refreshPendingUpdate(st buildinfo.VersionStatus) {
	if !st.ClientOutdated && !st.DaemonOutdated {
		return
	}
	key := pendingUpdateKey(st)
	if a.about.hasResolvedPending(key) {
		return
	}
	ctx := context.Background()
	fromVer := ""
	toVer := st.Installed.BaseRelease()
	switch {
	case st.ClientOutdated:
		fromVer = st.Running.BaseRelease()
	case st.DaemonOutdated:
		fromVer = buildinfo.Info{Version: st.DaemonVersion}.BaseRelease()
		if toVer == "" {
			toVer = st.Running.BaseRelease()
		}
	}

	var coming whatsnew.Coming
	var resolvedRecs []domain.Record
	if fromVer != "" && toVer != "" && buildinfo.Newer(toVer, fromVer) {
		recs := make([]domain.Record, 0, 16)
		seenID := map[string]bool{}
		addRec := func(r domain.Record) {
			if r.ID != "" {
				if seenID[r.ID] {
					return
				}
				seenID[r.ID] = true
			}
			recs = append(recs, r)
		}
		if cachedComing, of, _ := a.about.comingChanges(); len(cachedComing) > 0 && of == toVer {
			for _, r := range cachedComing {
				addRec(r)
			}
		}
		if a.store != nil {
			if stored, err := a.store.List(ctx, domain.Query{Kind: "change"}); err == nil {
				for _, r := range stored {
					addRec(r)
				}
			}
		}
		coming = whatsnew.After(recs, fromVer, toVer)
		resolvedRecs = recs
		if coming.Changes == 0 && !st.ClientOutdated && st.DaemonOutdated {
			entryRecs := recordsFromEntries(buildinfo.ChangesAfter(fromVer))
			coming = whatsnew.After(entryRecs, fromVer, toVer)
			resolvedRecs = entryRecs
		}
		if coming.Changes == 0 && st.InstalledPath != "" {
			if entries, err := buildinfo.InstalledChanges(ctx, st.InstalledPath, fromVer); err == nil {
				entryRecs := recordsFromEntries(entries)
				coming = whatsnew.After(entryRecs, fromVer, toVer)
				resolvedRecs = entryRecs
			}
		}
	}

	p := basePendingUpdate(st)
	if coming.Changes > 0 {
		p.Versions = coming.Versions
		p.Releases = pendingReleasesFromRecords(resolvedRecs, coming.Versions)
		p.Changes = coming.Changes
		p.Summary = coming.Gives()
	} else if toVer != "" && fromVer != "" && buildinfo.Newer(toVer, fromVer) {
		p.Versions = []string{toVer}
	}
	a.about.setPendingUpdate(key, p)
	a.markDirty()
}

func recordsFromEntries(entries []buildinfo.ChangelogEntry) []domain.Record {
	var recs []domain.Record
	for _, e := range entries {
		if len(e.Details) == 0 {
			recs = append(recs, domain.Record{
				Kind: "change",
				ID:   domain.ChangeID(e.Version, 0),
				Props: map[string]any{
					"version": e.Version,
					"title":   buildinfo.PlainText(e.Summary),
					"release": e.Summary,
				},
			})
			continue
		}
		for i, c := range e.Details {
			recs = append(recs, domain.Record{
				Kind: "change",
				ID:   domain.ChangeID(e.Version, i),
				Props: map[string]any{
					"version": e.Version,
					"title":   buildinfo.PlainText(cmp.Or(c.Text, e.Summary)),
					"changed": c.Text,
					"release": e.Summary,
					"look":    c.Look,
					"expect":  c.Expect,
					"where":   c.Where,
				},
			})
		}
	}
	return recs
}

func pendingReleasesFromRecords(recs []domain.Record, versions []string) []page.PendingRelease {
	if len(versions) == 0 {
		return nil
	}
	byVer := make(map[string][]domain.Record, len(versions))
	for _, ver := range versions {
		byVer[ver] = nil
	}
	for _, r := range recs {
		ver := strings.TrimSpace(r.StringProp("version"))
		if _, ok := byVer[ver]; !ok {
			continue
		}
		byVer[ver] = append(byVer[ver], r)
	}
	out := make([]page.PendingRelease, 0, len(versions))
	for _, ver := range versions {
		vRecs := byVer[ver]
		slices.SortStableFunc(vRecs, func(a, b domain.Record) int {
			return cmp.Or(
				cmp.Compare(domain.ChangePlace(a.ID), domain.ChangePlace(b.ID)),
				cmp.Compare(a.ID, b.ID),
			)
		})
		var changes []page.PendingChange
		if len(vRecs) > 0 {
			changes = make([]page.PendingChange, 0, len(vRecs))
			for _, r := range vRecs {
				title := strings.TrimSpace(cmp.Or(
					r.StringProp("title"),
					buildinfo.PlainText(r.StringProp("changed")),
					r.StringProp("release"),
				))
				text := strings.TrimSpace(cmp.Or(
					r.StringProp("look"),
					r.StringProp("expect"),
					r.StringProp("text"),
					r.StringProp("body"),
					r.StringProp("where"),
				))
				if text == title {
					text = ""
				}
				changes = append(changes, page.PendingChange{Title: title, Text: text})
			}
		}
		out = append(out, page.PendingRelease{
			Version: ver,
			Changes: changes,
		})
	}
	return out
}

func (a *App) probeVersionStatus(ctx context.Context) (buildinfo.VersionStatus, []mux.HarnessSpec) {
	running := buildinfo.Current()
	st := buildinfo.VersionStatus{
		Running:   running,
		CheckedAt: time.Now().UTC(),
	}

	exePath, exeErr := buildinfo.ResolveExecutablePath()
	if exeErr == nil {
		st.InstalledPath = exePath
	}

	installed, probeErr := buildinfo.ProbeInstalledBinary(ctx, exePath)
	if probeErr != nil {
		st.CheckErr = probeErr.Error()
	} else {
		st.Installed = installed
	}

	if dc, ok := a.askableDaemon(); ok {
		if dst, serr := dc.Status(); serr == nil {
			st.DaemonRunning = true
			st.DaemonWaiting = dst.Waiting
			st.DaemonVersion = dst.Version
			st.DaemonCommit = dst.Commit
			st.DaemonPID = dst.PID
			st.DaemonUptime = dst.UptimeSec
			st.NotUpgraded = dst.NotUpgraded
			st.DataNotReady = dst.DataNotReady
			st.Later = dst.Later
		}
	} else if a.store != nil {
		dbPath := a.store.Path()
		if dbPath != "" && dbPath != ":memory:" {
			sockPath := daemon.DefaultSocketPath(dbPath)
			if dc, derr := daemon.Dial(sockPath); derr == nil {
				if dst, serr := dc.Status(); serr == nil {
					st.DaemonRunning = true
					st.DaemonWaiting = dst.Waiting
					st.DaemonVersion = dst.Version
					st.DaemonCommit = dst.Commit
					st.DaemonPID = dst.PID
					st.DaemonUptime = dst.UptimeSec
					st.NotUpgraded = dst.NotUpgraded
					st.DataNotReady = dst.DataNotReady
					st.Later = dst.Later
				}
				_ = dc.Detach()
			}
		}
	}

	if probeErr == nil {
		st.ClientOutdated, st.DaemonOutdated = buildinfo.Compare(
			running,
			st.Installed,
			st.DaemonVersion,
			st.DaemonCommit,
		)
	}

	harnesses := mux.SupportedHarnesses()
	return st, harnesses
}

func (a *App) triggerLocalUpgrade() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cached, _ := a.versionStatusSnapshot()
	exePath, err := buildinfo.ResolveExecutablePath()
	if err != nil {
		if cached.InstalledPath != "" {
			exePath = cached.InstalledPath
		} else {
			return "", err
		}
	}

	installed, probeErr := buildinfo.ProbeInstalledBinary(ctx, exePath)
	if probeErr != nil {
		if cached.Installed.Version != "" || cached.Installed.Commit != "" {
			installed = cached.Installed
		} else {
			installed = buildinfo.Current()
		}
	}

	dbPath := ""
	if a.store != nil {
		dbPath = a.store.Path()
	}
	sockPath := ""
	if dbPath != "" && dbPath != ":memory:" {
		sockPath = daemon.DefaultSocketPath(dbPath)
	}

	shouldUpgradeDaemon := false
	if dc, ok := a.mux.(*daemon.Client); ok && dc != nil {
		shouldUpgradeDaemon = true
		if dst, serr := dc.Status(); serr == nil {
			if dst.SocketPath != "" {
				sockPath = dst.SocketPath
			}
			if dst.DBPath != "" {
				dbPath = dst.DBPath
			}
		}
	} else if sockPath != "" {
		if dc, derr := daemon.Dial(sockPath); derr == nil {
			_ = dc.Detach()
			shouldUpgradeDaemon = true
		}
	}

	daemonNote := ""
	if shouldUpgradeDaemon && sockPath != "" {
		restarted, st, uerr := daemon.UpgradeIfNeeded(dbPath, sockPath, exePath, installed.Version, installed.Commit)
		if uerr != nil {
			if errors.Is(uerr, daemon.ErrLegacyDaemonHasLivePanes) {
				// Never kill live panes on a legacy daemon; still upgrade the TUI client safely!
				daemonNote = fmt.Sprintf(" · legacy daemon %s kept %d live pane(s) untouched", cmp.Or(st.Version, "older"), st.PaneCount)
			} else {
				return "", uerr
			}
		} else if restarted {
			daemonNote = fmt.Sprintf(" · daemon upgraded in-place to %s (pid=%d, %d panes preserved)", cmp.Or(st.Version, "new"), st.PID, st.PaneCount)
		} else if st.Later != "" {
			daemonNote = " · " + st.Later
		} else {
			daemonNote = fmt.Sprintf(" · daemon %s already current", cmp.Or(st.Version, "current"))
		}
		if uerr == nil && st.DataNotReady != "" {
			daemonNote += " · " + st.DataNotReady
		}
	}

	a.about.requestReload(exePath)
	a.quit.Store(true)

	verLabel := cmp.Or(installed.Version, buildinfo.Current().Version)
	msg := fmt.Sprintf("Upgrading local instance to %s (%s)%s", verLabel, exePath, daemonNote)
	a.ui.setStatus(msg, false)
	return msg, nil
}

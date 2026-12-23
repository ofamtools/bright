package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"bright/internal/buildinfo"
	"bright/internal/daemon"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/vt"
)

// ErrReloadExec is returned by App.Run when a local instance upgrade requests
// an in-place binary re-exec via syscall.Exec.
type ErrReloadExec struct {
	ExePath string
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
	harnesses       []mux.HarnessSpec
	probing         bool
	probeStarted    bool
	reexecRequested bool
	reexecPath      string
}

func newAboutState() *aboutState { return &aboutState{} }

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

func (s *aboutState) setCache(st buildinfo.VersionStatus, harnesses []mux.HarnessSpec) {
	s.mu.Lock()
	s.status = st
	s.hasStatus = true
	if harnesses != nil {
		s.harnesses = append([]mux.HarnessSpec(nil), harnesses...)
	}
	s.mu.Unlock()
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
	s.harnesses = harnesses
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

func (a *App) setVersionStatusCache(st buildinfo.VersionStatus, harnesses []mux.HarnessSpec) {
	a.about.setCache(st, harnesses)
}

func (a *App) ensureVersionProbeStarted() {
	if a.about.claimFirstProbe() {
		a.refreshVersionStatusAsync()
	}
}

func (a *App) refreshVersionStatusAsync() {
	if !a.about.beginProbe() {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()

		st, harnesses := a.probeVersionStatus(ctx)
		a.about.finishProbe(st, harnesses)
		a.markDirty()
	}()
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

	if dc, ok := a.mux.(*daemon.Client); ok && dc != nil {
		if dst, serr := dc.Status(); serr == nil {
			st.DaemonRunning = true
			st.DaemonVersion = dst.Version
			st.DaemonCommit = dst.Commit
			st.DaemonPID = dst.PID
			st.DaemonUptime = dst.UptimeSec
		}
	} else if a.store != nil {
		dbPath := a.store.Path()
		if dbPath != "" && dbPath != ":memory:" {
			sockPath := daemon.DefaultSocketPath(dbPath)
			if dc, derr := daemon.Dial(sockPath); derr == nil {
				if dst, serr := dc.Status(); serr == nil {
					st.DaemonRunning = true
					st.DaemonVersion = dst.Version
					st.DaemonCommit = dst.Commit
					st.DaemonPID = dst.PID
					st.DaemonUptime = dst.UptimeSec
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

func (a *App) hasOutdatedVersion() (buildinfo.VersionStatus, bool) {
	st, _ := a.versionStatusSnapshot()
	return st, st.ClientOutdated || st.DaemonOutdated
}

func (a *App) openAboutModal() {
	a.ui.overlay = overlayAbout
	a.ui.overlayInsert = false
	a.refreshVersionStatusAsync()
	a.setStatus("About bright · u upgrade local instance · r re-check version · esc close", false)
}

func (a *App) drawAboutModal(r render.Rect, pal render.Palette) {
	box := a.cardModalBox(r)
	a.ui.overlayRect = box

	st, harnesses := a.versionStatusSnapshot()
	running := st.Running
	if running.Name == "" {
		running = buildinfo.Current()
	}
	outdated := st.ClientOutdated || st.DaemonOutdated

	borderCol := pal.Focus
	if outdated {
		borderCol = pal.Rose
	}
	a.screen.DrawBox(box, borderCol, pal.Surface, true)

	// Distinct left accent stripe when an update is available so stale versions stand out unmistakably.
	if outdated {
		for ay := box.Y + 1; ay < box.Y+box.H-1; ay++ {
			a.screen.SetCell(box.X+1, ay, vt.Cell{Rune: '▌', FG: pal.Rose, BG: pal.Surface, Width: 1})
		}
	}

	x := box.X + 3
	iw := max(16, box.W-5)
	maxX := box.X + box.W - 2
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	// Header row: title + status badge
	hx := a.screen.DrawText(x, y, max(12, iw-24), "About "+cmp.Or(running.Name, "bright"), pal.Text, pal.Surface, vt.AttrBold) + 2
	if outdated {
		a.screen.DrawBadge(hx, y, maxX, "⚠ UPDATE AVAILABLE", pal.Bg, pal.Rose, true)
	} else if st.CheckedAt.IsZero() {
		a.screen.DrawBadge(hx, y, maxX, "◌ CHECKING…", pal.Bg, pal.Cyan, true)
	} else if st.CheckErr != "" {
		a.screen.DrawBadge(hx, y, maxX, "⚠ CHECK FAILED", pal.Bg, pal.Amber, true)
	} else {
		a.screen.DrawBadge(hx, y, maxX, "✓ UP TO DATE", pal.Bg, pal.Emerald, true)
	}
	y++

	// Prominent highlight banner when running client or daemon is behind installed binary.
	if outdated && y < footerY {
		a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Bg, pal.Amber, vt.AttrBold)
		banner := formatOutdatedBanner(st)
		a.screen.DrawTruncated(x+1, y, max(8, iw-2), banner, pal.Bg, pal.Amber, vt.AttrBold)
		y++
	} else if y < footerY {
		a.screen.DrawTruncated(x, y, iw, running.Summary, pal.TextDim, pal.Surface, 0)
		y++
	}

	if y < footerY {
		a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
		y++
	}

	// Section 1: Running Client
	if y < footerY {
		a.screen.DrawText(x, y, iw, "RUNNING CLIENT", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		verCol := pal.Text
		if st.ClientOutdated {
			verCol = pal.Amber
		}
		a.drawAboutRow(x, y, iw, "Version", fmt.Sprintf("%s  (%s)", running.Version, running.Commit), verCol, pal)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Built / Go", fmt.Sprintf("%s · %s · %s", running.BuildDate, running.Platform, running.GoVersion), pal.TextDim, pal)
		y++
	}

	// Section 2: Installed Binary
	if y < footerY {
		y++
	}
	if y < footerY {
		a.screen.DrawText(x, y, iw, "INSTALLED BINARY", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		instVal := "checking…"
		instCol := pal.Muted
		if st.CheckErr != "" {
			instVal = "probe error: " + st.CheckErr
			instCol = pal.Amber
		} else if st.Installed.Version != "" || st.Installed.Commit != "" {
			instVal = fmt.Sprintf("%s  (%s)", cmp.Or(st.Installed.Version, "unknown"), cmp.Or(st.Installed.Commit, "none"))
			if outdated {
				instCol = pal.Rose
			} else {
				instCol = pal.Emerald
			}
		}
		a.drawAboutRow(x, y, iw, "Installed", instVal, instCol, pal)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Binary Path", cmp.Or(st.InstalledPath, "(unresolved)"), pal.TextDim, pal)
		y++
	}

	// Section 3: Daemon
	if y < footerY {
		y++
	}
	if y < footerY {
		a.screen.DrawText(x, y, iw, "DAEMON", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		daemonVal := "local / not running"
		daemonCol := pal.Muted
		if st.DaemonRunning {
			daemonVal = fmt.Sprintf("running · %s (%s) · pid=%d · uptime=%s",
				cmp.Or(st.DaemonVersion, "unknown"), cmp.Or(st.DaemonCommit, "none"), st.DaemonPID, formatUptime(st.DaemonUptime))
			if st.DaemonOutdated {
				daemonCol = pal.Rose
			} else {
				daemonCol = pal.Emerald
			}
		}
		a.drawAboutRow(x, y, iw, "Status", daemonVal, daemonCol, pal)
		y++
	}

	// Section 4: Store & Catalog
	if y < footerY {
		y++
	}
	if y < footerY {
		a.screen.DrawText(x, y, iw, "STORE & CATALOG", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		dbPath := ":memory:"
		if a.store != nil && a.store.Path() != "" {
			dbPath = a.store.Path()
		}
		a.drawAboutRow(x, y, iw, "SQLite DB", dbPath, pal.TextDim, pal)
		y++
	}
	if y < footerY {
		actionsCount := 0
		if a.catalog != nil {
			actionsCount = len(a.catalog.All())
		}
		totalRecs := 0
		for _, n := range a.ui.cache.counts {
			totalRecs += n
		}
		a.drawAboutRow(x, y, iw, "Inventory", fmt.Sprintf("%d catalog actions · %d nouns · %d records",
			actionsCount, len(a.ui.cache.counts), totalRecs), pal.Text, pal)
		y++
	}

	// Section 5: Agent Harnesses (from cached async probe or store cache — zero blocking I/O!)
	if y+1 < footerY {
		y++
		a.screen.DrawText(x, y, iw, "AGENT HARNESSES", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		hx := x
		if len(harnesses) > 0 {
			for _, h := range harnesses {
				if hx >= maxX-4 {
					break
				}
				lbl := "✗ " + h.ID
				fg, bg := pal.Muted, pal.SurfaceHi
				if h.Installed {
					lbl = "✓ " + h.ID
					fg, bg = pal.Bg, pal.Emerald
				}
				hx = a.screen.DrawBadge(hx, y, maxX, lbl, fg, bg, h.Installed) + 1
			}
		} else if len(a.ui.cache.harnesses) > 0 {
			for _, h := range a.ui.cache.harnesses {
				if hx >= maxX-4 {
					break
				}
				hx = a.screen.DrawBadge(hx, y, maxX, h.ID, pal.TextDim, pal.SurfaceHi, false) + 1
			}
		} else {
			a.screen.DrawTruncated(x, y, iw, "probing installed agent harnesses…", pal.Muted, pal.Surface, vt.AttrItalic)
		}
	}

	// Footer
	a.screen.DrawTruncated(x, footerY, iw, "u / g U upgrade local instance · r re-check version · esc / q close", pal.Muted, pal.Surface, 0)
}

func (a *App) drawAboutRow(x, y, iw int, label, value string, valCol vt.Color, pal render.Palette) {
	const labelW = 14
	a.screen.DrawTruncated(x, y, labelW, label, pal.Muted, pal.Surface, 0)
	a.screen.DrawTruncated(x+labelW+1, y, max(8, iw-labelW-1), value, valCol, pal.Surface, 0)
}

func formatOutdatedBanner(st buildinfo.VersionStatus) string {
	instVer := cmp.Or(st.Installed.Version, st.Installed.Commit)
	runVer := cmp.Or(st.Running.Version, st.Running.Commit)
	switch {
	case st.ClientOutdated && st.DaemonOutdated:
		return fmt.Sprintf("⚠ UPDATE AVAILABLE · Running %s < Installed %s (client & daemon) · Press u to upgrade", runVer, instVer)
	case st.ClientOutdated:
		return fmt.Sprintf("⚠ UPDATE AVAILABLE · Running %s < Installed %s · Press u to upgrade", runVer, instVer)
	case st.DaemonOutdated:
		dVer := cmp.Or(st.DaemonVersion, st.DaemonCommit)
		return fmt.Sprintf("⚠ UPDATE AVAILABLE · Daemon %s < Installed %s · Press u to upgrade", dVer, instVer)
	default:
		return "⚠ UPDATE AVAILABLE · Press u to upgrade"
	}
}

func formatUptime(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm%ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh%dm", sec/3600, (sec%3600)/60)
}

func (a *App) handleAboutModalKey(k keymap.Key) {
	switch k.Name {
	case "esc", "q", "space":
		a.ui.overlay = overlayNone
	case "r":
		a.refreshVersionStatusAsync()
		a.setStatus("Re-checking installed bright version…", false)
	case "u":
		msg, err := a.triggerLocalUpgrade()
		if err != nil {
			a.setStatus("Upgrade failed: "+err.Error(), true)
			return
		}
		a.setStatus(msg, false)
	}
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
				return "", fmt.Errorf("upgrade daemon: %w", uerr)
			}
		} else if restarted {
			daemonNote = fmt.Sprintf(" · daemon upgraded in-place to %s (pid=%d, %d panes preserved)", cmp.Or(st.Version, "new"), st.PID, st.PaneCount)
		} else {
			daemonNote = fmt.Sprintf(" · daemon %s already current", cmp.Or(st.Version, "current"))
		}
	}

	a.about.requestReload(exePath)
	a.quit.Store(true)

	verLabel := cmp.Or(installed.Version, buildinfo.Current().Version)
	msg := fmt.Sprintf("Upgrading local instance to %s (%s)%s", verLabel, exePath, daemonNote)
	a.setStatus(msg, false)
	return msg, nil
}

package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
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
	scroll          int
	maxScroll       int
	pageH           int
}

func newAboutState() *aboutState { return &aboutState{} }

func (s *aboutState) resetScroll() {
	s.mu.Lock()
	s.scroll = 0
	s.mu.Unlock()
}

func (s *aboutState) setScrollMetrics(total, pageH int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pageH < 1 {
		pageH = 1
	}
	s.pageH = pageH
	s.maxScroll = max(0, total-pageH)
	if s.scroll > s.maxScroll {
		s.scroll = s.maxScroll
	}
	if s.scroll < 0 {
		s.scroll = 0
	}
	return s.scroll
}

func (s *aboutState) scrollBy(delta int) {
	s.mu.Lock()
	s.scroll = max(0, min(s.maxScroll, s.scroll+delta))
	s.mu.Unlock()
}

func (s *aboutState) scrollPage(dir int, half bool) {
	s.mu.Lock()
	step := max(1, s.pageH)
	if half {
		step = max(1, step/2)
	}
	s.scroll = max(0, min(s.maxScroll, s.scroll+dir*step))
	s.mu.Unlock()
}

func (s *aboutState) scrollTop() {
	s.mu.Lock()
	s.scroll = 0
	s.mu.Unlock()
}

func (s *aboutState) scrollBottom() {
	s.mu.Lock()
	s.scroll = s.maxScroll
	s.mu.Unlock()
}

func (s *aboutState) scrollPos() int {
	s.mu.Lock()
	pos := s.scroll
	s.mu.Unlock()
	return pos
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
			st.NotUpgraded = dst.NotUpgraded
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
					st.NotUpgraded = dst.NotUpgraded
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
	a.about.resetScroll()
	a.refreshVersionStatusAsync()
	a.setStatus("About bright · j/k scroll changelog · u upgrade · r re-check · esc close", false)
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

	showChangelog := a.settingBool("ui.about_changelog", true) && (footerY-y) >= 10

	// Compact runtime + daemon + inventory + harnesses summary when changelog is shown,
	// or full classic sections when ui.about_changelog is disabled or screen is very short.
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
	daemonVal := "local / not running"
	daemonCol := pal.Muted
	if st.DaemonRunning {
		daemonVal = fmt.Sprintf("running · %s (%s) · pid=%d · uptime=%s",
			cmp.Or(st.DaemonVersion, "unknown"), cmp.Or(st.DaemonCommit, "none"), st.DaemonPID, formatUptime(st.DaemonUptime))
		if st.NotUpgraded != "" {
			daemonVal = st.NotUpgraded
		}
		if st.DaemonOutdated || st.NotUpgraded != "" {
			daemonCol = pal.Rose
		} else {
			daemonCol = pal.Emerald
		}
	}
	dbPath := ":memory:"
	if a.store != nil && a.store.Path() != "" {
		dbPath = a.store.Path()
	}
	actionsCount := 0
	if a.catalog != nil {
		actionsCount = len(a.catalog.All())
	}
	totalRecs := 0
	for _, n := range a.ui.cache.counts {
		totalRecs += n
	}
	nounCount := len(a.ui.cache.counts)

	verCol := pal.Text
	if st.ClientOutdated {
		verCol = pal.Amber
	}

	if showChangelog {
		if y < footerY {
			a.drawAboutRow(x, y, iw, "Client", fmt.Sprintf("%s (%s) · %s · %s", running.Version, running.Commit, running.Platform, running.GoVersion), verCol, pal)
			y++
		}
		if y < footerY {
			a.drawAboutRow(x, y, iw, "Installed", fmt.Sprintf("%s · %s", instVal, cmp.Or(st.InstalledPath, "(unresolved)")), instCol, pal)
			y++
		}
		if y < footerY {
			a.drawAboutRow(x, y, iw, "Daemon", daemonVal, daemonCol, pal)
			y++
		}
		if y < footerY {
			a.drawAboutRow(x, y, iw, "Store", fmt.Sprintf("%s · %d actions · %d nouns · %d records", dbPath, actionsCount, nounCount, totalRecs), pal.TextDim, pal)
			y++
		}
		if y < footerY {
			a.drawAboutRow(x, y, iw, "Harnesses", "", pal.Muted, pal)
			a.drawAboutHarnesses(x+15, y, maxX, harnesses, pal)
			y++
		}
		if y < footerY {
			a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
			y++
		}
		if y < footerY {
			a.drawAboutChangelog(x, y, iw, footerY-y, running.Version, pal)
		}
		a.screen.DrawTruncated(x, footerY, iw, "j/k scroll · ctrl+d/u page · g/G top/end · u upgrade · r re-check · esc/q close", pal.Muted, pal.Surface, 0)
		return
	}

	// Classic expanded sections (when ui.about_changelog=false or short terminal).
	if y < footerY {
		a.screen.DrawText(x, y, iw, "RUNNING CLIENT", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Version", fmt.Sprintf("%s  (%s)", running.Version, running.Commit), verCol, pal)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Built / Go", fmt.Sprintf("%s · %s · %s", running.BuildDate, running.Platform, running.GoVersion), pal.TextDim, pal)
		y++
	}
	if y < footerY {
		y++
	}
	if y < footerY {
		a.screen.DrawText(x, y, iw, "INSTALLED BINARY", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Installed", instVal, instCol, pal)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Binary Path", cmp.Or(st.InstalledPath, "(unresolved)"), pal.TextDim, pal)
		y++
	}
	if y < footerY {
		y++
	}
	if y < footerY {
		a.screen.DrawText(x, y, iw, "DAEMON", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Status", daemonVal, daemonCol, pal)
		y++
	}
	if y < footerY {
		y++
	}
	if y < footerY {
		a.screen.DrawText(x, y, iw, "STORE & CATALOG", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "SQLite DB", dbPath, pal.TextDim, pal)
		y++
	}
	if y < footerY {
		a.drawAboutRow(x, y, iw, "Inventory", fmt.Sprintf("%d catalog actions · %d nouns · %d records",
			actionsCount, nounCount, totalRecs), pal.Text, pal)
		y++
	}
	if y+1 < footerY {
		y++
		a.screen.DrawText(x, y, iw, "AGENT HARNESSES", pal.Cyan, pal.Surface, vt.AttrBold)
		y++
	}
	if y < footerY {
		a.drawAboutHarnesses(x, y, maxX, harnesses, pal)
	}

	// Footer
	a.screen.DrawTruncated(x, footerY, iw, "u / g U upgrade local instance · r re-check version · esc / q close", pal.Muted, pal.Surface, 0)
}

func (a *App) drawAboutHarnesses(x, y, maxX int, harnesses []mux.HarnessSpec, pal render.Palette) {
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
		a.screen.DrawTruncated(x, y, max(8, maxX-x), "probing installed agent harnesses…", pal.Muted, pal.Surface, vt.AttrItalic)
	}
}

type aboutLogLine struct {
	version  string
	date     string
	summary  string
	text     string
	isHeader bool
	isBlank  bool
}

func buildAboutChangelogLines(entries []buildinfo.ChangelogEntry, width int) []aboutLogLine {
	var out []aboutLogLine
	bulletW := max(12, width-4)
	for i, e := range entries {
		if i > 0 {
			out = append(out, aboutLogLine{isBlank: true})
		}
		out = append(out, aboutLogLine{
			isHeader: true,
			version:  e.Version,
			date:     e.Date,
			summary:  e.Summary,
		})
		for _, item := range e.Changes {
			wrapped := wrapRichMultiline(item, bulletW)
			for wi, wl := range wrapped {
				prefix := "  • "
				if wi > 0 {
					prefix = "    "
				}
				out = append(out, aboutLogLine{text: prefix + wl})
			}
		}
	}
	return out
}

// wrapRichMultiline wraps text while preserving [[Term]], **Term**, and `code` tokens intact
// across line breaks so inline rich styling never splits a markup delimiter mid-token.
func wrapRichMultiline(text string, width int) []string {
	if width <= 0 {
		return []string{text}
	}
	if len([]rune(render.StripRichMarkup(text))) <= width && !strings.ContainsRune(text, '\n') {
		return []string{text}
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		words := splitRichTokens(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := ""
		curW := 0
		for _, w := range words {
			wVis := len([]rune(render.StripRichMarkup(w)))
			if cur == "" {
				cur = w
				curW = wVis
				continue
			}
			if curW+1+wVis <= width {
				cur += " " + w
				curW += 1 + wVis
			} else {
				out = append(out, cur)
				cur = w
				curW = wVis
			}
		}
		if cur != "" {
			out = append(out, cur)
		}
	}
	return out
}

func splitRichTokens(line string) []string {
	var out []string
	var cur strings.Builder
	inBrackets := false
	inBacktick := false
	inStars := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(line); i++ {
		if !inBacktick && !inStars && i+1 < len(line) && line[i] == '[' && line[i+1] == '[' {
			inBrackets = true
			cur.WriteString("[[")
			i++
			continue
		}
		if inBrackets && i+1 < len(line) && line[i] == ']' && line[i+1] == ']' {
			inBrackets = false
			cur.WriteString("]]")
			i++
			continue
		}
		if !inBrackets && !inBacktick && i+1 < len(line) && line[i] == '*' && line[i+1] == '*' {
			inStars = !inStars
			cur.WriteString("**")
			i++
			continue
		}
		if !inBrackets && !inStars && line[i] == '`' {
			inBacktick = !inBacktick
			cur.WriteByte('`')
			continue
		}
		if !inBrackets && !inBacktick && !inStars && (line[i] == ' ' || line[i] == '\t') {
			flush()
			continue
		}
		cur.WriteByte(line[i])
	}
	flush()
	return out
}

func (a *App) drawAboutChangelog(x, y, iw, availH int, runningVer string, pal render.Palette) {
	if availH < 2 {
		return
	}
	entries := buildinfo.Changelog()
	lines := buildAboutChangelogLines(entries, iw)
	bodyH := max(1, availH-1)
	scroll := a.about.setScrollMetrics(len(lines), bodyH)

	// Header row: section title + compact style legend + right-aligned scroll indicator.
	richTerms := a.settingBool("ui.changelog_rich_terms", true)
	hx := a.screen.DrawText(x, y, max(12, iw-20), "CHANGELOG (latest first)", pal.Cyan, pal.Surface, vt.AttrBold)
	badge := ""
	if len(lines) > 0 {
		end := min(len(lines), scroll+bodyH)
		badge = fmt.Sprintf("%d–%d / %d", scroll+1, end, len(lines))
		if scroll > 0 {
			badge = "▲ " + badge
		}
		if end < len(lines) {
			badge += " ▼"
		}
		if bx := x + iw - len([]rune(badge)); bx > x+24 {
			a.screen.DrawText(bx, y, len([]rune(badge)), badge, pal.Muted, pal.Surface, 0)
		}
	}
	if richTerms {
		legendEnd := x + iw - len([]rune(badge)) - 2
		if hx+22 < legendEnd {
			a.screen.DrawRichText(hx+2, y, legendEnd-(hx+2), "[[Term]] · `setting` · g k", pal.Muted, pal.Surface, pal)
		}
	}
	y++

	for row := 0; row < bodyH && scroll+row < len(lines); row++ {
		ln := lines[scroll+row]
		if ln.isBlank {
			continue
		}
		if ln.isHeader {
			verCol := pal.Amber
			if ln.version == runningVer {
				verCol = pal.Emerald
			}
			cx := a.screen.DrawText(x, y+row, min(10, iw), ln.version, verCol, pal.Surface, vt.AttrBold) + 1
			if ln.date != "" && cx+len(ln.date)+2 < x+iw {
				cx = a.screen.DrawText(cx, y+row, len(ln.date), ln.date, pal.Muted, pal.Surface, 0) + 2
			}
			if cx < x+iw {
				if richTerms {
					a.screen.DrawRichText(cx, y+row, x+iw-cx, ln.summary, pal.Text, pal.Surface, pal)
				} else {
					a.screen.DrawTruncated(cx, y+row, x+iw-cx, render.StripRichMarkup(ln.summary), pal.Text, pal.Surface, vt.AttrBold)
				}
			}
			continue
		}
		if richTerms {
			a.screen.DrawRichText(x, y+row, iw, ln.text, pal.TextDim, pal.Surface, pal)
		} else {
			a.screen.DrawTruncated(x, y+row, iw, render.StripRichMarkup(ln.text), pal.TextDim, pal.Surface, 0)
		}
	}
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
	case "j", "down", "ctrl+n":
		a.about.scrollBy(1)
	case "k", "up", "ctrl+p":
		a.about.scrollBy(-1)
	case "ctrl+d", "pgdn":
		a.about.scrollPage(1, true)
	case "ctrl+u", "pgup":
		a.about.scrollPage(-1, true)
	case "ctrl+f":
		a.about.scrollPage(1, false)
	case "ctrl+b":
		a.about.scrollPage(-1, false)
	case "g", "home":
		a.about.scrollTop()
	case "G", "end":
		a.about.scrollBottom()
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
				return "", uerr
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

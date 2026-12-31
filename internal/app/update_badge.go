package app

import (
	"io"
	"os"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// brandLoop is how long the colours of the name in the top row take to come around.
	brandLoop = 10 * time.Second
	// brandGap between two steps of them makes ten in a second.
	brandGap = 100 * time.Millisecond
	// brandCell is how much of the loop one cell of the name shows: over its 8 cells, three of
	// the five colours are in sight.
	brandCell = 0.05
	// watchGap is how often Mabuchii looks whether the installed program is another one.
	watchGap = 3 * time.Second
	// watchTries is how often it asks a program that does not tell its version.
	watchTries = 3
)

// brandColors are the colours of the name in the top row while there is an update.
func brandColors(pal render.Palette) []vt.Color {
	var out []vt.Color
	for _, name := range []string{"amber", "rose", "violet", "cyan", "emerald"} {
		out = append(out, pal.ResolveIndicatorColor(name))
	}
	return out
}

// brandBadge is the name in the top row as it was painted last, to paint only that again.
type brandBadge struct {
	rect  render.Rect
	cells []vt.Cell
	moves bool
	at    time.Time
}

// begin starts a frame, in which the name may not be.
func (b *brandBadge) begin() { b.moves = false }

func (b *brandBadge) painted(s *render.Screen, r render.Rect, moves bool, now time.Time) {
	b.rect, b.moves, b.at, b.cells = r, moves && r.W > 0, now, b.cells[:0]
	for i := range r.W {
		b.cells = append(b.cells, s.CellAt(r.X+i, r.Y))
	}
}

func (b *brandBadge) due(now time.Time) bool { return b.moves && now.Sub(b.at) >= brandGap }

// bare is false when something was drawn over the name since.
func (b *brandBadge) bare(s *render.Screen) bool {
	for i, c := range b.cells {
		if s.CellAt(b.rect.X+i, b.rect.Y) != c {
			return false
		}
	}
	return true
}

func (b *brandBadge) place() render.Rect { return b.rect }

// brandLook is what is behind the name w columns wide: a pure red gradient when a release
// blocker is active (never rainbow), otherwise the update gradient when an update waits.
func (a *App) brandLook(w int, pal render.Palette, now time.Time) (look render.Edge, moves bool) {
	if _, blocked := a.releaseBlocker(); blocked {
		return a.redGradientEdge(w, pal, now)
	}
	if !a.about.outdated() {
		return render.Edge{}, false
	}
	colors, turn := brandColors(pal), 0.0
	switch a.ui.settingValue(domain.UpdateBadgeSetting, domain.UpdateBadgeAnimated) {
	case domain.UpdateBadgeOff:
		return render.Edge{}, false
	case domain.UpdateBadgePlain:
		colors = colors[:1]
	case domain.UpdateBadgeGradient:
	default:
		moves, turn = true, float64(now.UnixMilli()%brandLoop.Milliseconds())/float64(brandLoop.Milliseconds())
	}
	part := min(brandCell*float64(w), 0.95)
	return render.NewLoop(colors, part, turn), moves
}

// drawBrand draws the name, and returns the column after it. A click on it opens About.
func (a *App) drawBrand(x, y, end int, pal render.Palette) int {
	next := a.screen.DrawBadge(x, y, end, a.brandIcon.Label(brandLabel), pal.Bg, pal.Accent, true)
	if next > x {
		a.brandIcon.Mark(x+1, y)
	}
	r := render.Rect{X: x, Y: y, W: next - x, H: 1}
	a.dressBrand(r, pal, time.Now())
	a.screen.AddHit(render.HitZone{Rect: r, Scope: "shell", Kind: "badge", ID: "about"})
	return next
}

// drawBrandBar draws the brand across a full-width header bar r (such as the expanded left nav)
// with an optional right-aligned trailing glyph (such as the fold icon "«"). The update or
// release-blocker red gradient paints the entire bar, and clicking anywhere left of trailW opens About.
func (a *App) drawBrandBar(r render.Rect, trail string, trailW int, brandFocused, foldFocused bool, pal render.Palette) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	baseBG, baseFG := pal.Accent, pal.Bg
	if _, blocked := a.releaseBlocker(); blocked {
		baseBG, baseFG = pal.Crimson, pal.Text
	}
	a.screen.FillRect(r, ' ', baseFG, baseBG, vt.AttrBold)
	if labelMax := r.W - trailW - 1; labelMax > 0 {
		a.screen.DrawTruncated(r.X+1, r.Y, labelMax, a.brandIcon.Label(brandLabel), baseFG, baseBG, vt.AttrBold)
		a.brandIcon.Mark(r.X+1, r.Y)
	}
	if trail != "" && r.W >= 3 {
		a.screen.DrawText(r.X+r.W-2, r.Y, 1, trail, baseFG, baseBG, vt.AttrBold)
	}
	a.dressBrand(r, pal, time.Now())
	if brandFocused {
		aboutW := max(1, r.W-trailW)
		a.screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: aboutW, H: r.H}, ' ', pal.Text, pal.FocusBg, vt.AttrBold)
		a.screen.DrawText(r.X, r.Y, 1, "▌", pal.Focus, pal.FocusBg, 0)
		if labelMax := aboutW - 1; labelMax > 0 {
			a.screen.DrawTruncated(r.X+1, r.Y, labelMax, a.brandIcon.Label(brandLabel), pal.Text, pal.FocusBg, vt.AttrBold)
		}
	}
	if foldFocused && trail != "" && r.W >= 3 {
		fx := max(r.X, r.X+r.W-3)
		fw := min(3, r.X+r.W-fx)
		a.screen.FillRect(render.Rect{X: fx, Y: r.Y, W: fw, H: r.H}, ' ', pal.Bg, pal.Focus, vt.AttrBold)
		a.screen.DrawText(r.X+r.W-2, r.Y, 1, trail, pal.Bg, pal.Focus, vt.AttrBold)
	}
	if aboutW := r.W - trailW; aboutW > 0 {
		a.screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: r.Y, W: aboutW, H: r.H}, Scope: "shell", Kind: "badge", ID: "about"})
	}
}

// dressBrand gives the name that is on the screen at r the look of an update, if there is one.
func (a *App) dressBrand(r render.Rect, pal render.Palette, now time.Time) {
	look, moves := a.brandLook(r.W, pal, now)
	if look.Shown() {
		a.screen.FillEdge(r, look, pal.Bg, pal.Text)
	}
	a.brand.painted(a.screen, r, moves, now)
}

// tickBrand moves the colours of the name on. It paints those cells and nothing else: no page
// is drawn, nothing is read, and it does not count as a frame.
func (a *App) tickBrand(w io.Writer, now time.Time) {
	if !a.brand.due(now) || !a.brand.bare(a.screen) {
		return
	}
	a.dressBrand(a.brand.place(), a.ui.currentPalette(), now)
	flushed, _, _ := a.screen.Flush(w)
	a.brandIcon.Sync(w, a.screen, flushed)
}

// programSign tells one installed program from another without running it.
type programSign struct {
	path string
	size int64
	at   time.Time
}

func signOfProgram(path string) programSign {
	info, err := os.Stat(path)
	if err != nil {
		return programSign{}
	}
	return programSign{path: path, size: info.Size(), at: info.ModTime()}
}

// updateWatch notices that another Mabuchii was installed, or that the daemon took over.
type updateWatch struct {
	mu    sync.Mutex
	find  func() (string, error)
	last  time.Time
	busy  bool
	seen  programSign
	tries int
}

func newUpdateWatch() *updateWatch { return &updateWatch{find: buildinfo.ResolveExecutablePath} }

// start is true when it is time to look again and nobody does.
func (w *updateWatch) start(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy || now.Sub(w.last) < watchGap {
		return false
	}
	w.busy, w.last = true, now
	return true
}

func (w *updateWatch) done() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy = false
}

// installed is the sign of the program that is installed now, and whether it is another one
// than last time. In the middle of an install there may be none: then nothing is new yet.
func (w *updateWatch) installed() (sign programSign, first, other bool) {
	path, err := w.find()
	if err == nil {
		sign = signOfProgram(path)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	first = w.seen == programSign{}
	return sign, first, sign != programSign{} && sign != w.seen
}

func (w *updateWatch) took(sign programSign) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seen, w.tries = sign, 0
}

// again is true a few times for a program that did not tell its version.
func (w *updateWatch) again() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tries++
	return w.tries <= watchTries
}

// watchUpdates looks every few seconds, beside the drawing, whether there is another Mabuchii.
// Only then it asks for the versions, which is what draws the window again.
func (a *App) watchUpdates(now time.Time) {
	if !a.updates.start(now) {
		return
	}
	go func() {
		defer a.updates.done()
		a.lookForUpdate()
	}()
}

func (a *App) lookForUpdate() {
	sign, first, other := a.updates.installed()
	switch {
	case first:
		a.ensureVersionProbeStarted()
		a.updates.took(sign)
	case other:
		if a.refreshVersionStatusAsync() {
			a.updates.took(sign)
		}
	case a.daemonChanged(), a.about.probeFailed() && a.updates.again():
		a.refreshVersionStatusAsync()
	}
}

// daemonStatus is what the daemon that holds the panes says of itself.
type daemonStatus interface {
	Status() (daemon.Status, error)
}

func (a *App) askableDaemon() (daemonStatus, bool) {
	if c, ok := a.mux.(*daemon.Client); ok && c == nil {
		return nil, false
	}
	d, ok := a.mux.(daemonStatus)
	return d, ok
}

// daemonChanged asks the daemon while an update waits or while a daemon readiness/upgrade notice
// is cached and may clear once the daemon finishes opening its data or upgrading.
func (a *App) daemonChanged() bool {
	d, ok := a.askableDaemon()
	if !ok || !a.about.needsDaemonCheck() {
		return false
	}
	now, err := d.Status()
	if err != nil {
		return false
	}
	st, _ := a.versionStatusSnapshot()
	return now.Version != st.DaemonVersion ||
		now.Commit != st.DaemonCommit ||
		now.Later != st.Later ||
		now.Waiting != st.DaemonWaiting ||
		now.DataNotReady != st.DataNotReady ||
		now.NotUpgraded != st.NotUpgraded
}

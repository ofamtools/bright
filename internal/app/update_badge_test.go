package app

import (
	"bytes"
	"context"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func (u *hubUI) outdated(client, daemon bool) {
	u.a.setVersionStatusCache(buildinfo.VersionStatus{ClientOutdated: client, DaemonOutdated: daemon}, nil)
}

func (u *hubUI) cells(r render.Rect) (out []vt.Cell) {
	for i := range r.W {
		out = append(out, u.a.screen.CellAt(r.X+i, r.Y))
	}
	return out
}

func backgrounds(cells []vt.Cell) int {
	seen := map[vt.Color]bool{}
	for _, c := range cells {
		seen[c.BG] = true
	}
	return len(seen)
}

func text(cells []vt.Cell) (s string) {
	for _, c := range cells {
		if c.Rune != 0 {
			s += string(c.Rune)
		}
	}
	return s
}

func TestTheNameShowsAnUpdateInEveryLayout(t *testing.T) {
	for _, layout := range []struct {
		name  string
		open  func() *pageTabsUI
		label string
	}{
		{"top", func() *pageTabsUI { return newPageTabsUI(t, 160) }, " 🏮 mabuchii "},
		{"own order at the top", func() *pageTabsUI {
			u := newPageTabsUI(t, 160)
			u.set("setting", domain.PageOrderSetting, "value", "tasks\nfeed\nfocus")
			if u.screen(); !u.a.ownTopBar() {
				t.Fatal("the pages have no order of their own")
			}
			return u
		}, " 🏮 mabuchii "},
		{"side", func() *pageTabsUI { return newSideTabsUI(t, 160, 40) }, " 🏮 mabuchii       « "},
		{"side, folded", func() *pageTabsUI {
			u := newSideTabsUI(t, 160, 40)
			if err := u.a.runAction("ui.tabs.fold", nil); err != nil {
				t.Fatal(err)
			}
			return u
		}, "🏮"},
	} {
		t.Run(layout.name, func(t *testing.T) {
			u := layout.open()
			u.screen()
			r := u.a.brand.place()
			calm := u.cells(r)
			if text(calm) != layout.label || backgrounds(calm) != 1 {
				t.Fatalf("without an update: %q in %d colours", text(calm), backgrounds(calm))
			}
			for _, of := range [][2]bool{{true, false}, {false, true}} {
				u.outdated(of[0], of[1])
				u.screen()
				if got := u.cells(u.a.brand.place()); u.a.brand.place() != r || text(got) != layout.label || backgrounds(got) != r.W {
					t.Fatalf("with an update (app, daemon) %v: %q in %d colours", of, text(got), backgrounds(got))
				}
			}
			u.outdated(false, false)
			u.screen()
			if got := u.cells(r); backgrounds(got) != 1 || got[0].BG != calm[0].BG {
				t.Fatal("after the update the name looks as before")
			}
		})
	}
}

func TestTheNameFollowsItsSetting(t *testing.T) {
	u := newPageTabsUI(t, 160)
	u.outdated(true, false)
	pal := u.a.ui.currentPalette()
	brandW := render.StringWidth(brandLabel) + 2
	for _, want := range []struct {
		value  string
		colors int
		first  vt.Color
		moves  bool
	}{
		{domain.UpdateBadgeAnimated, brandW, vt.ColorDefault, true},
		{domain.UpdateBadgeGradient, brandW, pal.Amber, false},
		{domain.UpdateBadgePlain, 1, pal.Amber, false},
		{domain.UpdateBadgeOff, 1, pal.Accent, false},
	} {
		u.set("setting", domain.UpdateBadgeSetting, "value", want.value)
		u.screen()
		got := u.cells(u.a.brand.place())
		if backgrounds(got) != want.colors || want.first != vt.ColorDefault && got[0].BG != want.first {
			t.Errorf("%s: %d colours, first %v", want.value, backgrounds(got), got[0].BG)
		}
		if moves := u.a.brand.due(time.Now().Add(time.Minute)); moves != want.moves {
			t.Errorf("%s: moves %v", want.value, moves)
		}
	}
}

func TestTheNameMovesByItself(t *testing.T) {
	u := newPageTabsUI(t, 160)
	u.outdated(true, false)
	u.screen()
	r, frames, took := u.a.brand.place(), u.a.ui.frameCount, u.a.ui.lastFrameUs
	w, h := u.a.screen.Size()
	all := func() (out []vt.Cell) {
		for y := range h {
			out = append(out, u.cells(render.Rect{Y: y, W: w, H: 1})...)
		}
		return out
	}
	now, before := time.Now(), all()
	var out bytes.Buffer
	for range 20 {
		now = now.Add(brandGap)
		out.Reset()
		u.a.tickBrand(&out, now)
		if out.Len() == 0 || out.Len() > 600 {
			t.Fatalf("a step writes %d bytes", out.Len())
		}
		after := all()
		for i := range after {
			if inside := i >= r.X && i < r.X+r.W; !inside && after[i] != before[i] {
				t.Fatalf("a step changed the cell %d,%d", i%w, i/w)
			}
		}
		if after[r.X].BG == before[r.X].BG {
			t.Fatal("a step changes the colours")
		}
		before = after
	}
	if u.a.ui.frameCount != frames || u.a.ui.lastFrameUs != took {
		t.Fatal("a step is not a frame, and draws no page")
	}

	quiet := func(why string) {
		t.Helper()
		out.Reset()
		now = now.Add(time.Minute)
		if u.a.tickBrand(&out, now); out.Len() > 0 {
			t.Fatalf("%s: a step wrote %q", why, out.String())
		}
	}
	u.a.screen.DrawText(r.X, 0, 3, "abc", vt.ColorDefault, vt.ColorDefault, 0)
	quiet("something is over the name")
	u.outdated(false, false)
	u.screen()
	quiet("the update is gone")
}

func TestTheNameIsReadableAllAroundTheLoop(t *testing.T) {
	u := newPageTabsUI(t, 160)
	themes, err := u.st.List(context.Background(), domain.Query{Kind: "theme"})
	if err != nil || len(themes) < 3 {
		t.Fatalf("%d themes, %v", len(themes), err)
	}
	light := func(c vt.Color) float64 {
		part := func(v uint8) float64 { return math.Pow(float64(v)/255, 2.2) }
		r, g, b := c.Components()
		return 0.2126*part(r) + 0.7152*part(g) + 0.0722*part(b)
	}
	u.outdated(true, false)
	for _, theme := range themes {
		pal, least := render.PaletteFromRecord(theme), 99.0
		w := render.StringWidth(brandLabel) + 2
		s := render.NewScreen(w, 1)
		for at := time.UnixMilli(0); at.Before(time.UnixMilli(brandLoop.Milliseconds())); at = at.Add(20 * time.Millisecond) {
			look, _ := u.a.brandLook(w, pal, at)
			s.DrawBadge(0, 0, w, brandLabel, pal.Bg, pal.Accent, true)
			s.FillEdge(render.Rect{W: w, H: 1}, look, pal.Bg, pal.Text)
			for x := range w {
				c := s.CellAt(x, 0)
				if c.BG == pal.Focus || c.BG == pal.FocusBg {
					t.Errorf("%s: the colour of the focus is in the name", theme.ID)
				}
				a, b := light(c.FG), light(c.BG)
				least = min(least, (max(a, b)+0.05)/(min(a, b)+0.05))
			}
		}
		if t.Logf("%s: contrast at least %.1f", theme.ID, least); least < 4.5 {
			t.Errorf("%s: the name has a contrast of %.1f", theme.ID, least)
		}
	}
}

func TestAClickOnTheNameOpensAbout(t *testing.T) {
	for _, u := range []*pageTabsUI{newPageTabsUI(t, 160), newSideTabsUI(t, 160, 40)} {
		u.screen()
		r := u.a.brand.place()
		u.a.handleLeftClick(r.X+2, r.Y)
		if u.a.ui.currentOverlay() != overlayAbout {
			t.Fatalf("a click opened %v", u.a.ui.currentOverlay())
		}
	}
}

// oldDaemon is a daemon that reports controllable status fields.
type oldDaemon struct {
	mux.Backend
	status atomic.Value
}

func (d *oldDaemon) setVersion(v string) {
	st, _ := d.status.Load().(daemon.Status)
	st.Version = v
	d.status.Store(st)
}

func (d *oldDaemon) setStatus(st daemon.Status) {
	d.status.Store(st)
}

func (d *oldDaemon) Status() (daemon.Status, error) {
	st, _ := d.status.Load().(daemon.Status)
	return st, nil
}

func TestAnotherInstalledProgramIsNoticedOnce(t *testing.T) {
	u := newPageTabsUI(t, 160)
	d := &oldDaemon{Backend: u.a.mux}
	d.setVersion("v9.0.1")
	u.a.mux = d
	running := buildinfo.Version
	buildinfo.Version = "v9.0.1"
	t.Cleanup(func() { buildinfo.Version = running })

	program := filepath.Join(t.TempDir(), "bright")
	install := func(content string) {
		if err := os.WriteFile(program+".new", []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(program+".new", program); err != nil {
			t.Fatal(err)
		}
	}
	install("one")
	u.a.updates.find = func() (string, error) { return program, nil }
	var probes atomic.Int32
	installed := "v9.0.1"
	t.Cleanup(buildinfo.SetProbeHook(func(context.Context, string) (buildinfo.Info, error) {
		probes.Add(1)
		return buildinfo.Info{Version: installed}, nil
	}))
	look := func(times int) {
		t.Helper()
		for range times {
			u.a.lookForUpdate()
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
				u.a.about.mu.Lock()
				asking := u.a.about.probing
				u.a.about.mu.Unlock()
				if !asking {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the versions never came")
				}
			}
		}
	}
	look(4)
	if n := probes.Load(); n != 1 || u.a.about.outdated() {
		t.Fatalf("one probe at the start and no update: %d probes", n)
	}
	installed = "v9.0.2"
	install("another")
	look(4)
	if n := probes.Load(); n != 2 || !u.a.about.outdated() {
		t.Fatalf("the new program is asked once: %d probes", n)
	}
	d.setVersion("v9.0.2")
	look(4)
	st, _ := u.a.versionStatusSnapshot()
	if n := probes.Load(); n != 3 || st.DaemonOutdated || !st.ClientOutdated {
		t.Fatalf("the daemon took over, the app did not: %d probes, %+v", n, st)
	}
}

func TestDaemonDataNotReadyChangeRefreshesEvenWhenUpToDate(t *testing.T) {
	u := newPageTabsUI(t, 160)
	d := &oldDaemon{Backend: u.a.mux}
	d.setStatus(daemon.Status{
		Version:      "v9.0.1",
		Waiting:      true,
		DataNotReady: "The daemon runs and all panes live on. It opens its data now: /tmp/bright.db",
	})
	u.a.mux = d
	running := buildinfo.Version
	buildinfo.Version = "v9.0.1"
	t.Cleanup(func() { buildinfo.Version = running })

	program := filepath.Join(t.TempDir(), "bright")
	if err := os.WriteFile(program, []byte("one"), 0o755); err != nil {
		t.Fatal(err)
	}
	u.a.updates.find = func() (string, error) { return program, nil }
	var probes atomic.Int32
	t.Cleanup(buildinfo.SetProbeHook(func(context.Context, string) (buildinfo.Info, error) {
		probes.Add(1)
		return buildinfo.Info{Version: "v9.0.1"}, nil
	}))

	look := func(times int) {
		t.Helper()
		for range times {
			u.a.lookForUpdate()
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
				u.a.about.mu.Lock()
				asking := u.a.about.probing
				u.a.about.mu.Unlock()
				if !asking {
					break
				}
				if time.Now().After(end) {
					t.Fatal("the versions never came")
				}
			}
		}
	}

	// First probe captures DataNotReady while client & daemon versions already match.
	look(3)
	st, _ := u.a.versionStatusSnapshot()
	if n := probes.Load(); n != 1 || !st.DaemonWaiting || st.DataNotReady == "" {
		t.Fatalf("expected initial DataNotReady probe once: probes=%d st=%+v", n, st)
	}

	// Once the daemon finishes opening its DB, lookForUpdate must detect and clear DataNotReady,
	// then stop re-probing in steady state.
	d.setStatus(daemon.Status{Version: "v9.0.1"})
	look(4)
	st, _ = u.a.versionStatusSnapshot()
	if n := probes.Load(); n != 2 || st.DaemonWaiting || st.DataNotReady != "" {
		t.Fatalf("expected DataNotReady to clear once without steady-state reprobing: probes=%d st=%+v", n, st)
	}
}

func BenchmarkBrandStep(b *testing.B) {
	a, _, _ := newCountedFeed(b)
	a.setVersionStatusCache(buildinfo.VersionStatus{ClientOutdated: true}, nil)
	a.renderAndFlush(io.Discard)
	now := time.Now()
	b.Run("step", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			now = now.Add(brandGap)
			a.tickBrand(io.Discard, now)
		}
	})
	b.Run("frame", func(b *testing.B) {
		for range b.N {
			a.renderAndFlush(io.Discard)
		}
	})
}

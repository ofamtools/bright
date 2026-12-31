package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
)

func screenPlainText(sc *render.Screen) string {
	w, h := sc.Size()
	var sb strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestBuildinfoIsOlderVersionAndCompare(t *testing.T) {
	cases := []struct {
		name     string
		rVer     string
		rCommit  string
		iVer     string
		iCommit  string
		expected bool
	}{
		{"semver patch older", "v0.3.5", "aaa", "v0.3.6", "bbb", true},
		{"semver without v prefix", "0.3.5", "aaa", "0.3.6", "aaa", true},
		{"semver minor older", "v0.3.9", "aaa", "v0.4.0", "bbb", true},
		{"semver major older", "v0.9.9", "aaa", "v1.0.0", "bbb", true},
		{"prerelease older than release", "v0.3.6-rc.1", "aaa", "v0.3.6", "aaa", true},
		{"prerelease numeric ordering", "v0.3.6-rc.2", "aaa", "v0.3.6-rc.10", "aaa", true},
		{"semver equal same commit", "v0.3.6", "abc123", "v0.3.6", "abc123", false},
		{"semver equal different commit", "v0.3.6", "abc123", "v0.3.6", "def456", true},
		{"semver equal none commit", "v0.3.6", "none", "v0.3.6", "def456", false},
		{"semver running newer", "v0.3.7", "aaa", "v0.3.6", "bbb", false},
		{"release newer than prerelease", "v0.3.6", "aaa", "v0.3.6-rc.1", "bbb", false},
		{"dev different commits", "dev", "111aaaa", "dev", "222bbbb", true},
		{"dev same commits", "dev", "111aaaa", "dev", "111aaaa", false},
		{"dev none commits", "dev", "none", "dev", "none", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildinfo.IsOlderVersion(tc.rVer, tc.rCommit, tc.iVer, tc.iCommit)
			if got != tc.expected {
				t.Fatalf("IsOlderVersion(%q,%q,%q,%q) = %v, want %v",
					tc.rVer, tc.rCommit, tc.iVer, tc.iCommit, got, tc.expected)
			}
		})
	}

	clientOld, daemonOld := buildinfo.Compare(
		buildinfo.Info{Version: "v0.3.5", Commit: "aaa"},
		buildinfo.Info{Version: "v0.3.6", Commit: "bbb"},
		"v0.3.6",
		"bbb",
	)
	if !clientOld || daemonOld {
		t.Fatalf("Compare expected clientOld=true daemonOld=false, got client=%v daemon=%v", clientOld, daemonOld)
	}

	clientOld, daemonOld = buildinfo.Compare(
		buildinfo.Info{Version: "v0.3.6", Commit: "bbb"},
		buildinfo.Info{Version: "v0.3.6", Commit: "bbb"},
		"v0.3.5",
		"aaa",
	)
	if clientOld || !daemonOld {
		t.Fatalf("Compare expected clientOld=false daemonOld=true, got client=%v daemon=%v", clientOld, daemonOld)
	}
}

func TestDrawAboutModalStaleVsUpToDate(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)

	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(140, 42)
	a.refreshCacheIfNeeded()

	pal := render.DefaultPalette()
	rect := render.Rect{X: 0, Y: 1, W: 140, H: 40}
	box := a.cardModalBox(rect)

	// 1. Outdated running client -> distinct Rose border, Rose accent bar, Amber banner, UPDATE AVAILABLE text.
	a.setVersionStatusCache(buildinfo.VersionStatus{
		Running: buildinfo.Info{
			Name:      "bright",
			Version:   "v0.3.5",
			Commit:    "old111",
			BuildDate: "2026-12-20",
			GoVersion: "go1.24",
			Platform:  "darwin/arm64",
			Summary:   "Test summary",
		},
		Installed: buildinfo.Info{
			Name:    "bright",
			Version: "v0.3.6",
			Commit:  "new222",
		},
		InstalledPath:  "/usr/local/bin/bright",
		DaemonRunning:  true,
		DaemonVersion:  "v0.3.5",
		DaemonCommit:   "old111",
		DaemonPID:      4242,
		DaemonUptime:   125,
		ClientOutdated: true,
		DaemonOutdated: true,
		CheckedAt:      time.Now().UTC(),
	}, []mux.HarnessSpec{
		{ID: "claude", Installed: true},
		{ID: "codex", Installed: true},
	})

	a.screen.BeginFrame(pal.Bg)
	a.drawAboutModal(rect, pal)

	if a.ui.overlayRect != box {
		t.Fatalf("overlayRect = %+v, want %+v", a.ui.overlayRect, box)
	}
	if fg := a.screen.CellAt(box.X, box.Y).FG; fg != pal.Rose {
		t.Fatalf("outdated modal border FG = %v, want pal.Rose (%v)", fg, pal.Rose)
	}
	if stripe := a.screen.CellAt(box.X+1, box.Y+2); stripe.FG != pal.Rose || stripe.Rune != '▌' {
		t.Fatalf("outdated modal accent stripe = %+v, want '▌' in pal.Rose", stripe)
	}
	if bannerBG := a.screen.CellAt(box.X+4, box.Y+2).BG; bannerBG != pal.Amber {
		t.Fatalf("outdated modal banner BG = %v, want pal.Amber (%v)", bannerBG, pal.Amber)
	}
	txt := screenPlainText(a.screen)
	for _, want := range []string{"UPDATE AVAILABLE", "v0.3.5", "v0.3.6", "/usr/local/bin/bright", "4242"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("outdated About modal missing %q\n%s", want, txt)
		}
	}

	// 2. Up-to-date running client & daemon -> pal.Focus border, UP TO DATE badge, no UPDATE AVAILABLE banner.
	a.setVersionStatusCache(buildinfo.VersionStatus{
		Running: buildinfo.Info{
			Name:      "bright",
			Version:   "v0.3.6",
			Commit:    "new222",
			BuildDate: "2026-12-22",
			GoVersion: "go1.24",
			Platform:  "darwin/arm64",
			Summary:   "Test summary",
		},
		Installed: buildinfo.Info{
			Name:    "bright",
			Version: "v0.3.6",
			Commit:  "new222",
		},
		InstalledPath:  "/usr/local/bin/bright",
		DaemonRunning:  true,
		DaemonVersion:  "v0.3.6",
		DaemonCommit:   "new222",
		DaemonPID:      4243,
		DaemonUptime:   12,
		ClientOutdated: false,
		DaemonOutdated: false,
		CheckedAt:      time.Now().UTC(),
	}, []mux.HarnessSpec{
		{ID: "claude", Installed: true},
	})

	a.screen.BeginFrame(pal.Bg)
	a.drawAboutModal(rect, pal)

	if fg := a.screen.CellAt(box.X, box.Y).FG; fg != pal.Focus {
		t.Fatalf("up-to-date modal border FG = %v, want pal.Focus (%v)", fg, pal.Focus)
	}
	txt = screenPlainText(a.screen)
	if !strings.Contains(txt, "UP TO DATE") {
		t.Fatalf("up-to-date About modal missing UP TO DATE badge\n%s", txt)
	}
	if strings.Contains(txt, "UPDATE AVAILABLE") {
		t.Fatalf("up-to-date About modal should not display UPDATE AVAILABLE\n%s", txt)
	}

	// 3. Key handler closes modal on esc / q.
	a.ui.overlay = overlayAbout
	a.handleAboutModalKey(keymap.Key{Name: "esc"})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected esc to close overlayAbout, got %q", a.ui.overlay)
	}
}

func TestTriggerLocalUpgradePreservesSQLiteAndUpgradesOutdatedDaemon(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Preserve package-level buildinfo version/commit across test.
	origVer, origCommit := buildinfo.Version, buildinfo.Commit
	t.Cleanup(func() {
		buildinfo.Version = origVer
		buildinfo.Commit = origCommit
	})
	buildinfo.Version = "v0.3.5"
	buildinfo.Commit = "old1111"

	// Short /tmp path keeps Unix socket under macOS's 104-byte sun_path limit.
	dir, err := os.MkdirTemp("/tmp", "bright-upg-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(dir)
	dbPath := filepath.Join(dir, "bright.db")
	sockPath := filepath.Join(dir, "b.sock")
	exe := stubProgram(t, "mabu")

	stDaemon1, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open daemon1 store: %v", err)
	}
	defer stDaemon1.Close()
	if err := store.SeedDefaults(ctx, stDaemon1); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	// Create a user record that MUST survive the daemon upgrade with zero data loss.
	if _, err := stDaemon1.Upsert(ctx, "task", "task-upgrade-keep", map[string]any{
		"title":  "Must survive daemon upgrade",
		"status": "in_progress",
	}); err != nil {
		t.Fatalf("upsert task: %v", err)
	}

	srv1 := daemon.NewServer(stDaemon1, sockPath)
	done1 := make(chan error, 1)
	go func() { done1 <- srv1.Start(ctx) }()
	defer srv1.Stop()

	// Dial daemon #1.
	var dc1 *daemon.Client
	for i := 0; i < 40; i++ {
		if c, derr := daemon.Dial(sockPath); derr == nil {
			dc1 = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if dc1 == nil {
		t.Fatalf("failed to dial daemon1 on %s", sockPath)
	}
	defer dc1.Detach()

	// Spawn a live pane on daemon #1 so we also verify flushPanesToStore() persists it before stop.
	pane, err := dc1.Spawn(mux.SpawnOptions{
		ID:      "pane-upgrade-1",
		Title:   "Upgrade Shell",
		Harness: "shell",
		Command: "sh",
		Cols:    80,
		Rows:    20,
	})
	if err != nil {
		t.Fatalf("spawn pane: %v", err)
	}
	time.Sleep(120 * time.Millisecond)

	// Mock installed binary probe returning newer v0.3.6.
	restoreProbe := buildinfo.SetProbeHook(func(_ context.Context, _ string) (buildinfo.Info, error) {
		return buildinfo.Info{
			Name:    "bright",
			Version: "v0.3.6",
			Commit:  "new2222",
		}, nil
	})
	defer restoreProbe()

	// Hook srv1's in-place exec to hand its real handoff file + inherited socket & PTY FDs
	// directly to in-process daemon #2 reporting v0.3.6 — proving ZERO live pane loss!
	var srv2 *daemon.Server
	var stDaemon2 *store.Store
	srv1.SetExecFunc(func(_ string, _ []string, envv []string) error {
		handoffPath := ""
		for _, kv := range envv {
			if strings.HasPrefix(kv, daemon.EnvDaemonHandoff+"=") {
				handoffPath = strings.TrimPrefix(kv, daemon.EnvDaemonHandoff+"=")
				break
			}
		}
		buildinfo.Version = "v0.3.6"
		buildinfo.Commit = "new2222"
		st2, serr := store.Open(dbPath)
		if serr != nil {
			return serr
		}
		stDaemon2 = st2
		srv2 = daemon.NewServer(st2, sockPath)
		srv2.SetHandoffPath(handoffPath)
		go func() { _ = srv2.Start(ctx) }()
		// Wait until srv2 adopts the inherited FDs before returning (which closes keepFiles).
		for i := 0; i < 60; i++ {
			if c, derr := daemon.Dial(sockPath); derr == nil {
				stCheck, serr := c.Status()
				_ = c.Detach()
				if serr == nil && stCheck.Generation >= 2 {
					return nil
				}
			}
			time.Sleep(25 * time.Millisecond)
		}
		return os.ErrDeadlineExceeded
	})
	defer func() {
		if srv2 != nil {
			srv2.Stop()
		}
		if stDaemon2 != nil {
			_ = stDaemon2.Close()
		}
	}()

	// Open client App bound to the same SQLite DB and daemon client #1.
	stClient, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open client store: %v", err)
	}
	defer stClient.Close()

	cat := catalog.NewDefault()
	disp := dispatch.New(stClient, cat, dc1, dc1)
	a := New(Options{
		Store:      stClient,
		Catalog:    cat,
		Mux:        dc1,
		Pipeline:   dc1,
		Dispatcher: disp,
	})

	msg, err := a.triggerLocalUpgrade()
	if err != nil {
		t.Fatalf("triggerLocalUpgrade: %v", err)
	}
	if !strings.Contains(msg, "v0.3.6") || !strings.Contains(msg, "daemon upgraded in-place") {
		t.Fatalf("unexpected upgrade status message: %q", msg)
	}
	exePath, ok := a.ReloadExecPath()
	if !ok || exePath != exe {
		t.Fatalf("ReloadExecPath() = (%q, %v), want the bright of this test, %q", exePath, ok, exe)
	}
	if !a.quit.Load() {
		t.Fatalf("expected quit=true after triggerLocalUpgrade")
	}

	// Ensure old daemon #1 handed off cleanly without error.
	select {
	case err := <-done1:
		if err != nil {
			t.Fatalf("daemon1 exit error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon1 did not finish exec handoff during upgrade")
	}

	// Verify upgraded daemon #2 is live, reports v0.3.6, generation=2, AND STILL OWNS THE LIVE PANE!
	dc2, err := daemon.Dial(sockPath)
	if err != nil {
		t.Fatalf("dial upgraded daemon2: %v", err)
	}
	defer dc2.Detach()
	st2Info, err := dc2.Status()
	if err != nil {
		t.Fatalf("daemon2 status: %v", err)
	}
	if st2Info.Version != "v0.3.6" || st2Info.Commit != "new2222" || st2Info.Generation != 2 {
		t.Fatalf("upgraded daemon status = %+v, want v0.3.6 (new2222) gen=2", st2Info)
	}
	if st2Info.PaneCount != 1 || len(st2Info.Panes) != 1 || st2Info.Panes[0].ID != pane.ID || !st2Info.Panes[0].Alive {
		t.Fatalf("expected live pane %s preserved across g U upgrade, got %+v", pane.ID, st2Info.Panes)
	}

	// Verify zero SQLite data loss: original task AND flushed live pane metadata are intact!
	stVerify, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen db verify: %v", err)
	}
	defer stVerify.Close()

	tk, err := stVerify.Get(ctx, domain.Ref{Kind: "task", ID: "task-upgrade-keep"})
	if err != nil || tk.StringProp("title") != "Must survive daemon upgrade" {
		t.Fatalf("expected preserved task record, got rec=%+v err=%v", tk, err)
	}
	flushedPane, err := stVerify.Get(ctx, domain.Ref{Kind: "pane", ID: pane.ID})
	if err != nil || flushedPane.StringProp("title") != "Upgrade Shell" {
		t.Fatalf("expected flushed pane record in SQLite after daemon handoff, got rec=%+v err=%v", flushedPane, err)
	}
}

// The owner sees that the daemon stayed on the old version, right after the start and in About.
func TestOwnerSeesWhyTheDaemonWasNotUpgraded(t *testing.T) {
	const why = "The daemon stays on v0.3.5 and all panes live on: exec format error"
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cat := catalog.NewDefault()
	a := New(Options{Store: st, Catalog: cat, Dispatcher: dispatch.New(st, cat, nil, nil), Notice: why})
	if a.ui.statusMsg != why || !a.ui.statusIsErr {
		t.Errorf("after the start: %q", a.ui.statusMsg)
	}
	a.about.finishProbe(buildinfo.VersionStatus{DaemonRunning: true, DaemonVersion: "v0.3.5", NotUpgraded: why}, nil)
	a.screen.Resize(160, 50)
	pal := render.DefaultPalette()
	a.screen.BeginFrame(pal.Bg)
	a.drawAboutModal(render.Rect{X: 0, Y: 0, W: 160, H: 50}, pal)
	if text := screenPlainText(a.screen); !strings.Contains(text, why) {
		t.Errorf("About does not say it:\n%s", text)
	}
	const old = "The saved data are still of v0.3.4, not of v0.3.5: locked"
	a.about.finishProbe(buildinfo.VersionStatus{DaemonRunning: true, DaemonVersion: "v0.3.5", DataNotReady: old}, nil)
	a.screen.BeginFrame(pal.Bg)
	a.drawAboutModal(render.Rect{X: 0, Y: 0, W: 160, H: 50}, pal)
	if text := screenPlainText(a.screen); !strings.Contains(text, old) {
		t.Errorf("About does not say that the data are older:\n%s", text)
	}
	const later = "Mabuchii's background program follows after the release that is running"
	a.about.finishProbe(buildinfo.VersionStatus{DaemonRunning: true, DaemonVersion: "v0.3.5", DaemonOutdated: true, Later: later}, nil)
	a.screen.BeginFrame(pal.Bg)
	a.drawAboutModal(render.Rect{X: 0, Y: 0, W: 160, H: 50}, pal)
	if text := screenPlainText(a.screen); !strings.Contains(text, later) {
		t.Errorf("About does not say that the daemon follows:\n%s", text)
	}
}

func TestAboutPendingUpdateSnapshotCachingAndInvalidation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cat := catalog.NewDefault()
	a := New(Options{Store: st, Catalog: cat, Dispatcher: dispatch.New(st, cat, nil, nil)})

	// Seed two pending releases after v0.3.428 in the store with titles and descriptions.
	for _, rec := range []struct {
		id, ver, title, look string
	}{
		{domain.ChangeID("v0.3.429", 0), "v0.3.429", "Agent Tasks polish", "Filters extractor to owner turns."},
		{domain.ChangeID("v0.3.429", 1), "v0.3.429", "Release done hook", "Marks linked agent tasks done on release."},
		{domain.ChangeID("v0.3.430", 0), "v0.3.430", "Live search everywhere", "Wires live search across all pages."},
	} {
		if _, err := st.Upsert(ctx, "change", rec.id, map[string]any{
			"title":   rec.title,
			"version": rec.ver,
			"look":    rec.look,
		}); err != nil {
			t.Fatal(err)
		}
	}

	status := buildinfo.VersionStatus{
		Running:        buildinfo.Info{Version: "v0.3.428", Commit: "aaa"},
		Installed:      buildinfo.Info{Version: "v0.3.430", Commit: "bbb"},
		DaemonVersion:  "v0.3.428",
		DaemonCommit:   "aaa",
		ClientOutdated: true,
		DaemonOutdated: true,
	}
	a.about.finishProbe(status, nil)
	a.refreshPendingUpdate(status)

	got := newPageSnapshot(a).PendingUpdate()
	if !got.Available || !got.ClientOutdated || !got.DaemonOutdated {
		t.Fatalf("unexpected availability flags: %+v", got)
	}
	if got.RunningVersion != "v0.3.428" || got.InstalledVersion != "v0.3.430" {
		t.Fatalf("unexpected versions: %+v", got)
	}
	if got.Changes != 3 || strings.Join(got.Versions, ",") != "v0.3.429,v0.3.430" {
		t.Fatalf("unexpected pending release breakdown: %+v", got)
	}
	if len(got.Releases) != 2 {
		t.Fatalf("expected 2 per-version PendingRelease entries, got %+v", got.Releases)
	}
	if got.Releases[0].Version != "v0.3.429" || len(got.Releases[0].Changes) != 2 {
		t.Fatalf("unexpected first release: %+v", got.Releases[0])
	}
	if got.Releases[0].Changes[0].Title != "Agent Tasks polish" || got.Releases[0].Changes[0].Text != "Filters extractor to owner turns." {
		t.Fatalf("unexpected first change details: %+v", got.Releases[0].Changes[0])
	}
	if got.Releases[0].Changes[1].Title != "Release done hook" || got.Releases[0].Changes[1].Text != "Marks linked agent tasks done on release." {
		t.Fatalf("unexpected second change details: %+v", got.Releases[0].Changes[1])
	}
	if got.Releases[1].Version != "v0.3.430" || len(got.Releases[1].Changes) != 1 || got.Releases[1].Changes[0].Title != "Live search everywhere" {
		t.Fatalf("unexpected second release: %+v", got.Releases[1])
	}

	// Verify pendingReleasesFromRecords sorts changes numerically by changelog place even when input is reversed.
	reordered := pendingReleasesFromRecords([]domain.Record{
		{Kind: "change", ID: domain.ChangeID("v0.3.435", 9), Props: map[string]any{"version": "v0.3.435", "title": "Tenth"}},
		{Kind: "change", ID: domain.ChangeID("v0.3.435", 1), Props: map[string]any{"version": "v0.3.435", "title": "Second"}},
		{Kind: "change", ID: domain.ChangeID("v0.3.435", 0), Props: map[string]any{"version": "v0.3.435", "title": "First"}},
	}, []string{"v0.3.435"})
	if len(reordered) != 1 || len(reordered[0].Changes) != 3 ||
		reordered[0].Changes[0].Title != "First" ||
		reordered[0].Changes[1].Title != "Second" ||
		reordered[0].Changes[2].Title != "Tenth" {
		t.Fatalf("expected numeric changelog ordering, got %+v", reordered)
	}
	if !strings.Contains(got.Summary, "v0.3.429") || !strings.Contains(got.Summary, "v0.3.430") {
		t.Fatalf("unexpected summary: %q", got.Summary)
	}

	// Verify recordsFromEntries + pendingReleasesFromRecords preserve changelog titles and look details.
	entryRecs := recordsFromEntries([]buildinfo.ChangelogEntry{
		{
			Version: "v0.3.433",
			Summary: "Perf Wave 2",
			Details: []buildinfo.Change{{Text: "Perf Wave 2: frame memoization", Look: "Evicts dead pane snapshots."}},
		},
		{
			Version: "v0.3.434",
			Summary: "Inspector waiting context",
			Details: []buildinfo.Change{{Text: "Dashboard Inspector: previous prompt while waiting", Look: "Shows answered turn underneath waiting prompt."}},
		},
	})
	fromEntries := pendingReleasesFromRecords(entryRecs, []string{"v0.3.433", "v0.3.434"})
	if len(fromEntries) != 2 || fromEntries[0].Version != "v0.3.433" || fromEntries[1].Version != "v0.3.434" {
		t.Fatalf("unexpected releases from changelog entries: %+v", fromEntries)
	}
	if fromEntries[0].Changes[0].Title != "Perf Wave 2: frame memoization" || fromEntries[0].Changes[0].Text != "Evicts dead pane snapshots." {
		t.Fatalf("unexpected v0.3.433 change: %+v", fromEntries[0].Changes)
	}
	if fromEntries[1].Changes[0].Title != "Dashboard Inspector: previous prompt while waiting" || fromEntries[1].Changes[0].Text != "Shows answered turn underneath waiting prompt." {
		t.Fatalf("unexpected v0.3.434 change: %+v", fromEntries[1].Changes)
	}

	// Changing installed version invalidates stale pending release list immediately.
	newer := status
	newer.Installed = buildinfo.Info{Version: "v0.3.431", Commit: "ccc"}
	a.about.finishProbe(newer, nil)
	inv := newPageSnapshot(a).PendingUpdate()
	if !inv.Available || inv.InstalledVersion != "v0.3.431" || len(inv.Versions) != 0 || len(inv.Releases) != 0 || inv.Changes != 0 {
		t.Fatalf("expected stale versions/releases invalidated on installed version change, got %+v", inv)
	}

	// Becoming up to date clears pending update completely.
	current := buildinfo.VersionStatus{
		Running:   buildinfo.Info{Version: "v0.3.431", Commit: "ccc"},
		Installed: buildinfo.Info{Version: "v0.3.431", Commit: "ccc"},
	}
	a.about.finishProbe(current, nil)
	cleared := newPageSnapshot(a).PendingUpdate()
	if cleared.Available || len(cleared.Versions) != 0 || len(cleared.Releases) != 0 {
		t.Fatalf("expected cleared pending update when up to date, got %+v", cleared)
	}
}

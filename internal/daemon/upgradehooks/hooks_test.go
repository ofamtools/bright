package upgradehooks

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	return st
}

func writeScript(t *testing.T, dir, name, content string, perm os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	return p
}

func TestSemverParsingAndOrdering(t *testing.T) {
	good := []struct {
		raw  string
		want Semver
	}{
		{"v0.3.228", Semver{0, 3, 228, ""}},
		{"0.3.228", Semver{0, 3, 228, ""}},
		{"v1.2.3-rc.1", Semver{1, 2, 3, "rc.1"}},
		{"v1.2.3+meta", Semver{1, 2, 3, ""}},
	}
	for _, tc := range good {
		got, ok := ParseSemver(tc.raw)
		if !ok || got != tc.want {
			t.Errorf("ParseSemver(%q) = (%+v, %v), want (%+v, true)", tc.raw, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"", "dev", "v0.3", "v0.3.x", "not-a-version"} {
		if got, ok := ParseSemver(bad); ok {
			t.Errorf("ParseSemver(%q) = (%+v, true), want false", bad, got)
		}
	}

	hookGood := []struct {
		name string
		want Semver
	}{
		{"v0.3.228.sh", Semver{0, 3, 228, ""}},
		{"v0.3.228-sync-pipelines.sh", Semver{0, 3, 228, ""}},
		{"v0.3.229_migrate", Semver{0, 3, 229, ""}},
		{"v1.10.2", Semver{1, 10, 2, ""}},
	}
	for _, tc := range hookGood {
		got, ok := ParseHookFilename(tc.name)
		if !ok || got != tc.want {
			t.Errorf("ParseHookFilename(%q) = (%+v, %v), want (%+v, true)", tc.name, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"README.md", "0.3.228.sh", "v0.3.sh", "v0.3.228foo.sh", "helper.sh"} {
		if got, ok := ParseHookFilename(bad); ok {
			t.Errorf("ParseHookFilename(%q) = (%+v, true), want false", bad, got)
		}
	}

	if Compare(Semver{0, 3, 228, ""}, Semver{0, 3, 229, ""}) >= 0 {
		t.Error("expected v0.3.228 < v0.3.229")
	}
	if Compare(Semver{0, 3, 230, "rc.1"}, Semver{0, 3, 230, ""}) >= 0 {
		t.Error("expected prerelease < release")
	}
	if Compare(Semver{0, 3, 9, ""}, Semver{0, 3, 10, ""}) >= 0 {
		t.Error("expected numeric comparison v0.3.9 < v0.3.10")
	}
}

func TestVersionedHooksOrderFilteringAndIdempotency(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	repoDir := t.TempDir()
	hookDir := filepath.Join(repoDir, "scripts", "release", "post-update")
	homeDir := t.TempDir()
	userDir := filepath.Join(homeDir, ".config", "mabuchii", "post-update")
	logFile := filepath.Join(t.TempDir(), "order.log")

	// Seed previous version to verify MAB_PREV_VERSION.
	saveLastVersion(ctx, st, "v0.3.225", "")

	writeScript(t, hookDir, "v0.3.229-foo.sh",
		"#!/bin/bash\necho \"229:$MAB_VERSION:$MAB_PREV_VERSION:$MAB_REPO\" >> "+logFile+"\necho ran-229\n", 0o644)
	writeScript(t, hookDir, "v0.3.228.sh",
		"#!/bin/bash\necho \"228:$MAB_VERSION:$MAB_PREV_VERSION:$MAB_SOCKET\" >> "+logFile+"\necho ran-228\n", 0o755)
	writeScript(t, userDir, "v0.3.230-user.sh",
		"#!/bin/bash\necho \"230-user:$MAB_DB\" >> "+logFile+"\n", 0o644)
	writeScript(t, hookDir, "v0.3.231.sh",
		"#!/bin/bash\necho \"231-should-not-run\" >> "+logFile+"\n", 0o755)
	writeScript(t, hookDir, "v0.3.228-readme.md", "ignored non-executable doc\n", 0o644)

	var events []domain.Event
	var evMu sync.Mutex
	unsub := st.Subscribe(func(ev domain.Event) {
		if ev.Kind == EventPostUpdate {
			evMu.Lock()
			events = append(events, ev)
			evMu.Unlock()
		}
	})
	defer unsub()

	callbackCalls := 0
	opts := Options{
		CurrentVersion: "v0.3.230",
		RepoRoot:       repoDir,
		HomeDir:        homeDir,
		DBPath:         "/tmp/test-mab.db",
		SocketPath:     "/tmp/test-mab.sock",
		OnPostUpdate:   func(Report) { callbackCalls++ },
	}

	rep, err := Run(ctx, st, opts)
	if err != nil {
		t.Fatalf("Run #1: %v", err)
	}
	if !rep.VersionChanged || rep.PrevVersion != "v0.3.225" || rep.CurrentVersion != "v0.3.230" {
		t.Fatalf("unexpected version tracking: %+v", rep)
	}
	if !rep.EventEmitted || callbackCalls != 1 {
		t.Fatalf("expected post-update event emitted once, got emitted=%v callbacks=%d", rep.EventEmitted, callbackCalls)
	}
	evMu.Lock()
	evCount := len(events)
	evMu.Unlock()
	if evCount != 1 {
		t.Fatalf("expected 1 %s store event, got %d", EventPostUpdate, evCount)
	}

	var gotNames []string
	for _, h := range rep.Hooks {
		if h.Status != "passed" || h.Skipped {
			t.Errorf("hook %s unexpected result: %+v", h.Name, h)
		}
		gotNames = append(gotNames, h.Name)
	}
	wantNames := []string{"v0.3.228.sh", "v0.3.229-foo.sh", "v0.3.230-user.sh"}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("hook order = %v, want %v", gotNames, wantNames)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read order log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawLog)), "\n")
	wantLines := []string{
		"228:v0.3.230:v0.3.225:/tmp/test-mab.sock",
		"229:v0.3.230:v0.3.225:" + repoDir,
		"230-user:/tmp/test-mab.db",
	}
	if !slices.Equal(lines, wantLines) {
		t.Fatalf("execution log:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(wantLines, "\n"))
	}

	// Verify transparent inspectable SQLite context record.
	rec, err := st.Get(ctx, domain.Ref{Kind: "context", ID: HookRecordID("v0.3.228.sh")})
	if err != nil {
		t.Fatalf("missing hook record: %v", err)
	}
	if rec.StringProp("contextKind") != ContextKind || rec.StringProp("status") != "passed" || rec.StringProp("hookName") != "v0.3.228.sh" {
		t.Fatalf("unexpected hook record props: %+v", rec.Props)
	}

	// Second run on the same version and hashes MUST skip every passed hook.
	rep2, err := Run(ctx, st, opts)
	if err != nil {
		t.Fatalf("Run #2: %v", err)
	}
	if rep2.VersionChanged || rep2.EventEmitted {
		t.Fatalf("expected no version change or event on idempotent rerun: %+v", rep2)
	}
	for _, h := range rep2.Hooks {
		if !h.Skipped || h.Status != "skipped" {
			t.Errorf("expected hook %s skipped on second run, got %+v", h.Name, h)
		}
	}

	// Modifying a hook's content changes its SHA-256 and causes ONLY that hook to re-run.
	writeScript(t, hookDir, "v0.3.228.sh",
		"#!/bin/bash\necho \"228-v2\" >> "+logFile+"\n", 0o755)
	rep3, err := Run(ctx, st, opts)
	if err != nil {
		t.Fatalf("Run #3: %v", err)
	}
	ran := map[string]string{}
	for _, h := range rep3.Hooks {
		ran[h.Name] = h.Status
	}
	if ran["v0.3.228.sh"] != "passed" || ran["v0.3.229-foo.sh"] != "skipped" || ran["v0.3.230-user.sh"] != "skipped" {
		t.Fatalf("expected only modified v0.3.228.sh to rerun, got %v", ran)
	}
	if !rep3.EventEmitted {
		t.Fatal("expected post-update event when modified hook reran")
	}
}

func TestFailedHookRecordedWithoutCrashing(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	dir := t.TempDir()
	writeScript(t, dir, "v0.3.228-fail.sh", "#!/bin/bash\necho boom >&2\nexit 7\n", 0o755)
	writeScript(t, dir, "v0.3.229-ok.sh", "#!/bin/bash\necho all-good\n", 0o755)

	rep, err := Run(ctx, st, Options{
		CurrentVersion: "v0.3.230",
		HookDirs:       []string{dir},
	})
	if err != nil {
		t.Fatalf("Run returned error on failed hook: %v", err)
	}
	if len(rep.Hooks) != 2 {
		t.Fatalf("expected 2 hook results, got %d", len(rep.Hooks))
	}
	if rep.Hooks[0].Status != "failed" || rep.Hooks[0].ExitCode != 7 || !strings.Contains(rep.Hooks[0].Output, "boom") {
		t.Fatalf("unexpected failed hook result: %+v", rep.Hooks[0])
	}
	if rep.Hooks[1].Status != "passed" || rep.Hooks[1].Output != "all-good" {
		t.Fatalf("expected subsequent hook to still run, got: %+v", rep.Hooks[1])
	}

	rec, err := st.Get(ctx, domain.Ref{Kind: "context", ID: HookRecordID("v0.3.228-fail.sh")})
	if err != nil {
		t.Fatalf("expected failed hook record in store: %v", err)
	}
	if rec.StringProp("status") != "failed" || !strings.Contains(rec.StringProp("output"), "boom") {
		t.Fatalf("unexpected stored failure record: %+v", rec.Props)
	}
}

func TestDevVersionSkipsHooksUnlessForced(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	dir := t.TempDir()
	writeScript(t, dir, "v0.3.228.sh", "#!/bin/bash\necho hi\n", 0o755)

	rep, err := Run(ctx, st, Options{CurrentVersion: "dev", HookDirs: []string{dir}})
	if err != nil {
		t.Fatalf("Run dev: %v", err)
	}
	if !rep.SkippedDev || len(rep.Hooks) != 0 {
		t.Fatalf("expected dev build to skip hooks, got %+v", rep)
	}

	repForced, err := Run(ctx, st, Options{CurrentVersion: "dev", HookDirs: []string{dir}, ForceDev: true})
	if err != nil {
		t.Fatalf("Run dev forced: %v", err)
	}
	if repForced.SkippedDev || len(repForced.Hooks) != 1 || repForced.Hooks[0].Status != "passed" {
		t.Fatalf("expected ForceDev to run hook, got %+v", repForced)
	}
}

func TestOptOutSettingDisablesHooksAndPipelineSync(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: SettingPostUpdateHooks}, "value", false); err != nil {
		t.Fatalf("disable setting: %v", err)
	}

	repoDir := t.TempDir()
	writeScript(t, filepath.Join(repoDir, "scripts", "release", "post-update"), "v0.3.228.sh", "#!/bin/bash\necho nope\n", 0o755)
	writeScript(t, filepath.Join(repoDir, "scripts", "release"), "pipelines.json",
		`{"pipelines":[{"id":"p-optout","title":"OptOut","steps":[]}]}`, 0o644)

	rep, err := Run(ctx, st, Options{
		CurrentVersion: "v0.3.230",
		RepoRoot:       repoDir,
		HomeDir:        t.TempDir(),
	})
	if err != nil {
		t.Fatalf("Run disabled: %v", err)
	}
	if !rep.SkippedDisabled || len(rep.Hooks) != 0 || rep.Pipelines.Status != "" {
		t.Fatalf("expected everything skipped when disabled, got %+v", rep)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "p-optout"}); err == nil {
		t.Fatal("pipelines.json should not have synced when setting is false")
	}
}

func TestAutomaticHashGatedPipelinesJSONSync(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	repoDir := t.TempDir()
	relDir := filepath.Join(repoDir, "scripts", "release")
	if _, err := st.Create(ctx, "repo", "repo-mab", map[string]any{
		"title":  "Mabuchii",
		"path":   repoDir,
		"remote": "https://github.com/ofamtools/mabuchii.git",
	}); err != nil {
		t.Fatalf("create repo: %v", err)
	}

	v1 := `{
  "pipelines": [
    {"id": "pipe-auto", "title": "Auto V1", "steps": [{"id": "step-auto-1", "name": "Build V1", "stepKind": "shell", "command": "echo v1"}]},
    {"id": "pipe-hand", "title": "Hand V1", "steps": []}
  ],
  "queues": [
    {"id": "queue-auto", "title": "Release Queue"}
  ]
}`
	writeScript(t, relDir, "pipelines.json", v1, 0o644)

	opts := Options{
		CurrentVersion: "v0.3.230",
		HomeDir:        t.TempDir(), // RepoRoot detected automatically from repo record!
	}
	rep1, err := Run(ctx, st, opts)
	if err != nil {
		t.Fatalf("Run #1: %v", err)
	}
	if rep1.RepoRoot != filepath.Clean(repoDir) {
		t.Fatalf("detected repoRoot = %q, want %q", rep1.RepoRoot, repoDir)
	}
	if rep1.Pipelines.Status != "passed" || rep1.Pipelines.Skipped || rep1.Pipelines.Added == 0 {
		t.Fatalf("expected initial pipelines sync to add records, got %+v", rep1.Pipelines)
	}

	// Verify cwd and repoId auto-filled like set-up.sh.
	pAuto, err := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-auto"})
	if err != nil || pAuto.StringProp("cwd") != repoDir {
		t.Fatalf("expected pipe-auto cwd=%q, got %+v (%v)", repoDir, pAuto.Props, err)
	}
	qAuto, err := st.Get(ctx, domain.Ref{Kind: "queue", ID: "queue-auto"})
	if err != nil || qAuto.StringProp("repoId") != "repo-mab" {
		t.Fatalf("expected queue-auto repoId=repo-mab, got %+v (%v)", qAuto.Props, err)
	}

	// Second run with unchanged pipelines.json MUST skip via SHA-256 gate.
	rep2, err := Run(ctx, st, opts)
	if err != nil {
		t.Fatalf("Run #2: %v", err)
	}
	if !rep2.Pipelines.Skipped || rep2.Pipelines.Status != "skipped" {
		t.Fatalf("expected unchanged pipelines.json to be skipped, got %+v", rep2.Pipelines)
	}

	// Owner hand-edits pipe-hand; then pipelines.json changes both pipelines.
	if _, err := st.Patch(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-hand"}, map[string]any{"title": "Owner Custom Title"}); err != nil {
		t.Fatalf("hand edit pipe-hand: %v", err)
	}
	v2 := `{
  "pipelines": [
    {"id": "pipe-auto", "title": "Auto V2", "steps": [{"id": "step-auto-1", "name": "Build V2", "stepKind": "shell", "command": "echo v2"}]},
    {"id": "pipe-hand", "title": "Hand V2", "steps": []}
  ],
  "queues": [
    {"id": "queue-auto", "title": "Release Queue"}
  ]
}`
	writeScript(t, relDir, "pipelines.json", v2, 0o644)

	rep3, err := Run(ctx, st, opts)
	if err != nil {
		t.Fatalf("Run #3: %v", err)
	}
	if rep3.Pipelines.Status != "passed" || rep3.Pipelines.Skipped || rep3.Pipelines.Updated == 0 || rep3.Pipelines.KeptEdited != 1 {
		t.Fatalf("expected unmodified updated and hand-edited kept, got %+v", rep3.Pipelines)
	}
	pAuto2, _ := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-auto"})
	if pAuto2.Title() != "Auto V2" {
		t.Fatalf("expected unmodified pipe-auto updated to Auto V2, got %q", pAuto2.Title())
	}
	pHand2, _ := st.Get(ctx, domain.Ref{Kind: "pipeline", ID: "pipe-hand"})
	if pHand2.Title() != "Owner Custom Title" {
		t.Fatalf("expected hand-edited pipe-hand preserved, got %q", pHand2.Title())
	}
}

func TestRunAsyncCompletesNonBlocking(t *testing.T) {
	st := openTestStore(t)
	dir := t.TempDir()
	writeScript(t, dir, "v0.3.228.sh", "#!/bin/bash\necho async-ok\n", 0o755)

	ch := RunAsync(context.Background(), st, Options{
		CurrentVersion: "v0.3.228",
		HookDirs:       []string{dir},
	})
	select {
	case rep := <-ch:
		if len(rep.Hooks) != 1 || rep.Hooks[0].Status != "passed" {
			t.Fatalf("unexpected async report: %+v", rep)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunAsync timed out")
	}
}

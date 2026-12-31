package dispatch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/setup"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
)

type handoffSpyMux struct {
	mux.Backend
	next    int
	spawned []mux.SpawnOptions
}

func (m *handoffSpyMux) Spawn(opts mux.SpawnOptions) (mux.PaneInfo, error) {
	m.next++
	m.spawned = append(m.spawned, opts)
	return mux.PaneInfo{
		ID:      fmt.Sprintf("pane-ho-%d", m.next),
		Title:   opts.Title,
		Harness: opts.Harness,
		Model:   opts.Model,
		Cwd:     opts.Cwd,
		TaskID:  opts.TaskID,
		Prompt:  opts.InitialPrompt,
		Status:  "running",
		Alive:   true,
	}, nil
}

func (m *handoffSpyMux) List() []mux.PaneInfo            { return nil }
func (m *handoffSpyMux) Get(string) (mux.PaneInfo, bool) { return mux.PaneInfo{}, false }
func (m *handoffSpyMux) IsRemote() bool                  { return false }

func openSeededHandoffStore(t *testing.T) (*store.Store, *Dispatcher, *handoffSpyMux) {
	t.Helper()
	t.Setenv("MABUCHII_PANE_ID", "")
	t.Setenv("MAB_PANE_ID", "")
	t.Setenv("MABUCHII_HANDOFF_ID", "")
	t.Setenv("MAB_HANDOFF_ID", "")
	t.Setenv("MABUCHII_RUN_ID", "")

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	spy := &handoffSpyMux{}
	return st, New(st, catalog.NewDefault(), spy, nil), spy
}

func TestHandoffCreateListAndAutoSourcePane(t *testing.T) {
	ctx := t.Context()
	st, d, _ := openSeededHandoffStore(t)

	srcPane, err := st.Create(ctx, "pane", "pane-src-1", map[string]any{"title": "Source Pane", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MABUCHII_PANE_ID", srcPane.ID)

	// Create singleUse handoff (default) with inline body.
	res, err := d.Execute(ctx, "handoff.create", map[string]any{
		"title":  "Schema migration context",
		"body":   "## Done\n- Added handoff noun\n## Open\n- Wire UI polish",
		"branch": "feat/handoff",
		"files":  "internal/domain/handoff.go",
	})
	if err != nil {
		t.Fatalf("handoff.create: %v", err)
	}
	h1, ok := res.Data.(domain.Record)
	if !ok {
		t.Fatalf("expected domain.Record, got %T", res.Data)
	}
	if h1.StringProp("usageMode") != domain.HandoffUsageSingleUse {
		t.Fatalf("usageMode = %q, want singleUse", h1.StringProp("usageMode"))
	}
	if h1.StringProp("status") != domain.HandoffStatusReady {
		t.Fatalf("status = %q, want ready", h1.StringProp("status"))
	}
	if h1.IntProp("useCount") != 0 {
		t.Fatalf("useCount = %d, want 0", h1.IntProp("useCount"))
	}
	if h1.StringProp("sourcePaneId") != srcPane.ID {
		t.Fatalf("sourcePaneId = %q, want %q", h1.StringProp("sourcePaneId"), srcPane.ID)
	}

	// Create multiUse handoff from an external file.
	hoFile := filepath.Join(t.TempDir(), "shared-handoff.md")
	if err := os.WriteFile(hoFile, []byte("# Shared Checklist\nCheck archtest before queue add."), 0o600); err != nil {
		t.Fatal(err)
	}
	res2, err := d.Execute(ctx, "handoff.create", map[string]any{
		"file":      hoFile,
		"usageMode": "multiUse",
	})
	if err != nil {
		t.Fatalf("handoff.create from file: %v", err)
	}
	h2 := res2.Data.(domain.Record)
	if h2.StringProp("title") != "Shared Checklist" {
		t.Fatalf("derived title = %q, want Shared Checklist", h2.StringProp("title"))
	}
	if h2.StringProp("usageMode") != domain.HandoffUsageMultiUse {
		t.Fatalf("usageMode = %q, want multiUse", h2.StringProp("usageMode"))
	}

	// Filter via handoff.list.
	listRes, err := d.Execute(ctx, "handoff.list", map[string]any{"usageMode": "multiUse"})
	if err != nil {
		t.Fatalf("handoff.list: %v", err)
	}
	recs := listRes.Data.([]domain.Record)
	if len(recs) != 1 || recs[0].ID != h2.ID {
		t.Fatalf("handoff.list(multiUse) = %d records, want [%s]", len(recs), h2.ID)
	}
}

func TestHandoffPaneSpawnPrimeAndDisposeArchiveVsDelete(t *testing.T) {
	ctx := t.Context()
	st, d, spy := openSeededHandoffStore(t)

	// 1. Create singleUse handoff and spawn pane with --handoff-id.
	createRes, err := d.Execute(ctx, "handoff.create", map[string]any{
		"title": "Finish parser refactor",
		"body":  "Tests pass locally; finish edge cases in lexer.go.",
	})
	if err != nil {
		t.Fatal(err)
	}
	ho := createRes.Data.(domain.Record)

	spawnRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
		"harness":   "claude",
		"title":     "Worker A",
		"prompt":    "Continue the refactor.",
		"handoffId": ho.ID,
	})
	if err != nil {
		t.Fatalf("pane.spawn --handoff-id: %v", err)
	}
	paneRec := spawnRes.Data.(domain.Record)
	if paneRec.StringProp("handoffId") != ho.ID {
		t.Fatalf("pane.handoffId = %q, want %q", paneRec.StringProp("handoffId"), ho.ID)
	}
	if len(spy.spawned) != 1 {
		t.Fatalf("expected 1 spawn, got %d", len(spy.spawned))
	}
	if !slices.Contains(spy.spawned[0].Env, "MABUCHII_HANDOFF_ID="+ho.ID) {
		t.Fatalf("spawn env missing MABUCHII_HANDOFF_ID=%s: %v", ho.ID, spy.spawned[0].Env)
	}
	if !strings.Contains(spy.spawned[0].InitialPrompt, "## Handoff ("+ho.ID+", singleUse)") ||
		!strings.Contains(spy.spawned[0].InitialPrompt, "finish edge cases in lexer.go") {
		t.Fatalf("spawn prompt missing handoff content:\n%s", spy.spawned[0].InitialPrompt)
	}

	// Single-use handoff should now be claimed and linked via delivered_to.
	claimed, err := st.Get(ctx, ho.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if claimed.StringProp("status") != domain.HandoffStatusClaimed {
		t.Fatalf("status after spawn = %q, want claimed", claimed.StringProp("status"))
	}
	if rels, err := st.Related(ctx, ho.Ref(), domain.EdgeHandoffDeliveredTo); err != nil || len(rels) != 1 || rels[0].To.ID != paneRec.ID {
		t.Fatalf("delivered_to relation = %+v (err=%v), want pane %s", rels, err, paneRec.ID)
	}

	// 2. mabu prime delivers the handoff section AND verifies/consumes + archives it (default archive dispose).
	primeOut := setup.FormatPrimeFor(ctx, st, paneRec.ID, "", "")
	if !strings.Contains(primeOut, "## Handoff ("+ho.ID+", singleUse)") || !strings.Contains(primeOut, "Finish parser refactor") {
		t.Fatalf("FormatPrimeFor missing handoff block:\n%s", primeOut)
	}
	afterPrime, err := st.Get(ctx, ho.Ref())
	if err != nil {
		t.Fatalf("archived handoff should still be inspectable: %v", err)
	}
	if afterPrime.StringProp("status") != domain.HandoffStatusConsumed ||
		afterPrime.IntProp("useCount") != 1 ||
		afterPrime.StringProp("consumedByPaneId") != paneRec.ID ||
		afterPrime.StringProp("consumedAt") == "" ||
		!afterPrime.BoolProp("archived") {
		t.Fatalf("unexpected handoff state after prime consume: %+v", afterPrime.Props)
	}
	if rels, err := st.Related(ctx, ho.Ref(), domain.EdgeHandoffConsumedBy); err != nil || len(rels) != 1 || rels[0].To.ID != paneRec.ID {
		t.Fatalf("consumed_by relation = %+v (err=%v), want pane %s", rels, err, paneRec.ID)
	}

	// 3. Double-consume on the same singleUse handoff is idempotent (useCount stays 1).
	dupRes, err := d.Execute(ctx, "handoff.consume", map[string]any{"handoffId": ho.ID, "paneId": paneRec.ID})
	if err != nil {
		t.Fatalf("second handoff.consume: %v", err)
	}
	dup := dupRes.Data.(store.HandoffConsumeResult)
	if !dup.AlreadyConsumed || dup.UseCount != 1 {
		t.Fatalf("expected idempotent AlreadyConsumed=true useCount=1, got %+v", dup)
	}

	// 4. pane.spawn --handoff (inline text) auto-creates a singleUse handoff; test delete disposal mode.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.HandoffDisposeSetting}, "value", domain.HandoffDisposeDelete); err != nil {
		t.Fatal(err)
	}
	spawnInlineRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "claude",
		"title":   "Worker B",
		"handoff": "Delete me once consumed by Worker B.",
	})
	if err != nil {
		t.Fatalf("pane.spawn --handoff: %v", err)
	}
	paneB := spawnInlineRes.Data.(domain.Record)
	autoHandoffID := paneB.StringProp("handoffId")
	if autoHandoffID == "" {
		t.Fatal("expected pane.spawn --handoff to create and link handoffId")
	}
	consumeDelRes, err := d.Execute(ctx, "handoff.consume", map[string]any{"handoffId": autoHandoffID, "paneId": paneB.ID})
	if err != nil {
		t.Fatalf("handoff.consume (delete mode): %v", err)
	}
	delOut := consumeDelRes.Data.(store.HandoffConsumeResult)
	if delOut.Disposed != domain.HandoffDisposeDelete || delOut.UseCount != 1 {
		t.Fatalf("expected disposed=delete useCount=1, got %+v", delOut)
	}
	if _, err := st.Get(ctx, domain.Ref{Kind: domain.HandoffKind, ID: autoHandoffID}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected deleted singleUse handoff to be gone, got err=%v", err)
	}
}

func TestHandoffMultiUseAndHookTurnAutoConsume(t *testing.T) {
	ctx := t.Context()
	st, d, _ := openSeededHandoffStore(t)

	// 1. multiUse handoff stays ready and increments useCount on repeated consumptions.
	mRes, err := d.Execute(ctx, "handoff.create", map[string]any{
		"title":     "Shared Architecture Brief",
		"body":      "Always follow strict encapsulation.",
		"usageMode": "multiUse",
	})
	if err != nil {
		t.Fatal(err)
	}
	multi := mRes.Data.(domain.Record)

	p1, _ := st.Create(ctx, "pane", "pane-m1", map[string]any{"title": "M1", "harness": "claude", "handoffId": multi.ID})
	p2, _ := st.Create(ctx, "pane", "pane-m2", map[string]any{"title": "M2", "harness": "claude", "handoffId": multi.ID})

	_ = setup.FormatPrimeFor(ctx, st, p1.ID, "", "")
	_ = setup.FormatPrimeFor(ctx, st, p2.ID, "", "")

	gotMulti, err := st.Get(ctx, multi.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if gotMulti.StringProp("status") != domain.HandoffStatusReady ||
		gotMulti.IntProp("useCount") != 2 ||
		gotMulti.BoolProp("archived") ||
		gotMulti.StringProp("consumedByPaneId") != p2.ID {
		t.Fatalf("unexpected multiUse state: %+v", gotMulti.Props)
	}

	// 2. Completing a turn with a real response via signals hook verifies and disposes an unconsumed singleUse handoff.
	sRes, err := d.Execute(ctx, "handoff.create", map[string]any{
		"title": "Hook-consumed singleUse handoff",
		"body":  "Verify hook auto-trash when agent skips mabu prime.",
	})
	if err != nil {
		t.Fatal(err)
	}
	single := sRes.Data.(domain.Record)
	spawnRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
		"harness":   "claude",
		"title":     "Hook Worker",
		"prompt":    "Do the thing",
		"handoffId": single.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	hookPane := spawnRes.Data.(domain.Record)

	ext := signals.NewExtractor(st)
	ev, err := signals.ParseHookPayload([]byte(fmt.Sprintf(`{"paneId":%q,"harness":"claude","hook_event_name":"Stop","last_assistant_message":"Finished the task cleanly."}`, hookPane.ID)))
	if err != nil {
		t.Fatalf("ParseHookPayload: %v", err)
	}
	ext.IngestHook(ctx, ev)

	afterHook, err := st.Get(ctx, single.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if afterHook.StringProp("status") != domain.HandoffStatusConsumed ||
		afterHook.IntProp("useCount") != 1 ||
		afterHook.StringProp("consumedByPaneId") != hookPane.ID ||
		!afterHook.BoolProp("archived") {
		t.Fatalf("expected hook turn completion to consume+archive singleUse handoff, got %+v", afterHook.Props)
	}
}

func TestHandoffQueueAddPreChecksRepairAndPersistence(t *testing.T) {
	ctx := t.Context()
	st, d, _ := openSeededHandoffStore(t)

	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@localhost", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-q", "-m", "initial")

	// Switch to repair/v0.3.446 branch touching internal/store/foo.go.
	git("switch", "-q", "-c", "repair/v0.3.446")
	if err := os.MkdirAll(filepath.Join(repo, "internal", "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "internal", "store", "foo.go"), []byte("package store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "internal/store/foo.go")
	git("commit", "-q", "-m", "fix store locking")

	// Register repo & queue.
	_, _ = d.Execute(ctx, "queue.add", map[string]any{"path": repo})
	repos, _ := st.List(ctx, domain.Query{Kind: "repo"})
	if len(repos) != 1 {
		t.Fatalf("expected 1 repo, got %d", len(repos))
	}
	if _, err := st.Patch(ctx, repos[0].Ref(), map[string]any{"defaultBranch": "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "queue", "q-main", map[string]any{"title": "Main Queue", "repoId": repos[0].ID}); err != nil {
		t.Fatal(err)
	}

	// 1. Dirty worktree (tracked modification) is rejected unless allowDirty=true.
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "queue.add", map[string]any{"path": repo, "title": "Repair store"}); err == nil || !strings.Contains(err.Error(), "dirty worktree") {
		t.Fatalf("expected dirty worktree rejection, got %v", err)
	}
	// Restore clean tree.
	git("checkout", "--", "README.md")

	// 2. Handoff file inside the repo is rejected unless allowDirty=true.
	inRepoHandoff := filepath.Join(repo, "handoff.md")
	if err := os.WriteFile(inRepoHandoff, []byte("inside repo handoff"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "queue.add", map[string]any{"path": repo, "handoff": "handoff.md"}); err == nil || !strings.Contains(err.Error(), "inside the repo") {
		t.Fatalf("expected handoff-inside-repo rejection, got %v", err)
	}
	if err := os.Remove(inRepoHandoff); err != nil {
		t.Fatal(err)
	}

	// 3. queue.add --handoff-id reads handoff.body from store, consumes singleUse handoff,
	// auto-infers repairOf from repair/v0.3.446, and stamps touchesPersistence=true!
	hoRes, err := d.Execute(ctx, "handoff.create", map[string]any{
		"title": "Store locking repair handoff",
		"body":  "Fixed lock order in internal/store/foo.go.",
	})
	if err != nil {
		t.Fatal(err)
	}
	ho := hoRes.Data.(domain.Record)

	qRes, err := d.Execute(ctx, "queue.add", map[string]any{
		"path":      repo,
		"title":     "Store locking fix",
		"handoffId": ho.ID,
	})
	if err != nil {
		t.Fatalf("queue.add --handoff-id: %v", err)
	}
	entryID := qRes.Data.(map[string]any)["entryId"].(string)
	entryRec, err := st.Get(ctx, domain.Ref{Kind: "queue_entry", ID: entryID})
	if err != nil {
		t.Fatal(err)
	}
	if entryRec.StringProp("handoff") != "Fixed lock order in internal/store/foo.go." {
		t.Fatalf("entry.handoff = %q", entryRec.StringProp("handoff"))
	}
	if entryRec.StringProp("handoffId") != ho.ID {
		t.Fatalf("entry.handoffId = %q, want %q", entryRec.StringProp("handoffId"), ho.ID)
	}
	if entryRec.StringProp("repairOf") != "v0.3.446" {
		t.Fatalf("entry.repairOf = %q, want v0.3.446", entryRec.StringProp("repairOf"))
	}
	if !entryRec.BoolProp("touchesPersistence") {
		t.Fatalf("expected entry.touchesPersistence=true, got %+v", entryRec.Props)
	}

	// Single-use handoff should have been consumed + archived by queue.add!
	hoAfter, err := st.Get(ctx, ho.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if hoAfter.StringProp("status") != domain.HandoffStatusConsumed || !hoAfter.BoolProp("archived") || hoAfter.IntProp("useCount") != 1 {
		t.Fatalf("expected singleUse handoff consumed+archived after queue.add, got %+v", hoAfter.Props)
	}
}

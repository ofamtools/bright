package nightly

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dailysessions"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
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
	if _, err := st.Patch(t.Context(), domain.Ref{Kind: "setting", ID: "helpers.stagger_sec"}, map[string]any{"value": 0}); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestArchiveDoneSafetyAndDailyReportReuse(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	llmCalls := 0
	restore := workers.SetSummaryAgentRunner(func(_ context.Context, _ workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
		llmCalls++
		return workers.AgentSummaryResponse{}, nil
	})
	defer restore()
	_, _ = st.Upsert(ctx, "setting", "summary.mode", map[string]any{"title": "Summary Mode", "value": "agent"})

	now := time.Now().UTC()
	oldStamp := now.Add(-2 * time.Hour).Format(time.RFC3339Nano)

	proj, _ := st.Create(ctx, "project", "proj-alpha", map[string]any{"title": "Alpha"})
	tk, _ := st.Create(ctx, "task", "task-alpha", map[string]any{"title": "Ship Nightly", "projectId": proj.ID})

	// 1. Eligible done agent pane (idle 2h, turn has sessionId/transcriptPath & summary).
	_, _ = st.Create(ctx, "pane", "pane-done", map[string]any{
		"title": "Done Agent", "harness": "claude", "model": "opus", "runStatus": "idle",
		"taskId": tk.ID, "projectId": proj.ID, "lastWorkAt": oldStamp,
	})
	_, _ = st.Create(ctx, "turn", "turn-done", map[string]any{
		"paneId": "pane-done", "taskId": tk.ID, "harness": "claude", "status": "done",
		"textState": domain.TextWhole, "overBy": domain.OverByAgent,
		"sessionId": "sess-abc", "transcriptPath": "/tmp/claude/sess-abc.jsonl",
		"summary": "Completed feature cleanly",
	})
	_, _ = st.Patch(ctx, domain.Ref{Kind: "turn", ID: "turn-done"}, map[string]any{"updatedAt": oldStamp})

	// 2. Running pane -> must skip.
	_, _ = st.Create(ctx, "pane", "pane-running", map[string]any{
		"title": "Busy Agent", "harness": "codex", "runStatus": "running", "lastWorkAt": oldStamp,
	})
	// 3. Pinned idle pane -> must skip when keepPinned=true.
	_, _ = st.Create(ctx, "pane", "pane-pinned", map[string]any{
		"title": "Pinned Agent", "harness": "claude", "runStatus": "idle", "pinned": true, "lastWorkAt": oldStamp,
	})
	// 4. Plain shell pane -> must skip when includeShells=false.
	_, _ = st.Create(ctx, "pane", "pane-shell", map[string]any{
		"title": "Shell", "harness": "shell", "runStatus": "idle", "lastWorkAt": oldStamp,
	})
	// 5. Pane running a service -> must skip.
	_, _ = st.Create(ctx, "pane", "pane-svc", map[string]any{
		"title": "Server Agent", "harness": "claude", "runStatus": "idle", "lastWorkAt": oldStamp,
	})
	_, _ = st.Create(ctx, "service", "svc-1", map[string]any{
		"title": "Dev API", "status": "running", "paneId": "pane-svc", "url": "http://localhost:8080",
	})

	// Dry run leaves pane-done unarchived.
	dry, err := ArchiveDone(ctx, st, nil, ArchiveOptions{DryRun: true, Now: now})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(dry.Archived) != 1 || dry.Archived[0].PaneID != "pane-done" {
		t.Fatalf("expected only pane-done eligible in dry run, got %+v", dry.Archived)
	}
	checkPane, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-done"})
	if checkPane.BoolProp("archived") {
		t.Fatalf("dry run must not archive pane")
	}

	// Real archive stamps sessionId/transcriptPath, reuses summary, archives pane-done, and builds report.
	res, err := ArchiveDone(ctx, st, nil, ArchiveOptions{Now: now})
	if err != nil {
		t.Fatalf("ArchiveDone: %v", err)
	}
	if llmCalls != 0 {
		t.Fatalf("expected 0 LLM calls when summaries exist, got %d", llmCalls)
	}
	if len(res.Archived) != 1 || res.Archived[0].PaneID != "pane-done" {
		t.Fatalf("expected only pane-done archived, got %+v", res.Archived)
	}
	archivedPane, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-done"})
	if !archivedPane.BoolProp("archived") || archivedPane.StringProp("runStatus") != "archived" {
		t.Fatalf("pane-done not archived cleanly: %+v", archivedPane.Props)
	}
	if archivedPane.StringProp("sessionId") != "sess-abc" || archivedPane.StringProp("transcriptPath") != "/tmp/claude/sess-abc.jsonl" {
		t.Fatalf("session info not stamped onto pane: %+v", archivedPane.Props)
	}
	if res.Report == nil || res.Report.Page.ID != "daily-sessions-"+now.Local().Format("2006-01-02") {
		t.Fatalf("expected daily sessions page generated, got %+v", res.Report)
	}
	body := res.Report.Page.StringProp("body")
	if strings.Contains(body, "file://") || !strings.Contains(body, "/md/files/tmp/claude/sess-abc.jsonl") {
		t.Fatalf("transcript link must use /md/files/... and never file://:\n%s", body)
	}
	if !strings.Contains(body, "## Alpha") || !strings.Contains(body, "### Ship Nightly") || !strings.Contains(body, "Completed feature cleanly") {
		t.Fatalf("daily report missing expected grouping or summary:\n%s", body)
	}

	// Direct GenerateReport also reuses summaries with 0 LLM calls.
	rep2, err := dailysessions.GenerateReport(ctx, st, nil, dailysessions.ReportOptions{Date: now.Local().Format("2006-01-02"), SummarizeMissing: true, Now: now})
	if err != nil {
		t.Fatalf("GenerateReport: %v", err)
	}
	if llmCalls != 0 || rep2.ReusedSummaries == 0 {
		t.Fatalf("expected summary reuse without LLM calls, calls=%d reused=%d", llmCalls, rep2.ReusedSummaries)
	}
}

func TestArchiveDoneRespectsDisabledSettingAndForce(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "panes.nightly_archive_enabled"}, "value", false)

	res, err := ArchiveDone(ctx, st, nil, ArchiveOptions{})
	if err != nil {
		t.Fatalf("ArchiveDone disabled: %v", err)
	}
	if !res.SkippedDisabled {
		t.Fatalf("expected SkippedDisabled=true when setting is false")
	}

	resForce, err := ArchiveDone(ctx, st, nil, ArchiveOptions{Force: true, DryRun: true})
	if err != nil {
		t.Fatalf("ArchiveDone force: %v", err)
	}
	if resForce.SkippedDisabled {
		t.Fatalf("expected force=true to bypass disabled setting")
	}
}

// livePanes is a multiplexer with panes that a test can type into.
type livePanes struct {
	mux.Backend
	panes  map[string]mux.PaneInfo
	closed []string
}

func (l *livePanes) Get(id string) (mux.PaneInfo, bool) { p, ok := l.panes[id]; return p, ok }
func (l *livePanes) Close(id string) error              { l.closed = append(l.closed, id); return nil }
func (l *livePanes) List() []mux.PaneInfo {
	var out []mux.PaneInfo
	for _, p := range l.panes {
		out = append(out, p)
	}
	return out
}

func TestArchiveDoneLooksAgainAfterASummaryAndKeepsPanesThatAsk(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	_, _ = st.Upsert(ctx, "setting", "summary.mode", map[string]any{"value": "agent"})
	now := time.Now().UTC().Add(2 * time.Hour) // all that is created here is old by then
	live := &livePanes{panes: map[string]mux.PaneInfo{}}
	for _, id := range []string{"quiet", "typed", "asks", "logged"} {
		_, _ = st.Create(ctx, "pane", id, map[string]any{"title": id, "harness": "claude", "runStatus": "idle"})
		_, _ = st.Create(ctx, "turn", "turn-"+id, map[string]any{
			"paneId": id, "harness": "claude", "status": "done", "prompt": "Work", "response": "Done",
			"textState": domain.TextWhole, "overBy": domain.OverByAgent, "promptSource": "hook", "captureSource": "hook",
		})
		live.panes[id] = mux.PaneInfo{ID: id, Alive: true, Status: "idle", LastOutput: now.Add(-time.Hour)}
	}
	_, _ = st.Create(ctx, "decision", "d-open", map[string]any{"title": "Which one?", "status": "open", "direction": "from_agent", "paneId": "asks"})
	_, _ = st.Create(ctx, "question", "q-owner", map[string]any{"title": "How?", "status": "open", "direction": "from_user", "paneId": "logged"})
	defer workers.SetSummaryAgentRunner(func(_ context.Context, req workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
		if req.TargetRef.ID == "typed" { // the owner comes back while the model writes
			p := live.panes["typed"]
			p.Unsent = "wait, one more thing"
			live.panes["typed"] = p
		}
		return workers.AgentSummaryResponse{Stdout: `{"title":"T","summary":"S","outline":"S","status":"done"}`}, nil
	})()

	noReport := false
	res, err := ArchiveDone(ctx, st, live, ArchiveOptions{Now: now, GenerateReport: &noReport})
	if err != nil {
		t.Fatal(err)
	}
	why := map[string]string{}
	for _, s := range res.Skipped {
		why[s.PaneID] = s.Reason
	}
	slices.Sort(live.closed)
	if !slices.Equal(live.closed, []string{"logged", "quiet"}) || why["typed"] != "unsent_input" || why["asks"] != "waiting_for_answer" {
		t.Fatalf("closed %v, skipped %v", live.closed, why)
	}
	if p, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: "typed"}); p.BoolProp("archived") {
		t.Fatal("a pane with unsent text was archived")
	}
}

package domain

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSummaryTagParsingAndPromptHints(t *testing.T) {
	t.Run("ParseAgentSummaryJSON extracts and normalizes tags", func(t *testing.T) {
		raw := `{"title":"Fix Focus Bug","summary":"Fixed focus ring bleed.","bullets":["Updated palette"],"status":"done","nextStep":"Test","tags":["#UI","Bug","  perf  ","ui","Navigation","extra-fifth"]}`
		got, err := ParseAgentSummaryJSON(raw)
		if err != nil {
			t.Fatalf("ParseAgentSummaryJSON: %v", err)
		}
		want := []string{"ui", "bug", "perf", "navigation"}
		if !slices.Equal(got.Tags, want) {
			t.Fatalf("Tags = %v, want %v", got.Tags, want)
		}
	})

	t.Run("ParseAgentSummaryJSON supports comma-separated tags string", func(t *testing.T) {
		raw := `{"title":"Lane Work","summary":"Added lane scope.","tags":"#lanes, summary, BUG"}`
		got, err := ParseAgentSummaryJSON(raw)
		if err != nil {
			t.Fatalf("ParseAgentSummaryJSON: %v", err)
		}
		want := []string{"lanes", "summary", "bug"}
		if !slices.Equal(got.Tags, want) {
			t.Fatalf("Tags = %v, want %v", got.Tags, want)
		}
	})

	t.Run("BuildSummaryPrompt injects canonical and existing tag hints", func(t *testing.T) {
		prompt := BuildSummaryPrompt(SummaryPromptInput{
			Scope:        SummaryScopeTurn,
			TargetRef:    Ref{Kind: "turn", ID: "tr-1"},
			TargetTitle:  "Fix race condition",
			WriteMode:    SummaryWriteJSON,
			ExistingTags: []string{"turn", "pane", "ai", "billing", "onboarding"},
			ContextBlock: "Fixed mutex race in store",
		})
		for _, want := range []string{`"tags":["tag1","tag2"]`, "tasks", "navigation", "billing", "onboarding"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("JSON prompt missing %q:\n%s", want, prompt)
			}
		}

		mcpPrompt := BuildSummaryPrompt(SummaryPromptInput{
			Scope:     SummaryScopeLane,
			TargetRef: Ref{Kind: "lane", ID: "lane-1"},
			WriteMode: SummaryWriteMCP,
			ReportID:  "rep-1",
		})
		if !strings.Contains(mcpPrompt, "`tags`") || !strings.Contains(mcpPrompt, `"tags": ["..."]`) {
			t.Fatalf("MCP prompt missing tags instructions:\n%s", mcpPrompt)
		}
	})
}

func TestInferHeuristicTagsAndMergeSemantics(t *testing.T) {
	t.Run("infers canonical tags and reuses existing workspace tags", func(t *testing.T) {
		tags := InferHeuristicTags(
			"Fix TUI focus modal crash",
			"Resolved a panic in the viewport renderer and added debounce optimization for billing sync.",
			[]string{"billing", "turn", "pane"},
		)
		if len(tags) == 0 || len(tags) > MaxAutoTags {
			t.Fatalf("expected 1..%d tags, got %v", MaxAutoTags, tags)
		}
		for _, mustHave := range []string{"bug", "ui"} {
			if !slices.Contains(tags, mustHave) {
				t.Fatalf("expected %q in inferred tags %v", mustHave, tags)
			}
		}
		for _, forbidden := range []string{"turn", "pane", "ai"} {
			if slices.Contains(tags, forbidden) {
				t.Fatalf("structural tag %q must never be inferred: %v", forbidden, tags)
			}
		}
	})

	t.Run("extracts explicit hashtags while ignoring hex colors and issue numbers", func(t *testing.T) {
		tags := InferHeuristicTags(
			"Update #attachments upload #123",
			"Use color #ff00aa and #abc on preview badge for #perf",
			nil,
		)
		if !slices.Contains(tags, "attachments") || !slices.Contains(tags, "perf") {
			t.Fatalf("expected explicit hashtags in %v", tags)
		}
		for _, bad := range []string{"123", "ff00aa", "abc"} {
			if slices.Contains(tags, bad) {
				t.Fatalf("unexpected non-tag %q in %v", bad, tags)
			}
		}
	})

	t.Run("MergeRecordTags is non-destructive and case-insensitive", func(t *testing.T) {
		merged, changed := MergeRecordTags([]string{"ai", "turn", "ExistingTag"}, []string{"existingtag", "ui", "#bug"})
		if !changed {
			t.Fatal("expected changed=true when adding new tags")
		}
		want := []string{"ExistingTag", "ai", "bug", "turn", "ui"}
		if !slices.Equal(merged, want) {
			t.Fatalf("merged = %v, want %v", merged, want)
		}
		merged2, changed2 := MergeRecordTags(merged, []string{"BUG", "ui"})
		if changed2 {
			t.Fatalf("expected changed=false on duplicate merge, got %v", merged2)
		}
	})

	t.Run("FilterSemanticTags strips structural tags", func(t *testing.T) {
		got := FilterSemanticTags([]string{"turn", "pane", "ai", "task", "lane", "summary_report", "#UI", "Perf"})
		want := []string{"ui", "perf"}
		if !slices.Equal(got, want) {
			t.Fatalf("FilterSemanticTags = %v, want %v", got, want)
		}
	})

	t.Run("BuildOutgoingPromptSummary extracts clean first line", func(t *testing.T) {
		got := BuildOutgoingPromptSummary("## Implement auto-tagging for lanes\nDetails follow on line 2")
		if got != "Implement auto-tagging for lanes" {
			t.Fatalf("BuildOutgoingPromptSummary = %q", got)
		}
	})
}

func TestLaneSummaryReportAndScopeNormalization(t *testing.T) {
	if got := NormalizeSummaryScope("LANE"); got != SummaryScopeLane {
		t.Fatalf("NormalizeSummaryScope(LANE) = %q, want %q", got, SummaryScopeLane)
	}

	now := time.Now()
	rootLane := Record{
		ID: "lane-root", Kind: "lane", CreatedAt: now,
		Props: map[string]any{"title": "Wave 4 Summary Engine", "laneStatus": "running", "wave": "4", "branch": "feat/summary-tags", "summary": "Coordinating auto-tagger workers"},
	}
	childDone := Record{
		ID: "lane-c1", Kind: "lane", CreatedAt: now.Add(time.Second),
		Props: map[string]any{"title": "Domain Tags", "laneStatus": "done", "parentId": "lane-root", "taskId": "t-1"},
	}
	childRun := Record{
		ID: "lane-c2", Kind: "lane", CreatedAt: now.Add(2 * time.Second),
		Props: map[string]any{"title": "Dispatch Wiring", "laneStatus": "running", "parentId": "lane-root", "paneId": "p-1"},
	}
	task := Record{ID: "t-1", Kind: "task", Props: map[string]any{"title": "Ship Auto-Tagger", "status": "in_progress"}}
	pane := Record{ID: "p-1", Kind: "pane", Props: map[string]any{"title": "Worker B2", "runStatus": "running", "taskId": "t-1"}}
	turn := Record{ID: "tr-1", Kind: "turn", CreatedAt: now.Add(3 * time.Second), Props: map[string]any{"prompt": "Add lane summary", "response": "Added.", "summary": "Lane summary added", "textState": "whole", "promptSource": "hook", "captureSource": "hook", "paneId": "p-1", "taskId": "t-1", "status": "done"}}
	svc := Record{ID: "svc-1", Kind: "service", Props: map[string]any{"title": "Dev Server", "url": "http://localhost:8080", "status": "running", "paneId": "p-1"}}

	in := AssembleLaneSummaryInput(
		rootLane, "Mabuchii",
		nil, nil,
		[]Record{rootLane, childDone, childRun},
		[]Record{task},
		[]Record{pane},
		[]Record{turn},
		nil, nil, []Record{svc},
	)
	if len(in.ChildLanes) != 2 || len(in.Tasks) != 1 || len(in.Panes) != 1 || len(in.Turns) != 1 || len(in.RunningServices) != 1 {
		t.Fatalf("unexpected AssembleLaneSummaryInput counts: children=%d tasks=%d panes=%d turns=%d svcs=%d",
			len(in.ChildLanes), len(in.Tasks), len(in.Panes), len(in.Turns), len(in.RunningServices))
	}

	rep := BuildLaneSummaryReport(in)
	for _, want := range []string{
		"Wave 4 Summary Engine", "(wave 4)", "1/2 done", "feat/summary-tags",
		"Ship Auto-Tagger", "Worker B2", "Lane summary added", "http://localhost:8080",
	} {
		if !strings.Contains(rep.Body, want) {
			t.Fatalf("lane summary report missing %q:\n%s", want, rep.Body)
		}
	}
	if len(rep.TurnIDs) != 1 || rep.TurnIDs[0] != "tr-1" || rep.ServiceCount != 1 {
		t.Fatalf("unexpected lane report metadata: %+v", rep)
	}
	ctxText := RenderLaneSummaryContext(in)
	if !strings.Contains(ctxText, "Coordinating auto-tagger workers") {
		t.Fatalf("RenderLaneSummaryContext missing lane notes:\n%s", ctxText)
	}
}

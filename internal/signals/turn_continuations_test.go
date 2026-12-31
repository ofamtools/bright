package signals

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
)

func TestSplitContinuationsFlatChainPhasesAndUnread(t *testing.T) {
	p := newHookPane(t)
	ctx := context.Background()

	p.typed("t1", "ship the feature")
	p.prompt("a", "ship the feature")
	p.stop("a", "Step 1 done.")

	// Duplicate Stop event must not create a duplicate child turn.
	p.stop("a", "Step 1 done.")
	if len(p.turns(1)) != 1 {
		t.Fatalf("duplicate stop created extra turn")
	}

	// Mark root read to verify follow-up updates arrive as freshly unread.
	p.set("turn", "t1", map[string]any{"unread": false})

	// Second reply: root upgrades to start; child 1 becomes end with parentId=root.
	p.prompt("b", "<task-notification>tests started</task-notification>")
	p.stop("b", "Step 2 running tests.")
	turns := p.turns(2)
	root, child1 := turns[0], turns[1]
	if root.ID != "t1" || root.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseStart || root.BoolProp(domain.HookOpenProp) {
		t.Fatalf("root after 2nd reply = %v", root.Props)
	}
	if child1.StringProp(domain.TurnParentIDProp) != root.ID ||
		child1.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseEnd ||
		child1.IntProp(domain.TurnReplyIndexProp) != 1 ||
		child1.StringProp("prompt") != domain.FormatContinuedPrompt("ship the feature") ||
		child1.Title() != "ship the feature" ||
		child1.StringProp("response") != "Step 2 running tests." ||
		!child1.BoolProp("unread") ||
		child1.StringProp(domain.TextStateProp) != domain.TextWhole {
		t.Fatalf("child1 = %v", child1.Props)
	}

	// Third reply: child1 demotes from end -> update; child2 points flatly to root (no nested grandchild!).
	p.prompt("c", "<task-notification>tests finished</task-notification>")
	p.stop("c", "All green and ready.")
	turns = p.turns(3)
	root, child1, child2 := turns[0], turns[1], turns[2]
	if root.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseStart {
		t.Fatalf("root phase = %q, want start", root.StringProp(domain.TurnPhaseProp))
	}
	if child1.StringProp(domain.TurnParentIDProp) != root.ID ||
		child1.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseUpdate ||
		child1.BoolProp(domain.HookOpenProp) {
		t.Fatalf("child1 not demoted to update: %v", child1.Props)
	}
	if child2.StringProp(domain.TurnParentIDProp) != root.ID ||
		child2.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseEnd ||
		child2.IntProp(domain.TurnReplyIndexProp) != 2 ||
		child2.StringProp("prompt") != domain.FormatContinuedPrompt("ship the feature") ||
		child2.Title() != "ship the feature" ||
		child2.StringProp("response") != "All green and ready." ||
		!child2.BoolProp("unread") {
		t.Fatalf("child2 = %v", child2.Props)
	}

	// Summary & topic queries skip intermediate "update" sub-turns, keeping "start" and "end".
	since := time.Now().Add(-time.Hour)
	now := time.Now().Add(time.Minute)
	toSum, err := p.st.TurnsToSummarize(ctx, since, now, 20)
	if err != nil {
		t.Fatalf("TurnsToSummarize: %v", err)
	}
	for _, tr := range toSum {
		if tr.ID == child1.ID {
			t.Errorf("intermediate update turn %s should be skipped by TurnsToSummarize", tr.ID)
		}
	}
	toSort, err := p.st.TurnsToSort(ctx, since, now, 20)
	if err != nil {
		t.Fatalf("TurnsToSort: %v", err)
	}
	for _, tr := range toSort {
		if tr.ID == child1.ID {
			t.Errorf("intermediate update turn %s should be skipped by TurnsToSort", tr.ID)
		}
	}
}

func TestSplitContinuationsOptOutUsesLegacyJoinAnswers(t *testing.T) {
	p := newHookPane(t)
	ctx := context.Background()
	if _, err := p.st.Create(ctx, "setting", domain.TurnSplitContinuationsSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}

	p.typed("t1", "deploy staging")
	p.prompt("a", "deploy staging")
	p.stop("a", "Build started.")
	p.prompt("b", "<task-notification>done</task-notification>")
	p.stop("b", "Staging deployed.")

	turns := p.turns(1)
	replies := domain.Replies(turns[0].StringProp("response"))
	if strings.Join(replies, "|") != "Build started.|Staging deployed." {
		t.Fatalf("legacy opt-out replies = %q, want joined replies", replies)
	}
}

func TestTranscriptSettlerSplitsMultiReplyWithoutDuplicates(t *testing.T) {
	p, home := atHome(t)
	ctx := context.Background()
	talk := faketalk.New(t, home, "s1")

	p.atRest("t1", "analyze logs")
	talk.Ask("p1", "analyze logs", time.Now())
	talk.Answer("m1", "First pass complete.")
	talk.Answer("m2", "Found two warnings.")
	talk.Answer("m3", "All clear now.")

	p.ex.Settle(ctx, "p")
	turns := p.turns(3)
	root, c1, c2 := turns[0], turns[1], turns[2]
	if root.ID != "t1" || root.StringProp("response") != "First pass complete." || root.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseStart {
		t.Fatalf("root = %v", root.Props)
	}
	if c1.StringProp(domain.TurnParentIDProp) != root.ID ||
		c1.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseUpdate ||
		c1.IntProp(domain.TurnReplyIndexProp) != 1 ||
		c1.StringProp("response") != "Found two warnings." ||
		c1.StringProp("captureSource") != domain.FromTranscript ||
		!c1.BoolProp("unread") {
		t.Fatalf("c1 = %v", c1.Props)
	}
	if c2.StringProp(domain.TurnParentIDProp) != root.ID ||
		c2.StringProp(domain.TurnPhaseProp) != domain.TurnPhaseEnd ||
		c2.IntProp(domain.TurnReplyIndexProp) != 2 ||
		c2.StringProp("response") != "All clear now." ||
		c2.StringProp("captureSource") != domain.FromTranscript ||
		!c2.BoolProp("unread") {
		t.Fatalf("c2 = %v", c2.Props)
	}

	// Re-settling must never duplicate existing child turns.
	p.ex.Settle(ctx, "p")
	p.turns(3)
}

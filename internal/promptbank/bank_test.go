package promptbank

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMergeRecordsDedupesMirroredDictations(t *testing.T) {
	prompts := []domain.Record{
		{Kind: "prompt", ID: "p1", Props: map[string]any{"title": "Review PR", "body": "Check diff", "category": "review"}},
		{Kind: "prompt", ID: "p2", Props: map[string]any{"title": "Voice note", "body": "Fix the race", "source": "dictation", "dictationId": "d1", "tags": []string{"dictation"}}},
		{Kind: "prompt", ID: "p-arch", Props: map[string]any{"title": "Archived", "archived": true}},
	}
	dictations := []domain.Record{
		{Kind: domain.DictationKind, ID: "d1", Props: map[string]any{"title": "Voice note", "transcript": "Fix the race", "promptId": "p2"}},
		{Kind: domain.DictationKind, ID: "d2", Props: map[string]any{"title": "Legacy voice", "transcript": "Check logs"}},
		{Kind: domain.DictationKind, ID: "d-arch", Props: map[string]any{"title": "Old", "archived": true}},
	}

	got := MergeRecords(prompts, dictations)
	if len(got) != 3 {
		t.Fatalf("merged len = %d, want 3 (p1, p2, d2): %+v", len(got), got)
	}
	if got[0].ID != "p1" || got[1].ID != "p2" || got[2].ID != "d2" {
		t.Fatalf("unexpected merged IDs: %s, %s, %s", got[0].ID, got[1].ID, got[2].ID)
	}
}

func TestPickerItemsIncludeRecordActionAndDictationBadges(t *testing.T) {
	prompts := []domain.Record{
		{Kind: "prompt", ID: "p1", Props: map[string]any{"title": "Voice", "body": "Ship it", "source": "dictation"}},
		{Kind: "prompt", ID: "p2", Props: map[string]any{"title": "Plan", "body": "Break down", "category": "general"}},
	}
	items, byID := PickerItems(prompts, nil, func(r domain.Record) bool { return r.ID == "p2" }, true)
	if len(items) != 3 {
		t.Fatalf("items len = %d, want 3", len(items))
	}
	if items[0].ID != RecordActionID {
		t.Fatalf("first item = %q, want %q", items[0].ID, RecordActionID)
	}
	if !strings.Contains(items[1].Badge, "dictation") || items[1].Color != "emerald" {
		t.Fatalf("dictation item badge/color = %q/%q, want dictation/emerald", items[1].Badge, items[1].Color)
	}
	if !strings.HasPrefix(items[2].Badge, "★ ") {
		t.Fatalf("starred prompt badge = %q, want star prefix", items[2].Badge)
	}
	if _, ok := byID["prompt:p1"]; !ok {
		t.Fatalf("byID missing prompt:p1")
	}
}

func TestRedispatchAndDestinationItems(t *testing.T) {
	rd := RedispatchItems("Worker Alpha")
	if len(rd) != 2 || rd[0].ID != "notify" || rd[1].ID != "spawn" {
		t.Fatalf("unexpected redispatch items: %+v", rd)
	}
	if !strings.Contains(rd[0].Label, "Worker Alpha") || !strings.Contains(rd[1].Detail, "Worker Alpha") {
		t.Fatalf("redispatch items should name peer pane: %+v", rd)
	}
	dests := DestinationItems([]PaneOption{{ID: "p1", Title: "Claude", Harness: "claude"}})
	if len(dests) != 2 || dests[0].ID != "pane:p1" || dests[1].ID != "clipboard" {
		t.Fatalf("unexpected destination items: %+v", dests)
	}
	if got := SendHint("composer", "p1"); !strings.Contains(got, "composer") {
		t.Fatalf("SendHint(composer) = %q", got)
	}
	if got := SendHint("", "Worker"); !strings.Contains(got, "Worker") {
		t.Fatalf("SendHint(pane) = %q", got)
	}
}

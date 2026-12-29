package autofill

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/notice"
)

func TestComputeAppliesAllActiveFiltersAndOptOut(t *testing.T) {
	sc := domain.NounSchema{
		Kind: "task",
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "status", Type: domain.PropEnum, Options: []string{"todo", "in_progress", "done"}},
			{Name: "priority", Type: domain.PropEnum, Options: []string{"p0", "p1", "p2", "p3"}},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			{Name: "tags", Type: domain.PropTags},
			{Name: "todayDate", Type: domain.PropString},
		},
	}

	res := Compute(Input{
		Enabled:         true,
		Kind:            "task",
		Schema:          sc,
		TodayDate:       "2026-12-29",
		ActiveProjectID: "proj-bright",
		ActiveTag:       "urgent",
		Scope:           domain.ScopeSpec{ID: "sc-1", Active: true, Tags: []string{"wave"}},
		HasScope:        true,
		TasksViewID:     "active",
		QueryConditions: []domain.QueryCondition{{Field: "priority", Op: "=", Value: "p1"}},
	})

	if res.Values["todayDate"] != "2026-12-29" || !res.AutoFields["todayDate"] {
		t.Fatalf("todayDate preset = %v (auto=%v)", res.Values["todayDate"], res.AutoFields["todayDate"])
	}
	if res.Values["projectId"] != "proj-bright" || !res.AutoFields["projectId"] {
		t.Fatalf("projectId preset = %v", res.Values["projectId"])
	}
	if res.Values["status"] != "in_progress" || !res.AutoFields["status"] {
		t.Fatalf("status preset = %v", res.Values["status"])
	}
	if res.Values["priority"] != "p1" || !res.AutoFields["priority"] {
		t.Fatalf("priority query preset = %v", res.Values["priority"])
	}
	tags := domain.Strings(res.Values["tags"])
	if !slices.Contains(tags, "urgent") || !slices.Contains(tags, "wave") {
		t.Fatalf("tags = %v, want urgent and wave", tags)
	}
	msg, tone := res.Notice()
	if tone != notice.ToneAmber || !strings.Contains(msg, "Pre-set from active filter:") {
		t.Fatalf("notice = (%q, %q)", msg, tone)
	}

	// Opt-out disables all automatic filter filling.
	off := Compute(Input{
		Enabled:         false,
		Kind:            "task",
		Schema:          sc,
		TodayDate:       "2026-12-29",
		ActiveProjectID: "proj-bright",
		ActiveTag:       "urgent",
		TasksViewID:     "active",
	})
	if len(off.AutoFields) != 0 || len(off.Reasons) != 0 {
		t.Fatalf("opt-out should produce empty autofill, got %+v", off)
	}
}

func TestEmptyTargetDetectionAndNotice(t *testing.T) {
	blankTask := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "  ", "body": ""}}
	spacerTask := domain.Record{Kind: "task", ID: "t2", Props: map[string]any{"title": "ignored", "spacer": true}}
	fullTask := domain.Record{Kind: "task", ID: "t3", Props: map[string]any{"title": "Real task"}}
	blankCI := domain.Record{Kind: "checklist_item", ID: "ci1", Props: map[string]any{}}
	blankLink := domain.Record{Kind: "link", ID: "l1", Props: map[string]any{}}

	if !IsEmptyTarget(blankTask) || !IsEmptyTarget(spacerTask) || !IsEmptyTarget(blankCI) {
		t.Fatalf("expected blank/spacer tasks and checklist items detected as empty")
	}
	if IsEmptyTarget(fullTask) || IsEmptyTarget(blankLink) {
		t.Fatalf("non-blank task or non-outline kind must not trigger empty notice")
	}
	msg, tone := EmptyNotice(true, blankTask)
	if msg != EmptyRecordNoticeText || tone != notice.ToneRose {
		t.Fatalf("EmptyNotice(true) = (%q, %q)", msg, tone)
	}
	if msgOff, _ := EmptyNotice(false, blankTask); msgOff != "" {
		t.Fatalf("EmptyNotice(false) = %q, want empty", msgOff)
	}
}

func TestParseSingleProjectChoice(t *testing.T) {
	if got := ParseSingleProjectChoice(""); len(got) != 0 {
		t.Fatalf("empty choice = %v, want nil", got)
	}
	if got := ParseSingleProjectChoice("__create__:Gamma"); !slices.Equal(got, []string{"Gamma"}) {
		t.Fatalf("create choice = %v, want [Gamma]", got)
	}
	if got := ParseSingleProjectChoice("proj-bright"); !slices.Equal(got, []string{"proj-bright"}) {
		t.Fatalf("id choice = %v, want [proj-bright]", got)
	}
}

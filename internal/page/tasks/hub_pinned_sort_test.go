package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

func TestHubPreviewKindExpandedAlignsPinnedRowsAndHeading(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	mkDoc := func(id, title string, min int, pinned, starred bool) domain.Record {
		r := rec("document", id, map[string]any{
			"title":   title,
			"taskId":  "t1",
			"pinned":  pinned,
			"starred": starred,
		})
		r.CreatedAt = t0.Add(time.Duration(min) * time.Minute)
		r.UpdatedAt = r.CreatedAt
		return r
	}

	for _, style := range []string{"modern", "classic"} {
		t.Run(style, func(t *testing.T) {
			s := newFakeSnap()
			s.flags["ui.artifacts_by_kind"] = true
			if style == "classic" {
				s.records["setting"] = []domain.Record{
					rec("setting", "ui.tasks_hub_style", map[string]any{"value": "classic"}),
				}
			}
			s.records["task"] = []domain.Record{
				rec("task", "t1", map[string]any{"title": "Artifact Hub", "status": "in_progress", "level": 1}),
			}
			// Put non-pinned, newer rows BEFORE pinned and starred rows in store order.
			s.records["document"] = []domain.Record{
				mkDoc("d-new-1", "Newest Plain 1", 60, false, false),
				mkDoc("d-new-2", "Newest Plain 2", 50, false, false),
				mkDoc("d-star", "Starred Older", 20, false, true),
				mkDoc("d-pin", "Pinned Oldest", 10, true, true),
				mkDoc("d-new-3", "Newest Plain 3", 40, false, false),
				mkDoc("d-new-4", "Newest Plain 4", 30, false, false),
			}

			fullSpec, _ := Specs()
			p := fullSpec.New().(*Page)
			p.Do(FocusHub(0), s)
			p.hubExpandedKind["document"] = true

			sections := p.sections("t1", p.index.of(s)["t1"], s)
			var docSec hubSection
			found := false
			for _, sec := range sections {
				if sec.kind == "document" {
					docSec = sec
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("missing expanded document section: %+v", sections)
			}
			// Expanded section rows must match paged.rows() exactly, with pinned first, then starred, then plain.
			var gotIDs, pagedIDs []string
			for _, r := range docSec.rows {
				gotIDs = append(gotIDs, r.ID)
			}
			for _, r := range docSec.paged.rows() {
				pagedIDs = append(pagedIDs, r.ID)
			}
			if !slices.Equal(gotIDs, pagedIDs) {
				t.Fatalf("expanded sec.rows=%v != sec.paged.rows()=%v", gotIDs, pagedIDs)
			}
			if len(gotIDs) != 6 || gotIDs[0] != "d-pin" || gotIDs[1] != "d-star" {
				t.Fatalf("expected pinned then starred at top of expanded section, got %v", gotIDs)
			}

			// Rendered lines must place "PINNED (1)" directly above "Pinned Oldest", never above a plain row.
			hl := p.buildHubList("t1", 90, 40, p.index.of(s)["t1"], render.DefaultPalette(), s)
			pinHeadIdx := -1
			for i, ln := range hl.lines {
				if strings.Contains(ln.text, "PINNED (1)") {
					pinHeadIdx = i
					break
				}
			}
			if pinHeadIdx < 0 || pinHeadIdx+1 >= len(hl.lines) {
				t.Fatalf("expected PINNED (1) heading in expanded hub list; lines=%+v", hl.lines)
			}
			if next := hl.lines[pinHeadIdx+1]; next.text != "Pinned Oldest" {
				t.Fatalf("row immediately under PINNED (1) = %q, want %q", next.text, "Pinned Oldest")
			}
		})
	}
}

func TestHubOverviewCombinedArtifactsKeepsPinnedAndStarredOnTop(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	mkRec := func(kind, id, title string, min int, pinned, starred bool) domain.Record {
		r := rec(kind, id, map[string]any{
			"title":   title,
			"taskId":  "t1",
			"pinned":  pinned,
			"starred": starred,
		})
		r.CreatedAt = t0.Add(time.Duration(min) * time.Minute)
		r.UpdatedAt = r.CreatedAt
		return r
	}

	s := newFakeSnap()
	s.flags["ui.artifacts_by_kind"] = false
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Combined Overview", "status": "in_progress", "level": 1}),
	}
	s.records["document"] = []domain.Record{
		mkRec("document", "d-plain-1", "Plain Doc 1", 90, false, false),
		mkRec("document", "d-plain-2", "Plain Doc 2", 80, false, false),
		mkRec("document", "d-plain-3", "Plain Doc 3", 70, false, false),
		mkRec("document", "d-plain-4", "Plain Doc 4", 60, false, false),
		mkRec("document", "d-pin-old", "Pinned Old Doc", 10, true, true),
		mkRec("document", "d-pin-new", "Pinned New Doc", 20, true, true),
	}
	s.records["link"] = []domain.Record{
		mkRec("link", "l-star", "Starred Link", 15, false, true),
		mkRec("link", "l-plain", "Plain Link", 85, false, false),
	}

	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	p.Do(FocusHub(0), s)

	rows := p.hubRows(s.records["task"][0], s)
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	// Preview takes top 4: pinned (newest UpdatedAt first), then starred, then newest plain.
	want := []string{"d-pin-new", "d-pin-old", "l-star", "d-plain-1"}
	if !slices.Equal(ids, want) {
		t.Fatalf("Overview combined preview rows = %v, want %v", ids, want)
	}
}

func TestHubArtifactsTabCountsStrictPinnedAndFloatsStarred(t *testing.T) {
	s := newFakeSnap()
	s.flags["ui.artifacts_by_kind"] = true
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Artifacts Tab", "status": "in_progress", "level": 1}),
	}
	s.records["document"] = []domain.Record{
		rec("document", "d-plain-1", map[string]any{"title": "Plain 1", "taskId": "t1"}),
		rec("document", "d-star", map[string]any{"title": "Starred Only", "taskId": "t1", "starred": true}),
		rec("document", "d-pin", map[string]any{"title": "Pinned Item", "taskId": "t1", "pinned": true, "starred": true}),
		rec("document", "d-plain-2", map[string]any{"title": "Plain 2", "taskId": "t1"}),
	}

	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	p.Do(FocusHub(artifactTab), s)

	sections := p.sections("t1", p.index.of(s)["t1"], s)
	if len(sections) != 1 {
		t.Fatalf("expected 1 document section, got %d", len(sections))
	}
	if len(sections[0].paged.pinned) != 1 {
		t.Fatalf("PINNED count = %d, want 1 (strictly pinned==true)", len(sections[0].paged.pinned))
	}
	var gotIDs []string
	for _, r := range sections[0].rows {
		gotIDs = append(gotIDs, r.ID)
	}
	want := []string{"d-pin", "d-star", "d-plain-1", "d-plain-2"}
	if !slices.Equal(gotIDs, want) {
		t.Fatalf("Artifacts tab order = %v, want %v", gotIDs, want)
	}
}

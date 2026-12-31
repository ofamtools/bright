package system

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type systemSnap struct {
	page.Snapshot
	recs  map[domain.Ref]domain.Record
	panes map[string]string
	now   time.Time
}

func (s systemSnap) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := s.recs[ref]
	return rec, ok
}
func (s systemSnap) Now() time.Time { return s.now }
func (s systemSnap) PaneTitle(id string) string {
	return s.panes[id]
}
func (s systemSnap) Flag(_ string, fallback bool) bool { return fallback }
func (s systemSnap) Search() string                    { return "" }
func (s systemSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.FilterModeSpec{}
}

func TestInspectorExposesSystemSourceRecordAndRowAbout(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	srcRec := domain.Record{
		Kind:  domain.SystemSourceKind,
		ID:    "o-df",
		Props: map[string]any{"title": "Disk Inspector", "part": domain.PartDisk, "enabled": true},
	}
	snap := systemSnap{
		now:   now,
		recs:  map[domain.Ref]domain.Record{srcRec.Ref(): srcRec},
		panes: map[string]string{"pane-1": "Worker Pane"},
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 40}, snap)

	// Empty / loading state still yields an About card.
	if f := p.Facts(snap); f.HasFocused || f.About == nil || f.About.Title == "" {
		t.Fatalf("empty rows Facts = HasFocused:%v About:%+v, want About card", f.HasFocused, f.About)
	}

	p.Do(page.ShowSystem{View: domain.SystemView{
		Meters: []domain.SystemMeter{
			{Part: domain.PartCPU, Name: "CPU", Percent: 42, Note: "42% busy", Known: true},
			{Part: domain.PartDisk, Name: "Disk", Percent: 78, Note: "120G free", Known: true, Level: "warn"},
		},
		Rows: []domain.SystemRow{
			{
				ID: "proc-1", Name: "gopls", PID: 4242, CPU: 18.5, Bytes: 512 << 20,
				Started: now.Add(-10 * time.Minute), PaneID: "pane-1",
				Purpose: "Go language server", Belongs: "Worker Pane",
				Safety: domain.SystemCareful, Reason: "restarts on next edit",
				Verbs: []string{domain.SystemStop},
			},
			{
				ID: domain.SystemToolRow + "o-df", Source: "o-df", Part: domain.PartDisk,
				Name: "Disk Inspector", Safety: domain.SystemKeep, Reason: "external tool",
			},
		},
	}}, snap)

	// Process row -> About card with PID/CPU/Memory/Pane facts.
	f := p.Facts(snap)
	if f.HasFocused {
		t.Fatalf("process row should use About card, got Focused=%+v", f.Focused)
	}
	if f.About == nil || f.About.Title != "gopls" || !strings.Contains(f.About.Line, domain.SystemCareful) {
		t.Fatalf("process About = %+v", f.About)
	}
	if !hasFact(f.About.Facts, "PID", "4242") || !hasFact(f.About.Facts, "Pane", "Worker Pane") {
		t.Fatalf("process About missing expected facts: %+v", f.About.Facts)
	}

	// Left rail (parts) -> About card for focused meter.
	p.Do(page.Command{Name: "parts"}, snap)
	pf := p.Facts(snap)
	if pf.HasFocused || pf.About == nil || pf.About.Title != "CPU" || !hasFact(pf.About.Facts, "Usage", "42%") {
		t.Fatalf("parts About = %+v", pf.About)
	}

	// Disk tab with system_source tool row -> real domain.Record!
	p.Do(page.ShowSystemPart{Part: domain.PartDisk}, snap)
	p.Do(page.Command{Name: "in"}, snap)
	sf := p.Facts(snap)
	if !sf.HasFocused || sf.Focused.Kind != domain.SystemSourceKind || sf.Focused.ID != "o-df" {
		t.Fatalf("system_source row Facts = HasFocused:%v Focused:%+v, want system_source:o-df", sf.HasFocused, sf.Focused)
	}
}

func hasFact(facts [][2]string, key, wantSub string) bool {
	for _, f := range facts {
		if f[0] == key && strings.Contains(f[1], wantSub) {
			return true
		}
	}
	return false
}

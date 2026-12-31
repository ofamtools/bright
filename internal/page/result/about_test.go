package result

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type resultSnap struct {
	page.Snapshot
	now time.Time
}

func (s resultSnap) Now() time.Time                         { return s.now }
func (resultSnap) Flag(_ string, fallback bool) bool        { return fallback }
func (resultSnap) FilterMode(string) domain.FilterModeSpec  { return domain.FilterModeSpec{ID: "all"} }
func (resultSnap) Schemas() []domain.NounSchema             { return nil }
func (resultSnap) Record(domain.Ref) (domain.Record, bool)  { return domain.Record{}, false }
func (resultSnap) Current(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (resultSnap) Label(ref domain.Ref) string              { return ref.ID }
func (resultSnap) Style(string) (string, string)            { return "•", "cyan" }
func (resultSnap) Version() int64                           { return 1 }

func TestInspectorAboutInReaderAndEmptyResult(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	snap := resultSnap{now: now}

	p := Spec().New().(*Page)

	// Before any answer -> About card explaining empty state.
	if f := p.Facts(snap); f.HasFocused || f.About == nil || f.About.Title != "Result" {
		t.Fatalf("empty Result Facts = HasFocused:%v About:%+v", f.HasFocused, f.About)
	}

	// Plain text answer -> Result reader mode -> About card with action metadata.
	p.Do(page.Answered{Answer: page.Answer{
		Action:  "system.status",
		Title:   "System Status",
		Message: "All subsystems healthy",
		Data:    "CPU 12%\nMemory 40%",
		At:      now,
		Shown:   true,
	}}, snap)

	fr := p.Facts(snap)
	if fr.HasFocused || fr.Extra["reading"] != "true" {
		t.Fatalf("text reader Facts = HasFocused:%v reading:%q", fr.HasFocused, fr.Extra["reading"])
	}
	if fr.About == nil || fr.About.Title != "System Status" || fr.About.Line != "All subsystems healthy" {
		t.Fatalf("text reader About = %+v", fr.About)
	}

	// Row detail reader -> About card for focused row.
	p.Do(page.Answered{Answer: page.Answer{
		Action: "custom.list",
		Title:  "Items",
		Data:   []map[string]any{{"title": "Alpha", "status": "ok"}, {"title": "Beta", "status": "warn"}},
		At:     now,
		Shown:  true,
	}}, snap)
	p.Do(page.Command{Name: "open"}, snap)
	frow := p.Facts(snap)
	if frow.HasFocused || frow.About == nil || frow.About.Title != "Alpha" {
		t.Fatalf("row reader Facts = HasFocused:%v About:%+v", frow.HasFocused, frow.About)
	}
}

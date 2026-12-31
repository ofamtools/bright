package noise

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type noiseSnap struct {
	page.Snapshot
	now time.Time
}

func (s noiseSnap) Now() time.Time                        { return s.now }
func (noiseSnap) Search() string                          { return "" }
func (noiseSnap) Flag(_ string, fallback bool) bool       { return fallback }
func (noiseSnap) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (noiseSnap) Records(string) iter.Seq[domain.Record]  { return slices.Values([]domain.Record(nil)) }
func (noiseSnap) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }
func (noiseSnap) Starred(domain.Record) bool              { return false }

func TestReadingTabFocusedSourceReadRecord(t *testing.T) {
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	s := noiseSnap{now: now}
	p := Spec().New().(*Page)

	// Switch to Reading tab before any reads arrive: no focused record.
	p.Do(page.Command{Name: "tab", N: 1}, s)
	if f := p.Facts(s); f.Extra["tab"] != "reading" || f.HasFocused {
		t.Fatalf("empty reading tab = tab:%q hasFocused:%v, want reading / false", f.Extra["tab"], f.HasFocused)
	}

	reads := []domain.SourceRead{
		{
			ID:      42,
			Source:  domain.PullsSource,
			Account: "octocat",
			At:      now.Add(-2 * time.Minute),
			Took:    1250 * time.Millisecond,
			Items:   7,
			Changed: 2,
			Used:    4,
			Left:    4996,
			Max:     5000,
			Note:    "incremental",
		},
		{
			ID:      41,
			Source:  domain.PullsSource,
			Account: "workbot",
			At:      now.Add(-10 * time.Minute),
			Took:    500 * time.Millisecond,
			Error:   "rate limited",
		},
		{
			ID:     43,
			Source: domain.PullsSource,
			At:     now,
			Asked:  true,
			Note:   "by hand",
		},
	}
	p.Do(page.ShowReads{Reads: reads}, s)
	p.Do(page.Settle{W: 120, H: 30}, s)

	// Row 0: ok read.
	f := p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "source_read" || f.Focused.ID != "42" {
		t.Fatalf("row 0 focused = (%v, %s), want source_read:42", f.HasFocused, f.Focused.Ref())
	}
	if f.Focused.Title() != "github read" || f.Focused.StringProp("source") != "github" ||
		f.Focused.StringProp("account") != "octocat" || f.Focused.StringProp("status") != "ok" ||
		f.Focused.IntProp("tookMs") != 1250 || f.Focused.IntProp("items") != 7 ||
		f.Focused.IntProp("changed") != 2 || f.Focused.IntProp("used") != 4 ||
		f.Focused.IntProp("left") != 4996 || f.Focused.IntProp("most") != 5000 ||
		f.Focused.StringProp("note") != "incremental" || f.Focused.StringProp("at") == "" {
		t.Fatalf("row 0 props = %+v", f.Focused.Props)
	}

	// Row 1: failed read.
	p.Do(page.Select{Index: 1}, s)
	f = p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "source_read" || f.Focused.ID != "41" ||
		f.Focused.StringProp("status") != "error" || f.Focused.StringProp("error") != "rate limited" {
		t.Fatalf("row 1 focused = (%v, %+v)", f.HasFocused, f.Focused)
	}

	// Row 2: asked read.
	p.Do(page.Select{Index: 2}, s)
	f = p.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "source_read" || f.Focused.ID != "43" ||
		f.Focused.StringProp("status") != "asked" || !f.Focused.BoolProp("asked") {
		t.Fatalf("row 2 focused = (%v, %+v)", f.HasFocused, f.Focused)
	}
}

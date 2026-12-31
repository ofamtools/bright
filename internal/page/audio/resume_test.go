package audio

import (
	"encoding/json"
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type audioWorld struct {
	page.Snapshot
	dictations []domain.Record
}

func (audioWorld) Flag(_ string, fallback bool) bool { return fallback }

func (w audioWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == domain.DictationKind {
		return slices.Values(w.dictations)
	}
	return slices.Values([]domain.Record(nil))
}

func (w audioWorld) Search() string { return "" }

func (w audioWorld) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}

func TestAudioPageImplementsKeeperAndRoundTrips(t *testing.T) {
	rawPage := Spec().New()
	keeper, ok := rawPage.(page.Keeper)
	if !ok {
		t.Fatalf("audio Page %T does not satisfy page.Keeper", rawPage)
	}

	now := time.Date(2026, 12, 27, 17, 0, 0, 0, time.UTC)
	snap := audioWorld{
		dictations: []domain.Record{
			{Kind: domain.DictationKind, ID: "dict-1", CreatedAt: now, Props: map[string]any{"title": "First note", "transcript": "hello"}},
			{Kind: domain.DictationKind, ID: "dict-2", CreatedAt: now.Add(-time.Minute), Props: map[string]any{"title": "Second note", "transcript": "world"}},
		},
	}
	view := domain.AudioView{
		Outputs: []domain.AudioDevice{
			{ID: "out-1", Name: "Speakers"},
			{ID: "out-2", Name: "Headphones"},
		},
	}

	// 1. Round-trip Output device selection (resumed before ShowAudio arrives, then synced on load).
	p1 := keeper.(*Page)
	p1.Do(page.ShowAudio{View: view}, snap)
	p1.Do(page.ShowAudioPart{Part: domain.AudioPartOutput}, snap)
	p1.Do(page.Select{Index: 1}, snap)

	kept, err := json.Marshal(p1.Keep(snap))
	if err != nil {
		t.Fatalf("marshal kept output state: %v", err)
	}

	p2 := Spec().New().(*Page)
	p2.Resume(kept, snap)
	p2.Do(page.ShowAudio{View: view}, snap)
	f := p2.Facts(snap)
	if f.Extra["part"] != domain.AudioPartOutput || f.Extra["side"] != sideRows || f.Cursor.At != 1 {
		t.Fatalf("after output Resume: part=%q side=%q cursor=%d, want output/rows/1", f.Extra["part"], f.Extra["side"], f.Cursor.At)
	}

	// 2. Round-trip Dictation Bank selection (restores Focused record immediately from Snapshot).
	p1.Do(page.ShowAudioPart{Part: domain.AudioPartBank}, snap)
	p1.Do(page.Select{Index: 1}, snap)

	keptBank, err := json.Marshal(p1.Keep(snap))
	if err != nil {
		t.Fatalf("marshal kept bank state: %v", err)
	}

	p3 := Spec().New().(*Page)
	p3.Resume(keptBank, snap)
	fb := p3.Facts(snap)
	if fb.Extra["part"] != domain.AudioPartBank || fb.Extra["side"] != sideRows || !fb.HasFocused || fb.Focused.ID != "dict-2" {
		t.Fatalf("after bank Resume: part=%q side=%q focused=%+v, want bank/rows/dict-2", fb.Extra["part"], fb.Extra["side"], fb.Focused)
	}

	// 3. Invalid/unknown kept JSON leaves defaults untouched safely.
	p4 := Spec().New().(*Page)
	p4.Resume(json.RawMessage(`{"part":"unknown","side":"bogus"}`), snap)
	fd := p4.Facts(snap)
	if fd.Extra["part"] != domain.AudioPartMedia || fd.Extra["side"] != sideRows {
		t.Fatalf("invalid Resume changed defaults: part=%q side=%q", fd.Extra["part"], fd.Extra["side"])
	}
}

func TestADictationIsFoundFromTheBankItself(t *testing.T) {
	now := time.Now()
	recs := []domain.Record{
		{Kind: domain.DictationKind, ID: "dict-1", CreatedAt: now},
		{Kind: domain.DictationKind, ID: "dict-2", CreatedAt: now.Add(-time.Minute)},
	}
	snap, p := audioWorld{dictations: recs}, newPage()
	for _, want := range []int{0, 1, 0} { // the first one comes from another part
		p.Do(page.Reveal{Record: recs[want]}, snap)
		if f := p.Facts(snap); f.Focused.ID != recs[want].ID {
			t.Fatalf("%s is wanted, the cursor is on %q", recs[want].ID, f.Focused.ID)
		}
	}
}

func TestAudioPageGuardsAndEsc(t *testing.T) {
	sp := Spec()
	if sp.KeysFirst {
		t.Fatal("audio Spec().KeysFirst = true, want false")
	}
	p := sp.New().(*Page)
	if f := p.Facts(nil); f.Guards["side"] != sideRows || f.Guards["part"] != domain.AudioPartMedia || f.Extra["nestedNav"] != "true" {
		t.Fatalf("initial rows facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "esc"}, nil)
	if f := p.Facts(nil); f.Guards["side"] != sideParts || f.Extra["nestedNav"] != "" {
		t.Fatalf("after esc facts = guards:%v extra:%v", f.Guards, f.Extra)
	}
}

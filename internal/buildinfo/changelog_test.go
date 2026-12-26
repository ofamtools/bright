package buildinfo

import (
	"strings"
	"testing"
)

func TestChangelogEmbeddedAndLatestFirst(t *testing.T) {
	entries := Changelog()
	if len(entries) < 5 {
		t.Fatalf("expected embedded changelog entries, got %d", len(entries))
	}
	for i, e := range entries {
		if !strings.HasPrefix(e.Version, "v") {
			t.Errorf("entry[%d] invalid version %q", i, e.Version)
		}
		if strings.TrimSpace(e.Summary) == "" {
			t.Errorf("entry[%d] (%s) missing summary", i, e.Version)
		}
		if len(e.Changes) == 0 {
			t.Errorf("entry[%d] (%s) missing itemized changes", i, e.Version)
		}
		if i > 0 {
			prev, okPrev := parseSemver(entries[i-1].Version)
			cur, okCur := parseSemver(e.Version)
			if !okPrev || !okCur || compareSemver(prev, cur) <= 0 {
				t.Errorf("changelog must be strictly descending: %s followed by %s", entries[i-1].Version, e.Version)
			}
		}
	}
}

func TestChangeIsPlainTextOrTextWithStepsToTry(t *testing.T) {
	var e ChangelogEntry
	raw := `{"version":"v1.2.3","date":"2026-01-01","summary":"S","changes":[
		"Plain [[Key Term]] with ` + "`a.setting`" + `",
		{"text":"With steps","open":"tasks","steps":[{"key":"enter","does":"opens it"}],"feature":"Drawer"},
		{"text":"Only to look at","look":"The bottom line"}]}`
	if err := e.UnmarshalJSON([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if len(e.Changes) != 3 || e.Changes[1] != "With steps" || e.Details[1].Steps[0].Key != "enter" {
		t.Fatalf("both forms give the text and the details: %#v", e)
	}
	if got := e.WithoutSteps(); len(got) != 1 || !strings.HasPrefix(got[0], "Plain") {
		t.Fatalf("only the plain line has nothing to try: %q", got)
	}
	if e.FeatureOf(0) != "Key Term" || e.FeatureOf(1) != "Drawer" {
		t.Fatalf("feature from the key term, or as given: %q, %q", e.FeatureOf(0), e.FeatureOf(1))
	}
}

// From v0.3.70 on every change says how to try it. For a new release, `bright change check`
// asks the same of the newest version.
func TestFilledReleasesSayHowToTryEachChange(t *testing.T) {
	first, _ := parseSemver("v0.3.70")
	last, _ := parseSemver("v0.3.88")
	for _, e := range Changelog() {
		v, _ := parseSemver(e.Version)
		if compareSemver(v, first) < 0 || compareSemver(v, last) > 0 {
			continue
		}
		if missing := e.WithoutSteps(); len(missing) > 0 {
			t.Errorf("%s: no steps and no look line for %q", e.Version, missing)
		}
	}
}

package domain

import (
	"strings"
	"testing"
)

func TestStatusLifecyclesHaveUniqueColorTokens(t *testing.T) {
	lifecycles := StatusLifecycles()
	if len(lifecycles) == 0 {
		t.Fatal("expected non-empty StatusLifecycles")
	}
	for lifecycle, statuses := range lifecycles {
		seen := map[string]string{}
		for _, status := range statuses {
			spec, ok := LookupStatusIndicator(status)
			if !ok {
				t.Fatalf("lifecycle %q status %q missing from indicator catalog", lifecycle, status)
			}
			if spec.ColorToken == "" {
				t.Fatalf("lifecycle %q status %q has empty ColorToken", lifecycle, status)
			}
			if strings.EqualFold(spec.ColorToken, "focus") || strings.EqualFold(spec.ColorToken, "focusbg") {
				t.Fatalf("lifecycle %q status %q illegally uses reserved Focus color token %q", lifecycle, status, spec.ColorToken)
			}
			if strings.TrimSpace(spec.Meaning) == "" {
				t.Fatalf("lifecycle %q status %q has empty plain-English Meaning", lifecycle, status)
			}
			if prev, dup := seen[spec.ColorToken]; dup {
				t.Errorf("lifecycle %q color collision: %q and %q both use ColorToken %q", lifecycle, prev, status, spec.ColorToken)
			}
			seen[spec.ColorToken] = status
		}
	}
}

func TestReviewAndRunningAreDistinctAndExplained(t *testing.T) {
	runSpec, ok := LookupStatusIndicator("running")
	if !ok {
		t.Fatal("running status missing")
	}
	revSpec, ok := LookupStatusIndicator("review")
	if !ok {
		t.Fatal("review status missing")
	}
	if runSpec.ColorToken == revSpec.ColorToken {
		t.Fatalf("running (%q) and review (%q) MUST have distinct color tokens", runSpec.ColorToken, revSpec.ColorToken)
	}
	if !strings.Contains(strings.ToLower(revSpec.Meaning), "review") {
		t.Fatalf("review meaning should explain review clearly, got %q", revSpec.Meaning)
	}
}

func TestAllIndicatorSpecsValidAndNonFocus(t *testing.T) {
	specs := AllIndicatorSpecs()
	if len(specs) < 20 {
		t.Fatalf("expected rich indicator catalog, got %d specs", len(specs))
	}
	keys := map[string]bool{}
	for _, sp := range specs {
		if sp.Key == "" || sp.Label == "" || sp.Glyph == "" || sp.Category == "" || sp.ColorToken == "" || sp.Meaning == "" {
			t.Errorf("incomplete indicator spec: %+v", sp)
		}
		if keys[sp.Key] {
			t.Errorf("duplicate indicator key %q", sp.Key)
		}
		keys[sp.Key] = true
		if strings.EqualFold(sp.ColorToken, "focus") || strings.EqualFold(sp.ColorToken, "focusbg") {
			t.Errorf("indicator %q illegally uses Focus color token %q", sp.Key, sp.ColorToken)
		}
	}
}

func TestLookupIndicatorLabelAndExactStatusText(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		wantKey string
		wantOK  bool
	}{
		{"review", "status:review", true},
		{"[review]", "status:review", true},
		{"◉ review", "status:review", true},
		{"PINNED", "badge:pinned", true},
		{"? 4Q", "badge:open_questions", true},
		{"◉ FOCUS 24:59", "badge:pomodoro", true},
		{"ZOOMED (z)", "badge:zoomed", true},
		{"LIVE PTY (ctrl+a d)", "badge:live_pty", true},
		{"[p0]", "priority:p0", true},
		{"random prose text", "", false},
	} {
		got, ok := LookupIndicatorLabel(tc.raw)
		if ok != tc.wantOK || (ok && got.Key != tc.wantKey) {
			t.Errorf("LookupIndicatorLabel(%q) = (%q, %v), want (%q, %v)", tc.raw, got.Key, ok, tc.wantKey, tc.wantOK)
		}
	}

	// ExactStatusText matches status cells but rejects capitalized tab headers and prose.
	if sp, ok := LookupExactStatusText("review"); !ok || sp.Key != "status:review" {
		t.Fatalf("LookupExactStatusText(review) = (%+v, %v)", sp, ok)
	}
	if _, ok := LookupExactStatusText("Done"); ok {
		t.Fatal("LookupExactStatusText should not match title-case header 'Done'")
	}
	if _, ok := LookupExactStatusText("all done here"); ok {
		t.Fatal("LookupExactStatusText should not match multi-word prose")
	}
}

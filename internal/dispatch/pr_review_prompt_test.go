package dispatch

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestPRReviewPromptIncludesConstitutionalLawsAndOwnershipAudit(t *testing.T) {
	rec := domain.Record{
		Kind: "pr",
		ID:   "pr-99",
		Props: map[string]any{
			"number": "99",
			"repo":   "ofamtools/mabuchii",
			"title":  "Extract reusable widget",
			"url":    "https://github.com/ofamtools/mabuchii/pull/99",
		},
	}
	got := PRReviewPrompt(rec)
	for _, want := range []string{
		"Review PR #99 (ofamtools/mabuchii): Extract reusable widget [https://github.com/ofamtools/mabuchii/pull/99]",
		"REVISE",
		"Constitutional Laws",
		"3-Bucket Rule",
		"o-family package ownership",
		"ofam.dev/*",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("PRReviewPrompt missing %q:\n%s", want, got)
		}
	}
}

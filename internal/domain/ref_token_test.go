package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestRefTokensNeedASpaceOrALineStart(t *testing.T) {
	for in, want := range map[string][]string{
		"/ref:task-12345678":                                                         {"|task-12345678"},
		"see /ref:task:task-12345678, then":                                          {"task|task-12345678"},
		"one\n/ref:setting:ui.mouse\ttwo":                                            {"setting|ui.mouse"},
		"after pane-1234abcd. And lane-99aabbcc":                                     {"|pane-1234abcd", "|lane-99aabbcc"},
		"(task-12345678) `task-12345678` \"/ref:task-12345678\" a/ref:task-12345678": nil,
		"/ref: /ref x-y a well - known":                                              nil,
		"`bright task show task-12345678 now` then pane-1234abcd":                    {"|pane-1234abcd"},
		"```sh\nshow task-12345678\n```\nthen pane-1234abcd":                         {"|pane-1234abcd"},
		"````md read=0\n```\ntask-12345678\n```\nlane-99aabbcc\n````\npane-1234abcd": {"|pane-1234abcd"},
		"```\nnever closed task-12345678":                                            nil,
		"one ` alone, task-12345678":                                                 {"|task-12345678"},
		"/ref:task: only a lookup can tell":                                          {"|task"},
		"https://example.com/task-12345678":                                          nil,
	} {
		var got []string
		for _, tok := range RefTokens(in) {
			got = append(got, tok.Kind+"|"+tok.ID)
			if raw := in[tok.Start:tok.End]; !strings.HasSuffix(raw, tok.ID) {
				t.Errorf("%q: token %q does not end with %q", in, raw, tok.ID)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("RefTokens(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIDMayBeOf(t *testing.T) {
	for _, c := range []struct {
		id, kind string
		want     bool
	}{
		{"task-1", "task", true}, {"proj-bright", "project", true}, {"doc-1", "document", true},
		{"chec-1", "checklist_item", true}, {"cmd-1", "command", true}, {"wt-1", "worktree", true},
		{"task-1", "tag", false}, {"pane-1", "project", false}, {"plain", "page", false},
	} {
		if got := IDMayBeOf(c.id, c.kind); got != c.want {
			t.Errorf("IDMayBeOf(%q, %q) = %v", c.id, c.kind, got)
		}
	}
}

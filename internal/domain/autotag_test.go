package domain

import (
	"slices"
	"testing"
)

func TestExtractInlineHashtags(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "empty",
			in:   "",
			want: nil,
		},
		{
			name: "simple words and compounds",
			in:   "Ship #auth and #foo-bar plus #area:backend and #team_core",
			want: []string{"auth", "foo-bar", "area:backend", "team_core"},
		},
		{
			name: "deduplicates case-insensitively",
			in:   "Fix #UI bug in #ui and #Ui",
			want: []string{"ui"},
		},
		{
			name: "trailing punctuation",
			in:   "Fix #bug: right now! See #v2, or #dx] and #perf.",
			want: []string{"bug", "v2", "dx", "perf"},
		},
		{
			name: "only after a space or at the start of a line",
			in:   "(#urgent) [#perf] {#a1} \"#neon\" '#quote' `#code` x,#comma y;#semi\n#line\t#tab",
			want: []string{"line", "tab"},
		},
		{
			name: "ignores markdown headings",
			in:   "# Heading One\n## Subheading\n### Deep Heading\n##notatag\nBody with #real",
			want: []string{"real"},
		},
		{
			name: "ignores hex colors",
			in:   "Colors #fff #FFF #000 #abc #1a2b3c #FF2E97 #1a2b3c80 #1a2b but keep #feed and #theme",
			want: []string{"feed", "theme"},
		},
		{
			name: "ignores pure numbers and issue refs",
			in:   "Fixes #123 and #42 and #1-2 for #release",
			want: []string{"release"},
		},
		{
			name: "ignores URL fragments and mid-word hashes",
			in:   "See https://example.com#section and https://example.com/a/#frag and http://a.b?x=1#top and foo#bar and C# and &#123; #ok",
			want: []string{"ok"},
		},
		{
			name: "ignores leading punctuation after hash",
			in:   "Skip #-dash #:colon #_under keep #p0 #3d #2nd",
			want: []string{"p0", "3d", "2nd"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractInlineHashtags(tc.in)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ExtractInlineHashtags(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestReadTagsFromPropsAndKinds(t *testing.T) {
	props := map[string]any{
		"title":       "Build #ui",
		"body":        "Details with #perf and #ui",
		"prompt":      "Check #review",
		"description": "Scope #area:tasks",
		"ignored":     "Should ignore #other",
	}
	got := NewTagBook(nil).ReadTags(NounSchema{Kind: "task"}, props, true).Names()
	want := []string{"ui", "perf", "review", "area:tasks"}
	if !slices.Equal(got, want) {
		t.Fatalf("ReadTags = %v, want %v", got, want)
	}

	for _, kind := range []string{"task", "document", "pane", "turn", "question", "lane", "bookmark"} {
		if !SupportsInlineAutoTags(kind) {
			t.Errorf("SupportsInlineAutoTags(%q) = false, want true", kind)
		}
	}
	for _, kind := range []string{"", "setting", "noun", "binding", "mode", "theme", "tag", "draft", "view", "scope", "queue_entry", "release", "release_part", "run"} {
		if SupportsInlineAutoTags(kind) {
			t.Errorf("SupportsInlineAutoTags(%q) = true, want false", kind)
		}
	}
}

func TestSupportsInlineAutoTags(t *testing.T) {
	for _, kind := range []string{"task", "document", "pane", "turn", "question", "lane", "bookmark", "agent_task"} {
		if !SupportsInlineAutoTags(kind) {
			t.Errorf("SupportsInlineAutoTags(%q) = false, want true", kind)
		}
	}
	for _, kind := range []string{
		"", "noun", "binding", "mode", "theme", "setting", "harness", "profile",
		"tag", "draft", "step_signal", "view", "scope", "change", "seed",
		"data_version", "system_source", "queue_entry", "release", "release_part", "run",
	} {
		if SupportsInlineAutoTags(kind) {
			t.Errorf("SupportsInlineAutoTags(%q) = true, want false", kind)
		}
	}
}

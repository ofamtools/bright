package domain

import "testing"

func TestStripInlineTagsLeavesTidyText(t *testing.T) {
	drop := func(tag InlineTag) bool { return !tag.Quoted && (tag.Drop || tag.Name == "ask") }
	for in, want := range map[string]string{
		"why #ask is it slow":        "why is it slow",
		"#ask why is it slow":        "why is it slow",
		"why is it slow #ask":        "why is it slow",
		"why  is #ask it #!ui slow":  "why  is it slow",
		"line one #ask\n#ask two":    "line one\ntwo",
		"see (#ask), then":           "see (#ask), then",
		"say \"#ask\" or '#ask'":     "say \"#ask\" or '#ask'",
		"à#ask stays":                "à#ask stays",
		"keep #ui and `#ask` here":   "keep #ui and `#ask` here",
		"#ask #!ui":                  "#ask #ui",
		"#ask #ask both go":          "both go",
		"#!/bin/sh and #!123 and #!": "#!/bin/sh and #!123 and #!",
	} {
		if got := StripInlineTags(in, drop); got != want {
			t.Errorf("StripInlineTags(%q) = %q, want %q", in, got, want)
		}
	}
}

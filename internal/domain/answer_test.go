package domain

import "testing"

func TestAnswerPreviewIsShortPlainText(t *testing.T) {
	md := "## Fixed\n\nThe **parser** reads `a_b` now, see [the notes](x.md).\n\n```go\ncode()\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n---\n- [x] tests\n* docs\n1. ship"
	want := "Fixed\nThe parser reads a_b now, see the notes.\n• tests\n• docs\n1. ship"
	if got := AnswerPreview(md); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := AnswerPreview("```\nonly code\n```"); got != "only code" {
		t.Errorf("only code: %q", got)
	}
	if got := AnswerPreview(JoinAnswers("Waiting for the build.", "Build passed.")); got != "Build passed." {
		t.Errorf("continued answer: %q", got)
	}
}

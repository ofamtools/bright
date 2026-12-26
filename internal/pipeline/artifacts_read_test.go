package pipeline

import "testing"

func TestReadStepOutputIsWhatWasWritten(t *testing.T) {
	dir, text := t.TempDir(), "# a title\n\nfirst\n- **Recorded:** no\nlast"
	WriteStepOutput(dir, 1, "s", "Run the tests", text)
	if got := ReadStepOutput(dir, 1, "s", "Run the tests"); got != text {
		t.Errorf("%q", got)
	}
	if got := ReadStepOutput(dir, 2, "s", "Run the tests"); got != "" {
		t.Errorf("no such step: %q", got)
	}
}

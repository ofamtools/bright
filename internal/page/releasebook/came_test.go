package releasebook

import "testing"

func TestOnlyDataIsReplacedByAWord(t *testing.T) {
	for text, want := range map[string]bool{
		"[main 1a2b3c] Fix it": false, "[INFO] built": false, `["a", "b"]`: true, "[\n  {\"id\": 1": true, "[]": true, `{"id":"x"}`: true,
	} {
		if _, got := ofData(text); got != want {
			t.Errorf("%q is data: %v, want %v", text, got, want)
		}
	}
}

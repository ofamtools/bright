package launch

import "testing"

// TestReleaseWordsGoTheRightWay: what is asked of the build stays with it, and the records are in the catalog.
func TestReleaseWordsGoTheRightWay(t *testing.T) {
	for word, build := range map[string]bool{"compare": true, "changes": true, "--help": true, "list": false, "start": false, "find": false} {
		if AboutThisBuild([]string{word}) != build {
			t.Errorf("release %s goes the wrong way", word)
		}
	}
}

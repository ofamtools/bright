package releasebook

import "testing"

// What the step that looks for the branch answered says why a try failed, also when a run kept only the
// beginning of it.
func TestAReasonComesFromWhatTheStepFound(t *testing.T) {
	for _, c := range []struct{ name, output, mine, other string }{
		{"main", `{"breaking":[],"failsOn":{"commit":"c","name":"origin/main"},"tries":[]}`, "a test fails on main too", "a test fails on main too"},
		{"main, before the step named it", `{"breaking":[],"tries":[{"ok":false,"result":"failed","what":"origin/main"}]}`, "a test fails on main too", "a test fails on main too"},
		{"cut off", `{"breaking":[],"failsOn":{"commit":"c","name":"origin/main"},"output":"--- FA`, "a test fails on main too", "a test fails on main too"},
		{"the news", `{"answer":"on_top","breaking":[],"onTop":"abc","tries":[{"ok":true}]}`, "the test failed over the news", "the test failed over the news"},
		{"one branch", `{"breaking":["feat/mine"],"tries":[{"ok":true}]}`, "the test fails with it", "the test fails with another branch"},
		{"all is well with each", `{"breaking":[],"tries":[{"ok":true},{"ok":true}]}`, "the test failed, but not over a branch", "the test failed, but not over a branch"},
		{"too slow", `{"breaking":[],"tries":[{"ok":true},{"ok":false,"result":"took too long"}]}`, "a test took too long", "a test took too long"},
		{"another step", `{"answer":"no","tries":3}`, "", ""},
		{"words", "FAIL: a test fails on main too", "", ""},
	} {
		found := readFindings(c.output).cause()
		if mine, other := found.of("feat/mine"), found.of("feat/other"); mine != c.mine || other != c.other {
			t.Errorf("%s: %q for the branch and %q for another one, want %q and %q", c.name, mine, other, c.mine, c.other)
		}
	}
}

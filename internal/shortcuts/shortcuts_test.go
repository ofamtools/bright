package shortcuts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShortcutsOnDisk(t *testing.T) {
	home := t.TempDir()
	at := func(rel string) string { return filepath.Join(home, filepath.FromSlash(rel)) }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	plan := func(links ...Link) Plan { return Plan{Home: home, Folder: "~/hub/ai/cli", Links: links} }

	must(os.MkdirAll(at(".muse"), 0o755))
	must(os.MkdirAll(at("outside"), 0o755))
	if rep := Make(plan(Link{"Muse", "~/.muse"})); rep.Note == "" || len(rep.Items) != 0 {
		t.Fatalf("without ~/hub: %+v", rep)
	}
	if _, err := os.Lstat(at("hub")); err == nil {
		t.Fatal("~/hub was made")
	}
	must(os.MkdirAll(at("hub/ai/cli/folder"), 0o755))
	must(os.WriteFile(at("hub/ai/cli/file"), []byte("mine"), 0o644))
	must(os.Symlink(at("outside"), at("hub/ai/cli/elsewhere")))
	must(os.Symlink("../../../.muse", at("hub/ai/cli/relative"))) // the same place, written shorter

	cases := []struct {
		title, url, look, made string
	}{
		{"Muse/config", "~/.muse", Missing, Created},
		{"full", at(".muse"), Missing, Created},
		{"url", "file://" + at(".muse"), Missing, Created},
		{"relative", "~/.muse", InPlace, InPlace},
		{"folder", "~/.muse", Kept, Kept},
		{"file", "~/.muse", Kept, Kept},
		{"elsewhere", "~/.muse", Kept, Kept},
		{"gone", "~/nowhere", Skipped, Skipped},
		{"web", "https://example.com/x", Skipped, Skipped},
		{"", "~/.muse", Skipped, Skipped},
		{at("abs"), "~/.muse", Skipped, Skipped},
		{"../up", "~/.muse", Skipped, Skipped},
		{"elsewhere/in", "~/.muse", Skipped, Skipped},
		{"twice", "~/.muse", Skipped, Skipped}, // with the next one
		{"twice", "~/outside", "", ""},
	}
	var links []Link
	for _, c := range cases {
		links = append(links, Link{c.title, c.url})
	}
	for _, write := range []bool{false, true, true} {
		rep := run(plan(links...), write)
		states := map[string]string{}
		for _, it := range rep.Items {
			states[it.Path] = it.State
		}
		for _, c := range cases {
			want, path := c.look, "~/hub/ai/cli/"+c.title
			if write {
				want = c.made
			}
			if want == "" {
				continue
			}
			if c.title == "" || filepath.IsAbs(c.title) || c.title == "../up" {
				path = `"` + c.title + `"`
			}
			got := states[path]
			if got == InPlace && want == Created { // the second run
				continue
			}
			if got != want {
				t.Errorf("write=%v %q: %q, want %q (%+v)", write, c.title, got, want, rep.Items)
			}
		}
	}
	if to, _ := os.Readlink(at("hub/ai/cli/Muse/config")); to != at(".muse") {
		t.Errorf("Muse/config points to %q", to)
	}
	if to, _ := os.Readlink(at("hub/ai/cli/elsewhere")); to != at("outside") {
		t.Errorf("elsewhere was changed to %q", to)
	}
	if raw, _ := os.ReadFile(at("hub/ai/cli/file")); string(raw) != "mine" {
		t.Errorf("file was changed")
	}
	for _, rel := range []string{"outside/in", "hub/ai/cli/twice", "hub/ai/up", "hub/ai/cli/gone"} {
		if _, err := os.Lstat(at(rel)); err == nil {
			t.Errorf("%s was made", rel)
		}
	}
}

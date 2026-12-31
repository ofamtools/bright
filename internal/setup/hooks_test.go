package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testBin = "/opt/my tools/mabu"

// Settings with other tools' hooks, in styles that people and tools really use.
var hookFixtures = map[string]string{
	"claude": "{\n  \"model\": \"x\",\n  \"hooks\": {\n    \"Stop\": [\n      {\n        \"matcher\": \"\",\n        \"hooks\": [\n          { \"type\": \"command\", \"command\": \"other-hook stop && true\" }\n        ]\n      }\n    ],\n    \"PreToolUse\": []\n  },\n  \"unknown\" : [1,  2]\n}",
	"codex":  `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "a"}]}, {"hooks": [{"type": "command", "command": "b"}]}]}}`,
	"gemini": "{\r\n\t\"security\": {\"auth\": {}}\r\n}\r\n",
}

func hookHome(t *testing.T) (home string, opts Options) {
	t.Helper()
	home = t.TempDir()
	for _, tool := range hookTools {
		if src, ok := hookFixtures[tool.name]; ok {
			path := tool.path(home)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(src), 0o640); err != nil {
				t.Fatal(err)
			}
		}
	}
	return home, Options{HomeDir: home, MabuchiiBin: testBin}
}

func state(t *testing.T, reps []HookReport, tool string) HookReport {
	t.Helper()
	for _, r := range reps {
		if r.Tool == tool {
			return r
		}
	}
	t.Fatalf("no report for %s", tool)
	return HookReport{}
}

func TestHooksInstallBesideOthersAndPurgeGivesTheFileBack(t *testing.T) {
	home, opts := hookHome(t)
	rep, err := Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range hookTools {
		src, ok := hookFixtures[tool.name]
		if !ok {
			continue
		}
		r := state(t, rep.Hooks, tool.name)
		got, _ := os.ReadFile(tool.path(home))
		if r.State != HooksInstalled || !r.Changed || r.Backup == "" {
			t.Fatalf("%s: %+v\n%s", tool.name, r, got)
		}
		if st, _ := os.Stat(tool.path(home)); st.Mode().Perm() != 0o640 {
			t.Fatalf("%s: mode %v", tool.name, st.Mode())
		}
		root, _ := parseJSON(got)
		if n := len(tool.own(got, root)); n != len(tool.events) {
			t.Fatalf("%s: %d hooks\n%s", tool.name, n, got)
		}
		// Taking the added text out leaves the old file: nothing else changed.
		next, _, _ := tool.remove(got)
		if string(next) != src {
			t.Fatalf("%s: other content changed:\n%s\nwant\n%s", tool.name, next, src)
		}
	}
	if again, _ := Sync(opts); again.Changed {
		t.Fatalf("second sync changed something: %+v", again.Hooks)
	}
	// A moved binary is corrected in place.
	opts.MabuchiiBin = "/usr/local/bin/mabu"
	if r := state(t, Status(opts).Hooks, "claude"); r.State != HooksOutdated {
		t.Fatalf("status with another path: %+v", r)
	}
	if rep, _ = Sync(opts); state(t, rep.Hooks, "codex").State != HooksInstalled || state(t, rep.Hooks, "codex").Backup != "" {
		t.Fatalf("update: %+v", rep.Hooks)
	}
	if _, err := Purge(opts); err != nil {
		t.Fatal(err)
	}
	for _, tool := range hookTools {
		got, _ := os.ReadFile(tool.path(home))
		if string(got) != hookFixtures[tool.name] {
			t.Errorf("%s after purge:\n%s\nwant\n%s", tool.name, got, hookFixtures[tool.name])
		}
		if left := backupsOf(tool.path(home)); len(left) > 0 {
			t.Errorf("%s: %v left", tool.name, left)
		}
	}
}

func TestHooksLeaveBrokenFilesAndKeepLinks(t *testing.T) {
	home, opts := hookHome(t)
	broken := "{\n  // a comment\n  \"hooks\": {}\n}\n"
	claude, codex := hookTools[0].path(home), hookTools[1].path(home)
	if err := os.WriteFile(claude, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "dotfiles.json")
	if err := os.Rename(codex, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, codex); err != nil {
		t.Fatal(err)
	}
	rep, err := Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(claude); string(got) != broken || state(t, rep.Hooks, "claude").State != HooksRefused {
		t.Fatalf("broken file: %+v\n%s", rep.Hooks, got)
	}
	if fi, _ := os.Lstat(codex); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	if got, _ := os.ReadFile(target); !strings.Contains(string(got), "hook codex") {
		t.Fatalf("link target not written:\n%s", got)
	}
}

func TestHooksSettingAndAntigravityFlag(t *testing.T) {
	home, opts := hookHome(t)
	agy := hookTools[3].path(home)
	if err := os.MkdirAll(filepath.Dir(agy), 0o755); err != nil {
		t.Fatal(err)
	}
	src := "{\n  \"tuios\": {\n    \"Stop\": [{\"type\": \"command\", \"command\": \"t\"}]\n  }\n}\n"
	if err := os.WriteFile(agy, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	opts.SkipHooks = true
	rep, _ := Sync(opts)
	if r := state(t, rep.Hooks, "claude"); r.State != HooksMissing || r.Changed {
		t.Fatalf("setting off (claude): %+v", r)
	}
	if r := state(t, rep.Hooks, "antigravity"); r.State != HooksMissing || r.Changed {
		t.Fatalf("setting off (antigravity): %+v", r)
	}
	opts.SkipHooks = false
	rep, _ = Sync(opts)
	if r := state(t, rep.Hooks, "antigravity"); r.State != HooksInstalled {
		t.Fatalf("antigravity should auto-install during normal sync: %+v", r)
	}
	if _, err := Purge(opts); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(agy); string(got) != src {
		t.Fatalf("antigravity after purge:\n%s", got)
	}
}

func TestHooksMigrateLegacyBrightNamedOwner(t *testing.T) {
	home, opts := hookHome(t)
	agy := hookTools[3].path(home)
	if err := os.MkdirAll(filepath.Dir(agy), 0o755); err != nil {
		t.Fatal(err)
	}
	legacy := "{\n  \"bright\": {\n    \"PreInvocation\": [{\"type\": \"command\", \"command\": \"/usr/local/bin/bright hook antigravity; printf '{}\\\\n'\", \"timeout\": 5}],\n    \"Stop\": [{\"type\": \"command\", \"command\": \"/usr/local/bin/bright hook antigravity; printf '{}\\\\n'\", \"timeout\": 5}]\n  }\n}\n"
	if err := os.WriteFile(agy, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := state(t, Status(opts).Hooks, "antigravity"); r.State != HooksOutdated {
		t.Fatalf("expected outdated for legacy bright owner, got %+v", r)
	}
	rep, err := Sync(opts)
	if err != nil {
		t.Fatal(err)
	}
	if r := state(t, rep.Hooks, "antigravity"); r.State != HooksInstalled || !r.Changed {
		t.Fatalf("expected installed+changed, got %+v", r)
	}
	got, _ := os.ReadFile(agy)
	if strings.Contains(string(got), `"bright"`) || !strings.Contains(string(got), `"mabuchii"`) {
		t.Fatalf("expected legacy bright owner replaced by mabuchii:\n%s", got)
	}
}

// A test or development build at startup must not touch the person's files.
func TestAutoSyncOfADevelopmentBuildWritesNothing(t *testing.T) {
	home, _ := hookHome(t)
	rep, err := AutoSync(Options{HomeDir: home})
	if err != nil || rep.Changed {
		t.Fatalf("%+v %v", rep, err)
	}
	if got, _ := os.ReadFile(hookTools[0].path(home)); string(got) != hookFixtures["claude"] {
		t.Fatalf("settings changed:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".agents")); err == nil {
		t.Fatal("skills were written")
	}
}

func TestSessionStartHookInstalledForStandardTools(t *testing.T) {
	home, opts := hookHome(t)
	if _, err := Sync(opts); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "gemini"} {
		var tool hookTool
		for _, ht := range hookTools {
			if ht.name == name {
				tool = ht
				break
			}
		}
		got, err := os.ReadFile(tool.path(home))
		if err != nil {
			t.Fatalf("%s read: %v", name, err)
		}
		root, ok := parseJSON(got)
		if !ok {
			t.Fatalf("%s invalid json", name)
		}
		foundSessionStart := false
		for _, h := range tool.own(got, root) {
			if h.event == "SessionStart" {
				foundSessionStart = true
				break
			}
		}
		if !foundSessionStart {
			t.Errorf("%s missing SessionStart hook:\n%s", name, got)
		}
	}
}

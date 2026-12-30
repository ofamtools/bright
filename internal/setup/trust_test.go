package setup

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
)

// trustPlace is a made-up home folder with the three files, and a repo with worktrees.
type trustPlace struct {
	home, main string
	store      *store.Store
	trust      *Trust
}

func newTrustPlace(t *testing.T) trustPlace {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	p := trustPlace{home: filepath.Join(root, "home"), main: filepath.Join(root, "home", "code", "repo"), store: st, trust: NewTrust(st)}
	p.git(t, "", "init", "-q", p.main)
	p.git(t, p.main, "commit", "-q", "--allow-empty", "-m", "first")
	return p
}

func (p trustPlace) git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=x", "-c", "user.email=x@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (p trustPlace) worktree(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(p.main), name)
	p.git(t, p.main, "worktree", "add", "-q", "--detach", path)
	return path
}

func (p trustPlace) file(l trustList) string { return l.file([]string{"HOME=" + p.home}) }

func (p trustPlace) write(t *testing.T, l trustList, text string) {
	t.Helper()
	path := p.file(l)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (p trustPlace) read(t *testing.T, l trustList) string {
	t.Helper()
	raw, err := os.ReadFile(p.file(l))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (p trustPlace) start(l trustList, cwd string) {
	p.trust.BeforeStart(domain.ProgramStart{Harness: l.program(), Binary: l.binary()}, cwd, []string{"HOME=" + p.home})
}

func (p trustPlace) records(t *testing.T) map[string]domain.Record {
	t.Helper()
	recs, err := p.store.List(t.Context(), domain.Query{Kind: domain.TrustedFolderKind})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]domain.Record{}
	for _, rec := range recs {
		out[rec.StringProp("program")+" "+filepath.Base(rec.StringProp("folder"))] = rec
	}
	return out
}

// Texts in the style of each program, with things that must stay as they are. MAIN is a folder
// that the program trusts, and WT the one that Bright adds.
var trustTexts = []struct {
	name       string
	list       trustList
	was, after string
}{
	{"claude", claudeTrust{},
		"{\n  \"big\": 12345678901234567890.10,\n  \"odd\" : [1,  2],\n  \"projects\": {\n    \"MAIN\": {\n      \"allowedTools\": [],\n      \"hasTrustDialogAccepted\": true\n    }\n  },\n  \"login\": \"<made & up>\"\n}",
		"{\n  \"big\": 12345678901234567890.10,\n  \"odd\" : [1,  2],\n  \"projects\": {\n    \"MAIN\": {\n      \"allowedTools\": [],\n      \"hasTrustDialogAccepted\": true\n    },\n    \"WT\": {\n      \"hasTrustDialogAccepted\": true\n    }\n  },\n  \"login\": \"<made & up>\"\n}"},
	{"claude said no before", claudeTrust{},
		`{"projects":{"WT":{"lastCost":0.10,"hasTrustDialogAccepted":false},"MAIN":{"hasTrustDialogAccepted":true}}}`,
		`{"projects":{"WT":{"lastCost":0.10,"hasTrustDialogAccepted":true},"MAIN":{"hasTrustDialogAccepted":true}}}`},
	{"codex", codexTrust{},
		"# mine\nmodel = \"x\" # why\nnote = \"\"\"\n[projects.\"WT\"]\n\"\"\"\nargs = [ \"a\", # ]\n  \"b\" ]\n\n[projects.\"MAIN\"]\ntrust_level = \"trusted\"\n\n[hooks.state.'x:y']\ntrusted_hash = \"abc\"\n",
		"# mine\nmodel = \"x\" # why\nnote = \"\"\"\n[projects.\"WT\"]\n\"\"\"\nargs = [ \"a\", # ]\n  \"b\" ]\n\n[projects.\"MAIN\"]\ntrust_level = \"trusted\"\n\n[hooks.state.'x:y']\ntrusted_hash = \"abc\"\n\n[projects.\"WT\"]\ntrust_level = \"trusted\"\n"},
	{"codex has a table", codexTrust{},
		"[projects.\"WT\"]\r\nother = 1\r\n[projects.\"MAIN\"]\r\ntrust_level = 'trusted'",
		"[projects.\"WT\"]\r\ntrust_level = \"trusted\"\r\nother = 1\r\n[projects.\"MAIN\"]\r\ntrust_level = 'trusted'"},
	{"antigravity", agyTrust{},
		"{\n\t\"trustedWorkspaces\": [\n\t\t\"/other\",\n\t\t\"MAIN\"\n\t],\n\t\"n\": 1e3\n}\n",
		"{\n\t\"trustedWorkspaces\": [\n\t\t\"/other\",\n\t\t\"MAIN\",\n\t\t\"WT\"\n\t],\n\t\"n\": 1e3\n}\n"},
}

func TestTrustAddsOneEntryAndTakesOnlyThatOffAgain(t *testing.T) {
	for _, tt := range trustTexts {
		t.Run(tt.name, func(t *testing.T) {
			p := newTrustPlace(t)
			wt := p.worktree(t, "branch one")
			fill := strings.NewReplacer("MAIN", p.main, "WT", wt)
			// The file is a link, as in a folder of dotfiles.
			p.write(t, tt.list, "")
			link, real := p.file(tt.list), filepath.Join(p.home, "dotfile")
			if err := os.Rename(link, real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			p.write(t, tt.list, fill.Replace(tt.was))

			p.start(tt.list, wt)
			if got, want := p.read(t, tt.list), fill.Replace(tt.after); got != want {
				t.Fatalf("after the start:\n%s\nwant:\n%s", got, want)
			}
			if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
				t.Fatal("the link was replaced by a file")
			}
			before, _ := os.Stat(real)
			if before.Mode().Perm() != 0o600 {
				t.Fatalf("the rights are %v", before.Mode())
			}
			p.start(tt.list, wt)
			if again, _ := os.Stat(real); !os.SameFile(before, again) {
				t.Fatal("the entry was there, and the file was written again")
			}
			rec := p.records(t)[tt.list.program()+" branch one"]
			if rec.StringProp("state") != domain.TrustAdded || rec.StringProp("repoFolder") != p.main {
				t.Fatalf("the record: %v", rec.Props)
			}

			p.git(t, p.main, "worktree", "remove", "--force", wt)
			if said := TakeOffTrust(t.Context(), p.store, wt); !strings.Contains(said, tt.list.program()) {
				t.Fatalf("the removal said %q", said)
			}
			if got, want := p.read(t, tt.list), fill.Replace(tt.was); got != want {
				t.Fatalf("after the removal:\n%s\nwant:\n%s", got, want)
			}
			if rec := p.records(t)[tt.list.program()+" branch one"]; rec.StringProp("state") != domain.TrustTakenOff {
				t.Fatalf("the record: %v", rec.Props)
			}
		})
	}
}

func TestTrustWritesNothingWhereItMayNot(t *testing.T) {
	p := newTrustPlace(t)
	wt := p.worktree(t, "wt")
	agy := agyTrust{}
	same := func(why, text, cwd string) {
		t.Helper()
		p.write(t, agy, text)
		p.start(agy, cwd)
		if got := p.read(t, agy); got != text {
			t.Fatalf("%s: %s", why, got)
		}
	}
	trusted := `{"trustedWorkspaces":["` + p.main + `"]}`
	same("only a folder above the repo is trusted", `{"trustedWorkspaces":["`+p.home+`"]}`, wt)
	same("no worktree", trusted, p.home)
	// A folder that only says that it is a worktree of the trusted repo.
	fake := filepath.Join(p.home, "download")
	link, err := os.ReadFile(filepath.Join(wt, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fake, ".git"), link, 0o644); err != nil {
		t.Fatal(err)
	}
	same("a folder that git does not list", trusted, fake)
	// Claude Code does not keep trust in the home folder.
	p.write(t, claudeTrust{}, `{"projects":{"`+p.home+`":{"hasTrustDialogAccepted":true}}}`)
	was := p.read(t, claudeTrust{})
	p.start(claudeTrust{}, wt)
	if got := p.read(t, claudeTrust{}); got != was {
		t.Fatalf("trust in the home folder: %s", got)
	}
	if recs := p.records(t); len(recs) > 0 {
		t.Fatalf("nothing happened, but there are records: %v", recs)
	}

	broken := trusted + ","
	same("a file that is broken", broken, wt)
	if rec := p.records(t)["antigravity wt"]; rec.StringProp("state") != domain.TrustNotAdded || rec.StringProp("note") == "" {
		t.Fatalf("a failure must be seen: %v", rec.Props)
	}

	if _, err := p.store.Upsert(t.Context(), "setting", domain.TrustWorktreesSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	same("the setting is off", trusted, wt)
	if InstalledTrust(p.store) != nil {
		t.Fatal("a test must never write to the real files")
	}
}

func TestTrustWaitsForTheLockOfClaude(t *testing.T) {
	p := newTrustPlace(t)
	wt := p.worktree(t, "wt")
	l := claudeTrust{}
	was := `{"projects":{"` + filepath.Dir(p.main) + `":{"hasTrustDialogAccepted":true}}}` // above the repo counts here
	p.write(t, l, was)
	lock := p.file(l) + ".lock"
	if err := os.Mkdir(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	p.start(l, wt)
	if got := p.read(t, l); got != was {
		t.Fatalf("it wrote while the file was locked: %s", got)
	}
	if rec := p.records(t)["claude wt"]; rec.StringProp("state") != domain.TrustNotAdded {
		t.Fatalf("the record: %v", rec.Props)
	}
	if err := os.Remove(lock); err != nil { // fails if Bright took it away
		t.Fatal(err)
	}
	p.start(l, wt)
	if yes, err := l.trusts([]byte(p.read(t, l)), wt); !yes || err != nil {
		t.Fatalf("not added: %v", err)
	}
	if _, err := os.Stat(lock); err == nil {
		t.Fatal("the lock is still there")
	}
}

func TestTrustKeepsEveryEntryOfStartsAtTheSameTime(t *testing.T) {
	p := newTrustPlace(t)
	p.write(t, claudeTrust{}, `{"projects":{"`+p.main+`":{"hasTrustDialogAccepted":true}}}`)
	p.write(t, codexTrust{}, "[projects.\""+p.main+"\"]\ntrust_level = \"trusted\"\n")
	p.write(t, agyTrust{}, `{"trustedWorkspaces":["`+p.main+`"]}`)
	var trees []string
	for _, name := range []string{"a", "b", "c", "d"} {
		trees = append(trees, p.worktree(t, name))
	}
	var wg sync.WaitGroup
	for _, wt := range trees {
		for _, l := range trustLists() {
			wg.Go(func() { p.start(l, wt) })
		}
	}
	wg.Wait()
	for _, l := range trustLists() {
		for _, wt := range trees {
			if yes, err := l.trusts([]byte(p.read(t, l)), wt); !yes || err != nil {
				t.Errorf("%s lost %s: %v", l.program(), wt, err)
			}
		}
	}
}

// argv is a text of one plain command as a program with its arguments, or else as sh -c.
func argv(text string) domain.ProgramStart {
	if words, sure := domain.ProgramsIn("program " + text); sure && len(words) == 1 && !strings.Contains(words[0].Args[0], "=") {
		return domain.ProgramStart{Binary: words[0].Args[0], Args: words[0].Args[1:]}
	}
	return domain.ProgramStart{Binary: "sh", Args: []string{"-c", text}}
}

func TestTrustOnlyForAProgramThatReallyStarts(t *testing.T) {
	for text, want := range map[string]bool{
		"echo 'codex'":               false,
		"grep claude README":         false,
		"cat ~/notes/codex":          false,
		"command -v codex":           false,
		"echo \"codex":               false, // cannot be taken apart
		"git commit -m 'x; codex'":   false,
		"cd x && codex":              true,
		"echo 'codex' && codex -m x": true,
		"X=1 nohup /opt/bin/codex":   true,
		"sh -c 'codex resume'":       true,

		"command -V codex":       false,
		"command -p -v codex":    false,
		"command -pv codex":      false,
		"command -vp codex":      false,
		"command -p -V codex":    false,
		"command -pV codex":      false,
		"command -Vp codex":      false,
		"command codex":          true,
		"command -p codex":       true,
		"command -- codex":       true,
		"command -p -- codex -v": true,
		"command codex -v":       true,

		"sh -n -c 'codex'":                   false,
		"bash -n -c 'codex'":                 false,
		"sh -nc 'codex'":                     false,
		"sh -cn 'codex'":                     false,
		"sh -c -n 'codex'":                   false,
		"sh -o noexec -c 'codex'":            false,
		"sh -c -o noexec 'codex'":            false,
		"sh -co noexec 'codex'":              false,
		"zsh -onoexec -c 'codex'":            false,
		"zsh +o exec -c 'codex'":             false,
		"fish --no-execute -c 'codex'":       false,
		"sh -- -c 'codex'":                   false,
		"sh - -c 'codex'":                    false,
		"sh script -c 'codex'":               false,
		"sh -n +n -c 'codex'":                true,
		"sh -o noexec +o noexec -c 'codex'":  true,
		"sh -c -- 'codex'":                   true,
		"sh -c - 'codex'":                    true,
		"bash -lc 'codex'":                   true,
		"bash --norc -c 'codex -n'":          true,
		"bash -eo pipefail -c 'codex'":       true,
		"zsh -oextendedglob -c 'codex'":      true,
		"nohup sh -c 'command -p codex' x y": true,
	} {
		for how, start := range map[string]domain.ProgramStart{
			"typed in a shell": {Binary: "zsh", Text: text},
			"as the command":   {Binary: "sh", Args: []string{"-c", text}, Text: text},
			"without a shell":  argv(text),
		} {
			if got := startsProgram(start, codexTrust{}); got != want {
				t.Errorf("%s, %s: %v", text, how, got)
			}
		}
	}
	if startsProgram(domain.ProgramStart{Harness: "claude", Binary: "claude", Args: []string{"ask codex; codex"}}, codexTrust{}) {
		t.Error("a prompt starts nothing")
	}
}

// meddled is a list whose file somebody else changes right after Bright read it.
type meddled struct {
	trustList
	meddle func(next []byte)
}

func (m meddled) add(src []byte, folder string) ([]byte, string, error) {
	next, before, err := m.trustList.add(src, folder)
	m.meddle(next)
	return next, before, err
}

func TestTrustThatSomebodyElseAddedInBetweenStays(t *testing.T) {
	p := newTrustPlace(t)
	wt := p.worktree(t, "wt")
	agy := agyTrust{}
	at := gittrack.LinkedFolder{Folder: wt, Worktree: wt, Main: p.main}
	p.write(t, agy, `{"trustedWorkspaces":["`+p.main+`"]}`)
	theirs := `{"trustedWorkspaces":["` + p.main + `", "` + wt + `"],"theirs":1}`
	p.trust.add(t.Context(), meddled{agy, func([]byte) { p.write(t, agy, theirs) }}, at, p.file(agy), p.home)
	if rec := p.records(t)["antigravity wt"]; rec.StringProp("state") != domain.TrustNotAdded || rec.StringProp("note") != errTrustedByOther.Error() {
		t.Fatalf("the record: %v", rec.Props)
	}
	p.git(t, p.main, "worktree", "remove", "--force", wt)
	if said := TakeOffTrust(t.Context(), p.store, wt); said != "" || p.read(t, agy) != theirs {
		t.Fatalf("the removal said %q and left %s", said, p.read(t, agy))
	}
}

func TestTrustDoesNotBringBackAFileThatIsGone(t *testing.T) {
	p := newTrustPlace(t)
	wt := p.worktree(t, "wt")
	agy := agyTrust{}
	was := `{"trustedWorkspaces":["` + p.main + `"]}`
	p.write(t, agy, was)
	gone := func([]byte) {
		if err := os.Remove(p.file(agy)); err != nil {
			t.Error(err)
		}
	}
	p.trust.add(t.Context(), meddled{agy, gone}, gittrack.LinkedFolder{Folder: wt, Worktree: wt, Main: p.main}, p.file(agy), p.home)
	if rec := p.records(t)["antigravity wt"]; rec.StringProp("state") != domain.TrustNotAdded {
		t.Fatalf("the record: %v", rec.Props)
	}
	// The same when it goes only after the last look at its rights.
	if err := replaceExisting(p.file(agy), []byte(was), []byte("{}")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v", err)
	}
	if left, _ := os.ReadDir(filepath.Dir(p.file(agy))); len(left) != 0 {
		t.Fatalf("there is %v", left)
	}
	// And when it goes while the new text is written beside it.
	p.write(t, agy, was)
	err := putInPlace(p.file(agy), []byte("{}"), 0o600, func() error { gone(nil); return fs.ErrNotExist })
	if left, _ := os.ReadDir(filepath.Dir(p.file(agy))); !errors.Is(err, fs.ErrNotExist) || len(left) != 0 {
		t.Fatalf("got %v, there is %v", err, left)
	}
}

func TestAFailureLaterLeavesTheEntryBrights(t *testing.T) {
	p := newTrustPlace(t)
	wt := p.worktree(t, "wt")
	l := claudeTrust{}
	was := `{"projects":{"` + p.main + `":{"hasTrustDialogAccepted":true},"` + wt + `":{"hasTrustDialogAccepted":false}}}`
	p.write(t, l, was)
	p.start(l, wt)
	added := p.read(t, l)
	look := func(noted bool) {
		t.Helper()
		rec := p.records(t)["claude wt"]
		if rec.StringProp("state") != domain.TrustAdded || rec.StringProp("before") != domain.TrustNotYet || (rec.StringProp("note") != "") != noted {
			t.Fatalf("the record: %v", rec.Props)
		}
	}
	look(false)
	p.write(t, l, added[:len(added)-1])
	p.start(l, wt)
	look(true)
	p.write(t, l, added)
	p.start(l, wt)
	look(false)
	p.git(t, p.main, "worktree", "remove", "--force", wt)
	TakeOffTrust(t.Context(), p.store, wt)
	if got := p.read(t, l); got != was {
		t.Fatalf("after the removal: %s", got)
	}
}

func TestTrustThatWasResetAndGivenByHandStays(t *testing.T) {
	const none = `{"trustedWorkspaces":[]}`
	for name, reset := range map[string]string{
		"the main folder is not trusted either": none,
		"Bright cannot add to it":               `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			p := newTrustPlace(t)
			wt := p.worktree(t, "wt")
			agy := agyTrust{}
			state := func(want string) {
				t.Helper()
				if rec := p.records(t)["antigravity wt"]; rec.StringProp("state") != want {
					t.Fatalf("want %s, the record: %v", want, rec.Props)
				}
			}
			p.write(t, agy, `{"trustedWorkspaces":["`+p.main+`"]}`)
			p.start(agy, wt)
			state(domain.TrustAdded)

			p.write(t, agy, none[:len(none)-1]) // not readable, so it says nothing of the entry
			p.start(agy, wt)
			state(domain.TrustAdded)

			p.write(t, agy, reset)
			p.start(agy, wt)
			state(domain.TrustNotAdded)
			if rec := p.records(t)["antigravity wt"]; rec.StringProp("before") != "" || rec.StringProp("note") == "" {
				t.Fatalf("the record: %v", rec.Props)
			}

			byHand := `{"trustedWorkspaces":["` + wt + `"]}`
			p.write(t, agy, byHand)
			p.start(agy, wt)
			p.git(t, p.main, "worktree", "remove", "--force", wt)
			if said := TakeOffTrust(t.Context(), p.store, wt); said != "" || p.read(t, agy) != byHand {
				t.Fatalf("the removal said %q and left %s", said, p.read(t, agy))
			}
		})
	}
}

func TestTrustPreTrustsConfiguredProjectAndSpawnedFolders(t *testing.T) {
	ctx := t.Context()
	p := newTrustPlace(t)

	projDir := filepath.Join(p.home, "proj", "o-proto")
	subDir := filepath.Join(projDir, "cmd", "app")
	adhocDir := filepath.Join(p.home, "proj", "scratch-repo")
	for _, d := range []string{subDir, adhocDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.store.Create(ctx, "project", "proj-oproto", map[string]any{
		"title": "o-proto",
		"cwd":   projDir,
	}); err != nil {
		t.Fatal(err)
	}

	seedConfigs := func() {
		p.write(t, claudeTrust{}, `{"projects":{}}`)
		p.write(t, codexTrust{}, "# user config\n")
		p.write(t, agyTrust{}, `{"trustedWorkspaces":[]}`)
	}

	// 1. Default ("projects") trusts configured project folder and subfolders across all 3 harnesses,
	// while skipping unconfigured non-worktree folders and $HOME.
	seedConfigs()
	for _, l := range trustLists() {
		p.start(l, projDir)
		p.start(l, subDir)
		p.start(l, adhocDir)
		p.start(l, p.home)

		raw := []byte(p.read(t, l))
		if yes, err := l.trusts(raw, projDir); !yes || err != nil {
			t.Fatalf("%s (projects mode): expected configured project dir trusted, err=%v\n%s", l.program(), err, raw)
		}
		if yes, err := l.trusts(raw, subDir); !yes || err != nil {
			t.Fatalf("%s (projects mode): expected project subdir trusted, err=%v\n%s", l.program(), err, raw)
		}
		if yes, _ := l.trusts(raw, adhocDir); yes {
			t.Fatalf("%s (projects mode): unconfigured folder must not be trusted\n%s", l.program(), raw)
		}
		if yes, _ := l.trusts(raw, p.home); yes {
			t.Fatalf("%s (projects mode): $HOME must never be auto-trusted\n%s", l.program(), raw)
		}
	}
	// Permanent project folders have empty worktreePath so TakeOffTrust never removes them.
	if rec := p.records(t)["claude o-proto"]; rec.StringProp("state") != domain.TrustAdded || rec.StringProp("worktreePath") != "" {
		t.Fatalf("expected added trusted_folder with empty worktreePath, got %v", rec.Props)
	}

	// 2. Mode "all" trusts any non-home spawned folder (including unconfigured adhocDir), still skipping $HOME.
	seedConfigs()
	if _, err := p.store.Upsert(ctx, "setting", domain.TrustFoldersSetting, map[string]any{"value": domain.TrustFoldersAll}); err != nil {
		t.Fatal(err)
	}
	for _, l := range trustLists() {
		p.start(l, adhocDir)
		p.start(l, p.home)
		raw := []byte(p.read(t, l))
		if yes, err := l.trusts(raw, adhocDir); !yes || err != nil {
			t.Fatalf("%s (all mode): expected spawned folder trusted, err=%v\n%s", l.program(), err, raw)
		}
		if yes, _ := l.trusts(raw, p.home); yes {
			t.Fatalf("%s (all mode): $HOME must never be auto-trusted\n%s", l.program(), raw)
		}
	}

	// 3. Mode "worktrees" restricts back to linked worktrees of trusted repos only.
	seedConfigs()
	if _, err := p.store.Upsert(ctx, "setting", domain.TrustFoldersSetting, map[string]any{"value": domain.TrustFoldersWorktrees}); err != nil {
		t.Fatal(err)
	}
	for _, l := range trustLists() {
		p.start(l, projDir)
		if yes, _ := l.trusts([]byte(p.read(t, l)), projDir); yes {
			t.Fatalf("%s (worktrees mode): non-worktree project folder must not be trusted", l.program())
		}
	}

	// 4. Mode "off" disables pre-spawn trust completely.
	seedConfigs()
	if _, err := p.store.Upsert(ctx, "setting", domain.TrustFoldersSetting, map[string]any{"value": domain.TrustFoldersOff}); err != nil {
		t.Fatal(err)
	}
	wt := p.worktree(t, "wt-off")
	p.write(t, agyTrust{}, `{"trustedWorkspaces":["`+p.main+`"]}`)
	p.start(agyTrust{}, wt)
	if yes, _ := (agyTrust{}).trusts([]byte(p.read(t, agyTrust{})), wt); yes {
		t.Fatal("off mode must not trust linked worktree")
	}
}

package setup

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/store"
)

// trustPatience is how long a start waits at most for one of these files.
const trustPatience = 2 * time.Second

// Trust writes a worktree to the list of trusted folders of the program that starts in it, if
// that program trusts the main folder of the repo already.
type Trust struct{ store *store.Store }

// NewTrust makes one that writes wherever the environment of a program points. Mabuchii itself
// asks InstalledTrust.
func NewTrust(st *store.Store) *Trust { return &Trust{store: st} }

// InstalledTrust is nil unless this is the installed release and the user opted
// into agent config updates (via setup.auto_sync or a prior `mabu setup sync`).
// A test, development build, or unconfigured fresh install must never silently
// write to the user's agent config files.
func InstalledTrust(st *store.Store) *Trust {
	home, _ := os.UserHomeDir()
	if st == nil || home == "" || buildinfo.Current().Version == "dev" || installedMabuchii(home) == "" {
		return nil
	}
	if !setupOptedIn(context.Background(), st, home) {
		return nil
	}
	return NewTrust(st)
}

func setupOptedIn(ctx context.Context, st *store.Store, home string) bool {
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingAutoSync}); err == nil && rec.BoolProp("value") {
		return true
	}
	stateDir := filepath.Join(home, ".local", "share", "mabuchii")
	if p := st.Path(); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
		stateDir = filepath.Dir(p)
	}
	_, err := os.Stat(hashFilePath(stateDir))
	return err == nil
}

func (t *Trust) worktreesEnabled(ctx context.Context) bool {
	rec, err := t.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TrustWorktreesSetting})
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	return err == nil && (rec.Props["value"] == nil || rec.BoolProp("value"))
}

func (t *Trust) mode(ctx context.Context) string {
	if rec, err := t.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TrustFoldersSetting}); err == nil {
		switch m := strings.ToLower(strings.TrimSpace(rec.StringProp("value"))); m {
		case domain.TrustFoldersOff:
			return domain.TrustFoldersOff
		case domain.TrustFoldersWorktrees:
			if !t.worktreesEnabled(ctx) {
				return domain.TrustFoldersOff
			}
			return domain.TrustFoldersWorktrees
		case domain.TrustFoldersProjects, domain.TrustFoldersAll:
			return m
		}
	}
	if !t.worktreesEnabled(ctx) {
		return domain.TrustFoldersOff
	}
	return domain.TrustFoldersProjects
}

// isSafeAutoTrustFolder rejects empty paths, filesystem roots, and the user's home
// directory (or any ancestor of it), which harnesses either reject or treat as unsafe.
func isSafeAutoTrustFolder(folder, home string) bool {
	if folder == "" || !filepath.IsAbs(folder) || folder == filepath.Dir(folder) {
		return false
	}
	if home != "" && within(home, folder) {
		return false
	}
	return true
}

// configuredFolderRoot reports whether folder matches or lies inside a non-archived
// Mabuchii project (cwd/dirs), dir, repo, or worktree folder.
func (t *Trust) configuredFolderRoot(ctx context.Context, folder, home string) (string, bool) {
	if t.store == nil {
		return "", false
	}
	checkPath := func(raw string) (string, bool) {
		resolved := domain.ResolveCwd(raw)
		if resolved == "" {
			return "", false
		}
		cfg := gittrack.Canonical(resolved)
		if !isSafeAutoTrustFolder(cfg, home) {
			return "", false
		}
		if within(folder, cfg) {
			return cfg, true
		}
		return "", false
	}
	if projects, err := t.store.List(ctx, domain.Query{Kind: "project", Limit: 500}); err == nil {
		for _, rec := range projects {
			if rec.BoolProp("archived") {
				continue
			}
			if root, ok := checkPath(rec.StringProp("cwd")); ok {
				return root, true
			}
			for _, d := range domain.Strings(rec.Props["dirs"]) {
				if root, ok := checkPath(d); ok {
					return root, true
				}
			}
		}
	}
	for _, kind := range []string{"dir", "repo", "worktree"} {
		recs, err := t.store.List(ctx, domain.Query{Kind: kind, Limit: 1000})
		if err != nil {
			continue
		}
		for _, rec := range recs {
			if rec.BoolProp("archived") || (kind == "worktree" && rec.StringProp("status") == "removed") {
				continue
			}
			if root, ok := checkPath(rec.StringProp("path")); ok {
				return root, true
			}
		}
	}
	return "", false
}

// BeforeStart is the single pre-spawn folder-trust path for every harness about to start.
// Depending on agent.trust_folders ("worktrees" | "projects" | "all" | "off"), it trusts
// linked worktrees of already-trusted repos, configured Mabuchii project/dir/repo folders, or
// any non-home spawned folder. Failures are recorded on Trusted Folders without blocking spawn.
func (t *Trust) BeforeStart(start domain.ProgramStart, cwd string, env []string) {
	ctx, cancel := context.WithTimeout(store.Automatic(context.Background()), 10*time.Second)
	defer cancel()
	var lists []trustList
	for _, l := range trustLists() {
		if startsProgram(start, l) {
			lists = append(lists, l)
		}
	}
	mode := t.mode(ctx)
	if len(lists) == 0 || mode == domain.TrustFoldersOff {
		return
	}
	home := gittrack.Canonical(envValue(env, "HOME"))
	folder := gittrack.Canonical(cwd)
	if !isSafeAutoTrustFolder(folder, home) {
		return
	}
	var at gittrack.LinkedFolder
	looked, requireMain := false, true
	for _, l := range lists {
		file := l.file(env)
		src, err := os.ReadFile(file)
		if file == "" || errors.Is(err, fs.ErrNotExist) {
			continue // the program keeps no list yet
		}
		if yes, _ := l.trusts(src, folder); yes && err == nil {
			t.allWell(ctx, trustRef(l, folder, file))
			continue
		}
		if !looked {
			linkedAt, linked, gerr := gittrack.FindLinked(ctx, cwd)
			direct, configuredRoot := false, ""
			switch mode {
			case domain.TrustFoldersAll:
				direct = true
			case domain.TrustFoldersProjects:
				configuredRoot, direct = t.configuredFolderRoot(ctx, folder, home)
			}
			switch {
			case direct:
				if linked {
					at = linkedAt
				} else {
					at = gittrack.LinkedFolder{Folder: folder, Main: configuredRoot}
				}
				requireMain = false
			case gerr != nil:
				at = gittrack.LinkedFolder{Folder: folder}
				t.failed(ctx, l, at, file, errors.New("git did not say to which repo this folder belongs"))
				return
			case linked && t.worktreesEnabled(ctx):
				at = linkedAt
				requireMain = true
			default:
				return
			}
			looked = true
		}
		t.addWithPolicy(ctx, l, at, file, home, requireMain)
	}
}

// startsProgram finds the program in a command text too, such as cd x && claude. A name that is
// only a word there, and a text that cannot be taken apart for certain, count for nothing.
func startsProgram(start domain.ProgramStart, l trustList) bool {
	if start.Harness == l.program() || filepath.Base(start.Binary) == l.binary() {
		return true
	}
	run, _ := domain.ProgramsOf(start.Binary, start.Args)
	typed, _ := domain.ProgramsIn(start.Text)
	return slices.ContainsFunc(slices.Concat(run, typed), func(c domain.CommandWords) bool {
		return filepath.Base(c.Program) == l.binary()
	})
}

var (
	errTrustedByOther = errors.New("something else added it while Mabuchii was about to, so it is not Mabuchii's to take off")
	errMainNotTrusted = errors.New("the program stopped trusting the main folder while Mabuchii was about to write, so nothing was written")
)

// add writes one entry requiring the main repo folder to be trusted already.
func (t *Trust) add(ctx context.Context, l trustList, at gittrack.LinkedFolder, file, home string) {
	t.addWithPolicy(ctx, l, at, file, home, true)
}

// addWithPolicy writes one entry. The record says first what is about to happen, so that nothing is
// ever written unseen, and says that the entry is Mabuchii's only once the file has it from Mabuchii.
func (t *Trust) addWithPolicy(ctx context.Context, l trustList, at gittrack.LinkedFolder, file, home string, requireTrustedMain bool) {
	if !utf8.ValidString(at.Folder) || strings.ContainsFunc(at.Folder, unicode.IsControl) {
		t.failed(ctx, l, at, file, errors.New("the name of the folder has characters that Mabuchii does not write there"))
		return
	}
	planned, before, notNow := false, "", error(nil)
	wrote, err := changeTrustFile(ctx, l, file, func(src []byte) ([]byte, error) {
		if yes, err := l.trusts(src, at.Folder); yes || err != nil {
			notNow = errTrustedByOther
			return src, err
		}
		if err := t.retire(ctx, trustRef(l, at.Folder, file)); err != nil {
			return nil, err
		}
		if requireTrustedMain {
			if yes, err := l.covers(src, at.Main, gittrack.Canonical(home)); !yes || err != nil {
				notNow = errMainNotTrusted
				return src, err
			}
		}
		next, was, err := l.add(src, at.Folder)
		if err != nil {
			return nil, err
		}
		if !onlyAdded(l, src, next, at.Folder, was) {
			return nil, errOtherForm
		}
		if !planned || was != before {
			if err := t.plan(ctx, l, at, file, was); err != nil {
				return nil, err
			}
			planned, before = true, was
		}
		return next, nil
	})
	ctx = context.WithoutCancel(ctx) // what became of it is noted also when the time is up
	switch {
	case wrote:
		t.confirm(ctx, trustRef(l, at.Folder, file))
	case planned:
		t.failed(ctx, l, at, file, cmp.Or(err, notNow))
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		t.failed(ctx, l, at, file, err)
	}
}

// onlyAdded checks the new text before it is written: the program reads the folder as trusted,
// and without the entry the text is the old one, byte for byte.
func onlyAdded(l trustList, src, next []byte, folder, before string) bool {
	yes, err := l.trusts(next, folder)
	if err != nil || !yes {
		return false
	}
	back, err := l.takeOff(next, folder, before)
	return err == nil && bytes.Equal(bytes.TrimRight(back, "\r\n"), bytes.TrimRight(src, "\r\n"))
}

func trustRef(l trustList, folder, file string) domain.Ref {
	sum := sha256.Sum256([]byte(l.program() + "\n" + folder + "\n" + file))
	return domain.Ref{Kind: domain.TrustedFolderKind, ID: "trust-" + hex.EncodeToString(sum[:])[:10]}
}

// plan notes what is about to be written. The entry is not Mabuchii's yet.
func (t *Trust) plan(ctx context.Context, l trustList, at gittrack.LinkedFolder, file, before string) error {
	props := t.describe(ctx, l, at, file, domain.TrustAdding, "Mabuchii is about to write it. If this stays, Mabuchii was stopped in the middle, and does not take the entry off")
	props["before"], props["addedAt"], props["takenOffAt"] = before, "", ""
	ref := trustRef(l, at.Folder, file)
	_, err := t.store.Upsert(ctx, ref.Kind, ref.ID, props)
	return err
}

// confirm makes the entry Mabuchii's, to be taken off with the worktree.
func (t *Trust) confirm(ctx context.Context, ref domain.Ref) {
	_, _ = t.store.Patch(ctx, ref, map[string]any{"state": domain.TrustAdded, "note": "", "addedAt": time.Now().UTC().Format(time.RFC3339)})
}

var errOtherState = errors.New("the record is in another state")

// mabuchiiAdded reports whether the entry is one that Mabuchii wrote and did not take off yet.
func mabuchiiAdded(rec domain.Record) bool {
	return slices.Contains([]string{domain.TrustAdded, domain.TrustStuck}, rec.StringProp("state"))
}

// retire ends what Mabuchii owned, now that the file was read well and does not have the entry. One
// that comes later is somebody else's, until Mabuchii writes it again.
func (t *Trust) retire(ctx context.Context, ref domain.Ref) error {
	props := map[string]any{"state": domain.TrustNotAdded, "before": "", "note": "something else took the entry off, so one that comes later is not Mabuchii's to take off"}
	_, err := t.store.PatchIf(ctx, ref, props, func(rec domain.Record) error {
		if !mabuchiiAdded(rec) {
			return errOtherState
		}
		return nil
	})
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errOtherState) {
		return nil
	}
	return err
}

// failed notes why nothing was written. An entry that Mabuchii added earlier stays Mabuchii's, with
// what was there before it: only the note changes.
func (t *Trust) failed(ctx context.Context, l trustList, at gittrack.LinkedFolder, file string, why error) {
	ref := trustRef(l, at.Folder, file)
	only := func(added bool) func(domain.Record) error {
		return func(rec domain.Record) error {
			if mabuchiiAdded(rec) != added {
				return errOtherState
			}
			return nil
		}
	}
	if _, err := t.store.PatchIf(ctx, ref, map[string]any{"note": why.Error()}, only(true)); err == nil {
		return
	}
	props := t.describe(ctx, l, at, file, domain.TrustNotAdded, why.Error())
	if _, err := t.store.PatchIf(ctx, ref, props, only(false)); errors.Is(err, store.ErrNotFound) {
		_, _ = t.store.Create(ctx, ref.Kind, ref.ID, props)
	}
}

// allWell takes away the note of an earlier failure, now that the entry was seen in the file.
func (t *Trust) allWell(ctx context.Context, ref domain.Ref) {
	_, _ = t.store.PatchIf(ctx, ref, map[string]any{"note": ""}, func(rec domain.Record) error {
		if rec.StringProp("state") != domain.TrustAdded {
			return errOtherState
		}
		return nil
	})
}

func (t *Trust) describe(ctx context.Context, l trustList, at gittrack.LinkedFolder, file, state, note string) map[string]any {
	title := l.program() + " · " + filepath.Base(at.Folder)
	props := map[string]any{"title": title, "state": state, "program": l.program(), "folder": at.Folder, "file": file, "note": note, "worktreePath": at.Worktree, "repoFolder": at.Main}
	if at.Worktree != "" {
		if recs, err := t.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"path": at.Worktree}}); err == nil {
			for _, rec := range recs {
				if rec.StringProp("status") != "removed" {
					props["worktreeId"] = rec.ID
				}
			}
		}
	}
	return props
}

// TakeOffTrust takes off the entries that Mabuchii added for a worktree that it removed, and those
// that it could not take off earlier. It says what it did, for the message of the removal.
func TakeOffTrust(ctx context.Context, st *store.Store, worktree string) string {
	recs, err := st.List(ctx, domain.Query{Kind: domain.TrustedFolderKind, IncludeArchived: true})
	if err != nil || len(recs) == 0 {
		return ""
	}
	ctx, worktree = store.Automatic(ctx), gittrack.Canonical(worktree)
	var off, stuck []string
	for _, rec := range recs {
		state, path := rec.StringProp("state"), rec.StringProp("worktreePath")
		if state != domain.TrustStuck && (state != domain.TrustAdded || path != worktree) {
			continue
		}
		if _, err := os.Lstat(path); path == "" || !errors.Is(err, fs.ErrNotExist) {
			continue // it is there again
		}
		i := slices.IndexFunc(trustLists(), func(l trustList) bool { return l.program() == rec.StringProp("program") })
		if i < 0 {
			continue
		}
		l, folder := trustLists()[i], rec.StringProp("folder")
		_, err := changeTrustFile(ctx, l, rec.StringProp("file"), func(src []byte) ([]byte, error) {
			return l.takeOff(src, folder, rec.StringProp("before"))
		})
		props := map[string]any{"state": domain.TrustTakenOff, "note": "", "takenOffAt": time.Now().UTC().Format(time.RFC3339)}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			props = map[string]any{"state": domain.TrustStuck, "note": err.Error() + ". Mabuchii tries again when it removes the next worktree"}
			stuck = append(stuck, l.program())
		} else {
			off = append(off, l.program())
		}
		_, _ = st.Patch(ctx, rec.Ref(), props)
	}
	said := ""
	if len(off) > 0 {
		said = ". Taken off the trusted folders of " + strings.Join(off, ", ")
	}
	if len(stuck) > 0 {
		said += ". Still in the trusted folders of " + strings.Join(stuck, ", ") + ": the record there says why"
	}
	return said
}

// changeTrustFile changes the file of a program that may write it at the same moment. Each try
// reads it again, and replaces it only while it is still what was read. wrote is true only when
// this call replaced it.
func changeTrustFile(ctx context.Context, l trustList, file string, change func(src []byte) ([]byte, error)) (wrote bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, trustPatience)
	defer cancel()
	unlock, err := lockTrustFile(ctx, l, file)
	if err != nil {
		return false, err
	}
	defer unlock()
	for {
		src, err := os.ReadFile(file)
		if err != nil {
			return false, err
		}
		next, err := change(src)
		if err != nil || bytes.Equal(next, src) {
			return false, err
		}
		if st, err := os.Stat(file); err != nil {
			return false, err
		} else if st.Mode().Perm()&0o200 == 0 {
			return false, errors.New("the file is set to read only, so nothing was written")
		}
		if err = replaceExisting(file, src, next); !errors.Is(err, errFileChanged) {
			return err == nil, err
		}
		if !pause(ctx) {
			return false, errors.New("other programs kept writing the file, so nothing was written")
		}
	}
}

// lockTrustFile keeps out another start, also of another Mabuchii, and the program itself if it
// uses a lock. A lock that somebody else left is never taken away.
func lockTrustFile(ctx context.Context, l trustList, file string) (unlock func(), err error) {
	target, err := filepath.EvalSymlinks(file)
	if err != nil {
		return nil, err
	}
	dir, err := os.Open(filepath.Dir(target)) // locking the folder leaves no file behind
	if err != nil {
		return nil, err
	}
	for {
		if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) || !pause(ctx) {
			dir.Close()
			return nil, fmt.Errorf("the folder of the file is locked, so nothing was written")
		}
	}
	lock := l.lock(file)
	if lock == "" {
		return func() { dir.Close() }, nil
	}
	for {
		if err = os.Mkdir(lock, 0o755); err == nil {
			return func() { _ = os.Remove(lock); dir.Close() }, nil
		}
		if !errors.Is(err, fs.ErrExist) || !pause(ctx) {
			dir.Close()
			return nil, fmt.Errorf("the program has the file locked (%s), so nothing was written", lock)
		}
	}
}

func pause(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(20 * time.Millisecond):
		return true
	}
}

func isEmptyFile(path string) bool {
	st, err := os.Stat(path)
	return err != nil || st.Size() == 0
}

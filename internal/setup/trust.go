package setup

import (
	"bytes"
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

	"bright/internal/buildinfo"
	"bright/internal/domain"
	"bright/internal/gittrack"
	"bright/internal/store"
)

// trustPatience is how long a start waits at most for one of these files.
const trustPatience = 2 * time.Second

// Trust writes a worktree to the list of trusted folders of the program that starts in it, if
// that program trusts the main folder of the repo already.
type Trust struct{ store *store.Store }

// NewTrust makes one that writes wherever the environment of a program points. Bright itself
// asks InstalledTrust.
func NewTrust(st *store.Store) *Trust { return &Trust{store: st} }

// InstalledTrust is nil unless this is the installed release. A test or a development build
// must never write to the real files of the person.
func InstalledTrust(st *store.Store) *Trust {
	home, _ := os.UserHomeDir()
	if st == nil || home == "" || buildinfo.Current().Version == "dev" || installedBright(home) == "" {
		return nil
	}
	return NewTrust(st)
}

func (t *Trust) on(ctx context.Context) bool {
	rec, err := t.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TrustWorktreesSetting})
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	return err == nil && (rec.Props["value"] == nil || rec.BoolProp("value"))
}

// BeforeStart does it for each program that is about to start. What goes wrong is noted on the
// record of the folder, and the program starts all the same.
func (t *Trust) BeforeStart(start domain.ProgramStart, cwd string, env []string) {
	ctx, cancel := context.WithTimeout(store.Automatic(context.Background()), 10*time.Second)
	defer cancel()
	var lists []trustList
	for _, l := range trustLists() {
		if startsProgram(start, l) {
			lists = append(lists, l)
		}
	}
	if len(lists) == 0 || !t.on(ctx) {
		return
	}
	var at gittrack.LinkedFolder
	looked := false
	for _, l := range lists {
		file := l.file(env)
		src, err := os.ReadFile(file)
		if file == "" || errors.Is(err, fs.ErrNotExist) {
			continue // the program keeps no list yet
		}
		if yes, _ := l.trusts(src, gittrack.Canonical(cwd)); yes && err == nil {
			continue
		}
		if !looked {
			var linked bool
			var gerr error
			if at, linked, gerr = gittrack.FindLinked(ctx, cwd); gerr != nil {
				at = gittrack.LinkedFolder{Folder: gittrack.Canonical(cwd)}
				t.note(ctx, l, at, file, domain.TrustNotAdded, "", errors.New("git did not say to which repo this folder belongs"))
				return
			} else if !linked {
				return
			}
			looked = true
		}
		t.add(ctx, l, at, file, envValue(env, "HOME"))
	}
}

// startsProgram finds the program in a command text too, such as cd x && claude.
func startsProgram(start domain.ProgramStart, l trustList) bool {
	if start.Harness == l.program() || filepath.Base(start.Binary) == l.binary() {
		return true
	}
	words := strings.FieldsFunc(start.Text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`;&|()"'`+"`", r) })
	return slices.ContainsFunc(words, func(w string) bool { return filepath.Base(w) == l.binary() })
}

// add writes one entry. The record comes first, so that nothing is ever written unseen.
func (t *Trust) add(ctx context.Context, l trustList, at gittrack.LinkedFolder, file, home string) {
	if !utf8.ValidString(at.Folder) || strings.ContainsFunc(at.Folder, unicode.IsControl) {
		t.note(ctx, l, at, file, domain.TrustNotAdded, "", errors.New("the name of the folder has characters that Bright does not write there"))
		return
	}
	before, noted := "", error(nil)
	err := changeTrustFile(ctx, l, file, func(src []byte) ([]byte, error) {
		if yes, err := l.trusts(src, at.Folder); yes || err != nil {
			return src, err
		}
		if yes, err := l.covers(src, at.Main, gittrack.Canonical(home)); !yes || err != nil {
			return src, err
		}
		next, was, err := l.add(src, at.Folder)
		if err != nil {
			return nil, err
		}
		if !onlyAdded(l, src, next, at.Folder, was) {
			return nil, errOtherForm
		}
		if was != before {
			before = was
			if noted = t.note(ctx, l, at, file, domain.TrustAdded, before, nil); noted != nil {
				return nil, noted
			}
		}
		return next, nil
	})
	if err != nil && noted == nil && !errors.Is(err, fs.ErrNotExist) {
		_ = t.note(ctx, l, at, file, domain.TrustNotAdded, before, err)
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

func (t *Trust) note(ctx context.Context, l trustList, at gittrack.LinkedFolder, file, state, before string, why error) error {
	title := l.program() + " · " + filepath.Base(at.Folder)
	props := map[string]any{"title": title, "state": state, "program": l.program(), "folder": at.Folder, "file": file, "note": "", "worktreePath": at.Worktree, "repoFolder": at.Main}
	if before != "" {
		props["before"] = before
	}
	if why != nil {
		props["note"] = why.Error()
	}
	if state == domain.TrustAdded {
		props["addedAt"], props["takenOffAt"] = time.Now().UTC().Format(time.RFC3339), ""
	}
	if at.Worktree != "" {
		if recs, err := t.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"path": at.Worktree}}); err == nil {
			for _, rec := range recs {
				if rec.StringProp("status") != "removed" {
					props["worktreeId"] = rec.ID
				}
			}
		}
	}
	ref := trustRef(l, at.Folder, file)
	_, err := t.store.Upsert(ctx, ref.Kind, ref.ID, props)
	return err
}

// TakeOffTrust takes off the entries that Bright added for a worktree that it removed, and those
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
		err := changeTrustFile(ctx, l, rec.StringProp("file"), func(src []byte) ([]byte, error) {
			return l.takeOff(src, folder, rec.StringProp("before"))
		})
		props := map[string]any{"state": domain.TrustTakenOff, "note": "", "takenOffAt": time.Now().UTC().Format(time.RFC3339)}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			props = map[string]any{"state": domain.TrustStuck, "note": err.Error() + ". Bright tries again when it removes the next worktree"}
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
// reads it again, and replaces it only while it is still what was read.
func changeTrustFile(ctx context.Context, l trustList, file string, change func(src []byte) ([]byte, error)) error {
	ctx, cancel := context.WithTimeout(ctx, trustPatience)
	defer cancel()
	unlock, err := lockTrustFile(ctx, l, file)
	if err != nil {
		return err
	}
	defer unlock()
	for {
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		next, err := change(src)
		if err != nil || bytes.Equal(next, src) {
			return err
		}
		if st, err := os.Stat(file); err != nil {
			return err
		} else if st.Mode().Perm()&0o200 == 0 {
			return errors.New("the file is set to read only, so nothing was written")
		}
		if _, err = replaceFile(file, src, next, false); !errors.Is(err, errFileChanged) {
			return err
		}
		if !pause(ctx) {
			return errors.New("other programs kept writing the file, so nothing was written")
		}
	}
}

// lockTrustFile keeps out another start, also of another Bright, and the program itself if it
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

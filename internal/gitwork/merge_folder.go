package gitwork

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/gittrack"
)

const folderWait = 2 * time.Minute // for another one that makes or removes the same folder

// Claim says for which run a folder is made. The folder belongs to that run until the run lets it
// go or has ended.
type Claim struct {
	run    string
	goesOn func(ctx context.Context, run string) (bool, error)
}

// ClaimFor needs a way to tell whether another run still goes on. run is empty for a call from
// outside of a run: it owns nothing, and takes nothing away from a run either.
func ClaimFor(run string, goesOn func(ctx context.Context, run string) (bool, error)) Claim {
	return Claim{run: run, goesOn: goesOn}
}

func (c Claim) owner() string { return c.run }

// overBefore reports whether a folder is from another run. After mayTake that run has ended, so
// nobody goes on with what it left there. This run itself, and nobody, can still be at work.
func (c Claim) overBefore(owner string) bool { return owner != "" && owner != c.run }

// mayTake refuses a folder of another run that goes on, or of which nobody knows.
func (c Claim) mayTake(ctx context.Context, folder, owner string) error {
	if owner == "" || owner == c.run {
		return nil
	}
	if c.goesOn == nil {
		return fmt.Errorf("%s belongs to the run %s", folder, owner)
	}
	on, err := c.goesOn(ctx, owner)
	if err != nil {
		return fmt.Errorf("%s belongs to the run %s, and nobody can tell whether that has ended: %w", folder, owner, err)
	}
	if on {
		return fmt.Errorf("%s belongs to the run %s, which has not ended. Wait for it, or name another folder", folder, owner)
	}
	return nil
}

// ownNote is in what git knows of a folder that Bright made for branches it put together.
const ownNote = "bright-merge-set.json"

type ownFolder struct {
	Commit string `json:"commit"`
	Done   bool   `json:"done"`          // false: Bright was stopped while it filled the folder
	Run    string `json:"run,omitempty"` // whose it is
}

func readOwn(admin string) (own ownFolder, ok bool) {
	if admin == "" {
		return own, false
	}
	raw, err := os.ReadFile(filepath.Join(admin, ownNote))
	return own, err == nil && json.Unmarshal(raw, &own) == nil
}

func (o ownFolder) finished() bool { return o.Done }
func (o ownFolder) owner() string  { return o.Run }
func (o ownFolder) commit() string { return o.Commit }

func (o ownFolder) write(admin string) error { return writeWhole(filepath.Join(admin, ownNote), o) }

func writeWhole(name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.WriteFile(name+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(name+".new", name)
}

// intent is what Bright is about to do with a folder. It is written before anything changes and
// taken away at the end, so one that is still there tells what was cut off.
type intent struct {
	Commit   string               `json:"commit"` // that goes into the folder
	Run      string               `json:"run,omitempty"`
	Removing *gittrack.Unfinished `json:"removing,omitempty"` // what was there before
	Kept     string               `json:"kept,omitempty"`     // of what was there
	Notes    []string             `json:"notes,omitempty"`
}

func (i intent) removal() *gittrack.Unfinished { return i.Removing }
func (i intent) note() ownFolder               { return ownFolder{Commit: i.Commit, Run: i.Run} }
func (i intent) saved() saved                  { return saved{ref: i.Kept, notes: i.Notes} }

// after is the same with what was kept, so that a later call can still tell.
func (i intent) after(what saved) intent {
	i.Kept, i.Notes = what.where(), what.also()
	return i
}

// saved is where copies are of what was in a folder before.
type saved struct {
	ref   string
	notes []string
}

func (s saved) where() string  { return s.ref }
func (s saved) also() []string { return append([]string{}, s.notes...) }

func (s saved) and(more saved) saved {
	return saved{ref: cmp.Or(more.where(), s.ref), notes: append(s.also(), more.also()...)}
}

// mergeFolder is a folder for branches that were put together. Only one program has it at a time.
type mergeFolder struct {
	repo *Repo
	path string
	plan string // the file with the intent
}

func (r *Repo) mergeFolder(ctx context.Context, path string) (m *mergeFolder, unlock func(), err error) {
	if !filepath.IsAbs(path) {
		return nil, nil, fmt.Errorf("the folder has to begin at /: %s", path)
	}
	common, err := r.common(ctx)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(common, "bright-merge-set")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256([]byte(gittrack.Canonical(path)))
	name := filepath.Join(dir, hex.EncodeToString(sum[:8]))
	unlock, err = lockFile(ctx, name+".lock", folderWait, "somebody else makes or removes "+path)
	return &mergeFolder{repo: r, path: path, plan: name + ".json"}, unlock, err
}

func (m *mergeFolder) intent() (*intent, error) {
	raw, err := os.ReadFile(m.plan)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	i := &intent{}
	return i, json.Unmarshal(raw, i)
}

func (m *mergeFolder) intend(i intent) error { return writeWhole(m.plan, i) }

func (m *mergeFolder) settled() error {
	if err := os.Remove(m.plan); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (m *mergeFolder) foreign() error {
	return fmt.Errorf("%s is there already, and Bright did not make it for this. Name another folder, or none", m.path)
}

// settle finishes or undoes what was cut off. kept is the copy that was made by a removal which
// is finished now.
func (m *mergeFolder) settle(ctx context.Context, claim Claim) (kept saved, err error) {
	i, err := m.intent()
	if err != nil {
		return kept, fmt.Errorf("what Bright was doing with %s cannot be read from %s: %w", m.path, m.plan, err)
	}
	if i != nil {
		kept = i.saved()
		if i.removal() != nil {
			before, err := m.finishRemoval(ctx, *i.removal())
			if err != nil {
				return kept, err
			}
			kept = kept.and(before)
		}
	}
	c, known, err := m.repo.checkoutAt(ctx, m.path)
	if err != nil {
		return kept, err
	}
	if known {
		lost, err := m.settleKnown(ctx, c, i, claim)
		if err != nil {
			return kept, err
		}
		kept = kept.and(saved{ref: lost})
	}
	return kept, m.settled()
}

func (m *mergeFolder) finishRemoval(ctx context.Context, u gittrack.Unfinished) (kept saved, err error) {
	if err := u.Check(ctx); err != nil {
		return kept, nil // it says nothing that can be used, so what is there now decides
	}
	back, copied, err := gittrack.Resume(ctx, u)
	if back && (err == nil || u.InPlace()) {
		return kept, nil
	}
	if err != nil {
		return kept, fmt.Errorf("an earlier removal of %s was cut off, and cannot be brought to an end: %w. What is left is in %s", m.path, err, u.Where())
	}
	return saved{ref: copied.Ref, notes: copied.Notes}, nil
}

// settleKnown is for a folder that git has at this path. kept is where a commit is that was only there.
func (m *mergeFolder) settleKnown(ctx context.Context, c checkout, i *intent, claim Claim) (kept string, err error) {
	aside := m.path + gittrack.AsideSuffix
	own, noted := readOwn(c.record())
	switch {
	case there(aside) && !there(m.path): // a removal by somebody who left no intent here
		if !there(filepath.Join(aside, ".git")) {
			return "", fmt.Errorf("a removal of %s was cut off, and what is left is in %s. worktree.cleanup_merged with this folder finishes it", m.path, aside)
		}
		common, err := m.repo.common(ctx)
		if err != nil {
			return "", err
		}
		u := gittrack.Unfinished{Home: c.path(), Aside: c.path() + gittrack.AsideSuffix, Admin: c.record(), Repo: strings.TrimSuffix(common, "/.git")}
		if back, _, err := gittrack.Resume(ctx, u); err != nil || !back {
			return "", errors.Join(fmt.Errorf("a removal of %s was cut off, and %s could not be put back", m.path, aside), err)
		}
		return "", nil
	case i != nil && !noted && m.onlyBegun(c): // stopped before the note was there
		own = i.note()
	case !c.missing() || !noted:
		return "", nil
	}
	if err := claim.mayTake(ctx, m.path, own.owner()); err != nil {
		return "", err
	}
	return m.forget(ctx, c, own)
}

// onlyBegun reports whether nobody can have put anything into the folder yet.
func (m *mergeFolder) onlyBegun(c checkout) bool {
	entries, err := os.ReadDir(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return c.on() == ""
	}
	return err == nil && c.on() == "" && (len(entries) == 0 || len(entries) == 1 && entries[0].Name() == ".git")
}

// forget takes out what git has of a folder of Bright that somebody deleted.
func (m *mergeFolder) forget(ctx context.Context, c checkout, own ownFolder) (kept string, err error) {
	if parent := filepath.Dir(m.path); !there(parent) {
		return "", fmt.Errorf("%s is not there, and neither is %s: is its disk connected?", m.path, parent)
	}
	if reason, err := os.ReadFile(filepath.Join(c.record(), "locked")); err == nil && strings.TrimSpace(string(reason)) != "initializing" && !gittrack.IsOwnLock(string(reason)) {
		return "", fmt.Errorf("%s is not there, and somebody locked it (%s): git worktree unlock lets it go", m.path, strings.TrimSpace(string(reason)))
	}
	// A commit that somebody made there and that nothing else holds is kept.
	if raw, err := os.ReadFile(filepath.Join(c.record(), "HEAD")); err == nil && c.on() == "" {
		head := strings.TrimSpace(string(raw))
		if head != own.commit() && commitID.MatchString(head) && m.repo.commitOf(ctx, head) != "" {
			kept = fmt.Sprintf("%s%s-%s", gittrack.KeptRefs, short(head), time.Now().UTC().Format("20060102-150405"))
			if _, err := m.repo.git(ctx, "update-ref", kept+"/head", head); err != nil {
				return "", err
			}
		}
	}
	_ = os.Remove(m.path) // only when it is empty
	_, err = m.repo.git(ctx, "worktree", "remove", "--force", "--force", "--", c.path())
	return kept, err
}

// makeRoom takes away what MergeSet made earlier. Any other folder stays, and so does one of a run
// that goes on. What is not committed stops it too, unless the run that left it is over: then that
// is saved first, and the notes say where.
func (m *mergeFolder) makeRoom(ctx context.Context, next intent, claim Claim) (kept saved, err error) {
	if kept, err = m.settle(ctx, claim); err != nil {
		return kept, err
	}
	entries, err := os.ReadDir(m.path)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(entries) == 0 {
		return kept, nil
	}
	if err != nil {
		return kept, err
	}
	c, known, err := m.repo.checkoutAt(ctx, m.path)
	if err != nil {
		return kept, err
	}
	own, noted := readOwn(c.record())
	if !known || !noted {
		return kept, m.foreign()
	}
	if err := claim.mayTake(ctx, m.path, own.owner()); err != nil {
		return kept, err
	}
	if c.on() != "" {
		return kept, fmt.Errorf("somebody made a branch in %s: it stays as it is", m.path)
	}
	var left []string // by a run that is over
	if own.finished() {
		files, err := m.repo.at(m.path).open(ctx)
		if err != nil {
			return kept, err
		}
		if claim.overBefore(own.owner()) {
			left = files
		} else if len(files) > 0 {
			return kept, fmt.Errorf("%s stays as it is, because this is not committed there: %s", m.path, some(files))
		}
	}
	// With a copy of what is in no branch, such as the texts of a release that failed.
	gone, err := gittrack.Remove(ctx, gittrack.Removal{
		Worktree: m.path, Base: next.note().commit(), Name: filepath.Base(m.path), Force: true, IgnoredTo: m.repo.keeps(),
		Save: func(u gittrack.Unfinished) error {
			if ref := u.Kept.Ref + "/files"; len(left) > 0 && u.Kept.Refs[ref] != "" {
				kept = kept.and(saved{notes: []string{fmt.Sprintf("the run %s is over and left files in %s that were not committed: %s. They are saved in %s", own.owner(), m.path, some(left), ref)}})
			}
			next.Removing = &u
			return m.intend(next.after(kept))
		},
	})
	if err != nil {
		if u := next.removal(); u != nil && u.InPlace() {
			err = errors.Join(err, m.settled())
		}
		return kept, err
	}
	return kept.and(saved{ref: gone.Ref, notes: gone.Notes}), nil
}

// checkout makes the folder with a commit in it. kept says where a copy is of what was in the
// folder before and in no branch.
func (r *Repo) checkout(ctx context.Context, into, commit string, claim Claim) (folder string, kept saved, err error) {
	if into == "" {
		common, err := r.common(ctx)
		if err != nil {
			return "", kept, err
		}
		repo := strings.TrimSuffix(common, "/.git")
		parent := filepath.Join(filepath.Dir(repo), ".bright-worktrees")
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return "", kept, err
		}
		if into, err = os.MkdirTemp(parent, filepath.Base(repo)+"-together-"); err != nil {
			return "", kept, err
		}
	}
	m, unlock, err := r.mergeFolder(ctx, into)
	if err != nil {
		return "", kept, err
	}
	defer unlock()
	next := intent{Commit: commit, Run: claim.owner()}
	if kept, err = m.makeRoom(ctx, next, claim); err != nil {
		return "", kept, err
	}
	if err := m.intend(next.after(kept)); err != nil {
		return "", kept, err
	}
	if err := m.fill(ctx, next.note()); err != nil {
		return "", kept, err
	}
	return into, kept, m.settled()
}

// fill takes back what it began when it fails. When it is cut off, the intent stays.
func (m *mergeFolder) fill(ctx context.Context, own ownFolder) (err error) {
	r := m.repo
	if _, err := r.git(ctx, "-c", noHooks, "worktree", "add", "--quiet", "--detach", "--no-checkout", "--", m.path, own.commit()); err != nil {
		_ = os.Remove(m.path) // only when it is empty
		_, serr := m.settle(context.WithoutCancel(ctx), Claim{run: own.owner()})
		return errors.Join(err, serr)
	}
	defer func() {
		if err != nil { // it was made a moment ago, and nobody else knows it
			_, rerr := r.git(context.WithoutCancel(ctx), "worktree", "remove", "--force", "--", m.path)
			err = errors.Join(err, rerr)
		}
	}()
	in := r.at(m.path)
	_, admin, err := in.top(ctx)
	if err != nil {
		return err
	}
	if err := own.write(admin); err != nil {
		return err
	}
	if _, err := in.git(ctx, "-c", noHooks, "reset", "--quiet", "--hard", own.commit()); err != nil {
		return err
	}
	own.Done = true
	return own.write(admin)
}

// LetGo lets a folder go that MergeSet made, for a run that has it or when that has ended. remove
// takes away the folder that is there. own is false for a folder that is not one of these; a
// folder that is gone, also for git, is let go already.
func (r *Repo) LetGo(ctx context.Context, folder string, claim Claim, remove func() error) (own, gone bool, err error) {
	if !filepath.IsAbs(folder) {
		return false, false, nil
	}
	m, unlock, err := r.mergeFolder(ctx, folder)
	if err != nil {
		return false, false, err
	}
	defer unlock()
	c, known, err := r.checkoutAt(ctx, folder)
	if err != nil {
		return false, false, err
	}
	i, err := m.intent()
	if err != nil {
		return false, false, err
	}
	note, noted := readOwn(c.record())
	if !known && i == nil {
		return false, !there(folder), nil
	}
	if !noted && i == nil {
		return false, false, nil
	}
	if !noted {
		note = i.note()
	}
	if err := claim.mayTake(ctx, folder, note.owner()); err != nil {
		return true, false, err
	}
	// Without its .git, only who began that removal can finish it: that is remove.
	half := there(folder+gittrack.AsideSuffix) && !there(filepath.Join(folder+gittrack.AsideSuffix, ".git"))
	if !half || i != nil && i.removal() != nil {
		if _, err := m.settle(ctx, claim); err != nil {
			return true, false, err
		}
		if _, known, err = r.checkoutAt(ctx, folder); err != nil {
			return true, false, err
		}
		if !known {
			return true, !there(folder), nil
		}
	}
	return true, false, remove()
}

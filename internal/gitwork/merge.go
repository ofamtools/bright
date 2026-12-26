package gitwork

import (
	"context"
	"errors"
	"strings"
)

// Clash is two branches that change the same places.
type Clash struct {
	Branch string   `json:"branch"`
	With   string   `json:"with"`  // empty when the branch itself is gone, or no longer has its commit
	Files  []string `json:"files"` // empty when git names none
	Why    string   `json:"why"`   // in the words of git
}

func clashOf(branch, with string, k *knot) Clash {
	return Clash{Branch: branch, With: with, Files: k.files(), Why: k.why()}
}

// MergedSet is what came of putting branches together.
type MergedSet struct {
	Answer  string   `json:"answer"` // merged, nothing_new when the base has all of it already, or none
	Folder  string   `json:"folder"`
	Commit  string   `json:"commit"`
	Base    string   `json:"base"`    // the commit they were put on
	Merged  []string `json:"merged"`  // by name, in order
	Commits []string `json:"commits"` // of those, in the same order
	Clashed []string `json:"clashed"` // by name
	Clashes []Clash  `json:"clashes"` // why
	Kept    string   `json:"kept"`    // where a copy is of what was in the folder before
	Notes   []string `json:"notes"`   // what else to know of that
}

// CheckClash says which branches clash with the base, and which of the others clash with each
// other when both are on the base. Nothing is written into the repo.
func (r *Repo) CheckClash(ctx context.Context, base string, branches []string) ([]Clash, error) {
	list, err := r.findAll(ctx, branches)
	if err != nil {
		return nil, err
	}
	on, err := r.base(ctx, base)
	if err != nil {
		return nil, err
	}
	b, err := r.bench(ctx, on.commit, false)
	if err != nil {
		return nil, err
	}
	defer b.close()
	out := []Clash{}
	joined := make([]string, len(list)) // each one alone on the base
	for i, one := range list {
		commit, k, err := b.join(ctx, on.commit, one)
		if err != nil {
			return nil, err
		}
		if joined[i] = commit; k != nil {
			out = append(out, clashOf(one.name, on.name, k))
		}
	}
	for i, one := range list {
		for j, earlier := range list[:i] {
			if joined[i] == "" || joined[j] == "" {
				continue
			}
			_, k, err := b.join(ctx, joined[j], one)
			if err != nil {
				return nil, err
			}
			if k != nil {
				out = append(out, clashOf(one.name, earlier.name, k))
			}
		}
	}
	return out, nil
}

// MergeSet puts the branches on the base, one after the other, and leaves out what clashes with
// those before it. The result is checked out on no branch, in a folder of its own, which belongs
// to the run that asks for it.
func (r *Repo) MergeSet(ctx context.Context, base string, branches []string, into string, claim Claim) (MergedSet, error) {
	on, err := r.base(ctx, base)
	if err != nil {
		return MergedSet{}, err
	}
	list, gone, err := r.findThose(ctx, branches, on)
	if err != nil {
		return MergedSet{}, err
	}
	b, err := r.bench(ctx, on.commit, true)
	if err != nil {
		return MergedSet{}, err
	}
	defer b.close()
	set := MergedSet{Commit: on.commit, Base: on.commit, Merged: []string{}, Commits: []string{}, Clashed: []string{}, Clashes: []Clash{}}
	for _, clash := range gone {
		set.Clashed, set.Clashes = append(set.Clashed, clash.Branch), append(set.Clashes, clash)
	}
	var in []point
	for _, one := range list {
		commit, k, err := b.join(ctx, set.Commit, one)
		if err != nil {
			return MergedSet{}, err
		}
		if k != nil {
			set.Clashed = append(set.Clashed, one.name)
			set.Clashes = append(set.Clashes, clashOf(one.name, b.clashesWith(ctx, on, in, one), k))
			continue
		}
		set.Commit, in = commit, append(in, one)
		set.Merged, set.Commits = append(set.Merged, one.name), append(set.Commits, one.commit)
	}
	switch {
	case len(set.Merged) == 0:
		set.Answer = "none"
	case set.Commit == on.commit:
		set.Answer = "nothing_new"
	default:
		set.Answer = "merged"
	}
	folder, kept, err := r.checkout(ctx, into, set.Commit, claim)
	set.Folder, set.Kept, set.Notes = folder, kept.where(), kept.also()
	return set, err
}

// findThose finds branches that go on a base. One that is named with its commit, and was deleted or made
// anew since, holds up none of the others: it is left out with the reason, unless the base has it.
func (r *Repo) findThose(ctx context.Context, names []string, on point) (list []point, gone []Clash, err error) {
	if len(names) == 0 {
		return nil, nil, errors.New("name at least one branch")
	}
	var lost []*leftError
	for _, name := range names {
		one, err := r.findAll(ctx, []string{name})
		var left *leftError
		if !errors.As(err, &left) {
			if err != nil {
				return nil, nil, err
			}
			list = append(list, one...)
			continue
		}
		if _, err := r.git(ctx, "rev-parse", "--git-dir"); err != nil { // then git says nothing about anything
			return nil, nil, err
		}
		branch, _, _ := strings.Cut(name, ":")
		if left.found() != "" && r.contains(ctx, left.found(), on.commit) {
			list = append(list, point{name: branch, commit: left.found()})
			continue
		}
		gone, lost = append(gone, Clash{Branch: branch, Files: []string{}, Why: left.Error()}), append(lost, left)
	}
	// The commit of one that is in another one, which does not have its own either: that is a list in the
	// wrong order, and a mistake of whoever wrote it.
	for i, left := range lost {
		for j, other := range gone {
			if p, err := r.find(ctx, other.Branch); i != j && left.found() != "" && err == nil && r.contains(ctx, left.found(), p.commit) {
				return nil, nil, left
			}
		}
	}
	return list, gone, nil
}

// clashesWith names the one that a branch clashes with, when it is one alone.
func (b *bench) clashesWith(ctx context.Context, base point, in []point, one point) string {
	if _, k, err := b.join(ctx, base.commit, one); err != nil || k != nil {
		return base.name
	}
	var names []string
	for _, other := range in {
		commit, _, err := b.join(ctx, base.commit, other)
		if err == nil && commit != "" {
			if _, k, err := b.join(ctx, commit, one); err == nil && k != nil {
				return other.name
			}
		}
		names = append(names, other.name)
	}
	return strings.Join(names, " and ")
}

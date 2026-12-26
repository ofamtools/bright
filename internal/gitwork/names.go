package gitwork

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// point is a commit, and the name that it was asked for by.
type point struct {
	name   string
	commit string
	ref    string // the full name in git; empty for a commit without one
}

var commitID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// checkName refuses what is no plain name of a branch or tag. Names come from others: one must
// not act as an option of git, as a range, as a force sign or as a pattern.
func checkName(name string) error {
	bad := name == "" || name == "HEAD" || name == "@" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "+") ||
		strings.ContainsAny(name, " ~^:?*[\\\x7f") || strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.HasSuffix(name, ".") ||
		strings.ContainsFunc(name, func(c rune) bool { return c < ' ' })
	for part := range strings.SplitSeq(name, "/") {
		bad = bad || part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock")
	}
	if bad {
		return fmt.Errorf("%q is not the name of a branch or tag", name)
	}
	return nil
}

// leftError means that a branch does not have the commit any more that it is asked for with.
type leftError struct {
	why    string
	commit string // when it is here at all
}

func (e *leftError) Error() string { return e.why }

// found is the commit, or empty when it is not here at all.
func (e *leftError) found() string { return e.commit }

// find is the commit of a branch, a tag or a commit ID. name:commit is that branch at exactly
// that commit, whatever was added to it since; the commit has to be in the
// branch. An empty name is the commit of the folder.
func (r *Repo) find(ctx context.Context, name string) (point, error) {
	if name == "" || name == "HEAD" {
		commit, err := r.Head(ctx)
		return point{name: "HEAD", commit: commit, ref: "HEAD"}, err
	}
	if branch, commit, ok := strings.Cut(name, ":"); ok {
		if err := checkName(branch); err != nil {
			return point{}, err
		}
		if !commitID.MatchString(commit) {
			return point{}, fmt.Errorf("%q is not a commit", commit)
		}
		full := r.commitOf(ctx, commit)
		if full == "" {
			return point{}, &leftError{why: fmt.Sprintf("the commit %s of %s is not here", short(commit), branch)}
		}
		known := false
		for _, ref := range refsFor(branch) {
			if r.commitOf(ctx, ref) == "" {
				continue
			}
			known = true
			switch _, err := r.git(ctx, "merge-base", "--is-ancestor", full, ref); {
			case err == nil:
				return point{name: branch, commit: full}, nil
			case exitCode(err) != 1: // git could not look
				return point{}, err
			}
		}
		if !known {
			return point{}, &leftError{commit: full, why: fmt.Sprintf("there is no branch %q here, so nobody can tell whether %s is of it", branch, short(full))}
		}
		return point{}, &leftError{commit: full, why: fmt.Sprintf("the commit %s is not in %s: the commits are in another order than the branches, or the branch was made anew", short(full), branch)}
	}
	if err := checkName(name); err != nil {
		return point{}, err
	}
	for _, ref := range refsFor(name) {
		if commit := r.commitOf(ctx, ref); commit != "" {
			return point{name: name, commit: commit, ref: ref}, nil
		}
	}
	if commitID.MatchString(name) {
		if commit := r.commitOf(ctx, name); commit != "" {
			return point{name: name, commit: commit}, nil
		}
	}
	return point{}, fmt.Errorf("there is no branch, tag or commit %q here", name)
}

// refsFor are the full names that a name can stand for, the first one first.
func refsFor(name string) []string {
	refs := []string{"refs/heads/" + name, "refs/remotes/" + name, "refs/remotes/" + remote + "/" + name, "refs/tags/" + name}
	switch {
	case strings.HasPrefix(name, "refs/"):
		return []string{name}
	case strings.HasPrefix(name, remote+"/"): // a branch here with such a name must not pass for it
		refs[0], refs[1] = refs[1], refs[0]
	}
	return refs
}

// commitOf needs a full name or an ID.
func (r *Repo) commitOf(ctx context.Context, ref string) string {
	out, err := r.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return ""
	}
	return out
}

func (r *Repo) findAll(ctx context.Context, names []string) ([]point, error) {
	if len(names) == 0 {
		return nil, errors.New("name at least one branch")
	}
	var out []point
	for _, name := range names {
		if name == "" { // here that is a mistake, and not the commit of the folder
			return nil, errors.New("the name of a branch is empty")
		}
		p, err := r.find(ctx, name)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// base is the branch that others go on: the one named, or the main branch. One of the remote is
// fetched first. When that fails, it is said: an old base would give a wrong answer.
func (r *Repo) base(ctx context.Context, name string) (point, error) {
	if name == "" {
		var err error
		if name, err = r.mainBranch(ctx); err != nil {
			return point{}, err
		}
	}
	p, err := r.find(ctx, name)
	if err != nil {
		return point{}, err
	}
	branch, isRemote := strings.CutPrefix(p.ref, "refs/remotes/"+remote+"/")
	if !isRemote {
		return p, nil
	}
	if err := r.fetch(ctx, "+refs/heads/"+branch+":"+p.ref); err != nil {
		return point{}, fmt.Errorf("the newest %s cannot be read: %w. To go on with what is here, name a local branch or a commit as the base", p.name, err)
	}
	p.commit = r.commitOf(ctx, p.ref)
	return p, nil
}

// mainBranch is the main branch of the remote, or else the one here.
func (r *Repo) mainBranch(ctx context.Context) (string, error) {
	for _, name := range []string{remote + "/" + r.main, r.main} {
		if p, err := r.find(ctx, name); r.main != "" && err == nil && (p.ref == "refs/remotes/"+name || p.ref == "refs/heads/"+name) {
			return name, nil
		}
	}
	if ref, err := r.git(ctx, "symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD"); err == nil && r.commitOf(ctx, ref) != "" {
		return strings.TrimPrefix(ref, "refs/remotes/"), nil
	}
	for _, name := range []string{remote + "/main", remote + "/master", "main", "master"} {
		if p, err := r.find(ctx, name); err == nil && (p.ref == "refs/remotes/"+name || p.ref == "refs/heads/"+name) {
			return name, nil
		}
	}
	return "", errors.New("this repo has no branch main or master: name the base")
}

func (r *Repo) fetch(ctx context.Context, refspec string) error {
	c, err := r.login(ctx)
	if err != nil {
		return err
	}
	_, err = r.run(ctx, c, "fetch", "--quiet", "--no-tags", "--no-prune", "--no-recurse-submodules", "--no-write-fetch-head", "--no-auto-maintenance", remote, refspec)
	return err
}

func (r *Repo) hasRemote(ctx context.Context) bool {
	return r.ok(ctx, "config", "--get-all", "remote."+remote+".url")
}

// login is how git reaches the remote: with the key of the repo, or as the user always does.
func (r *Repo) login(ctx context.Context) (call, error) {
	if r.key == "" {
		return call{}, nil
	}
	if fi, err := os.Stat(r.key); err != nil {
		return call{}, fmt.Errorf("the key for pushing cannot be read: %w", err)
	} else if !fi.Mode().IsRegular() {
		return call{}, fmt.Errorf("the key for pushing is not a file: %s", r.key)
	}
	url, err := r.pushURL(ctx)
	if err != nil {
		return call{}, err
	}
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		return call{}, fmt.Errorf("this repo has a key for pushing, but the address of %s begins with http, where no key is used. Give it the ssh address: git remote set-url %s git@HOST:OWNER/REPO.git", remote, remote)
	}
	ssh := "ssh -i '" + strings.ReplaceAll(r.key, "'", `'\''`) + "' -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes"
	return call{env: []string{"GIT_SSH_COMMAND=" + ssh}}, nil
}

// pushURL refuses more than one address: then all or nothing could not be kept.
func (r *Repo) pushURL(ctx context.Context) (string, error) {
	out, err := r.git(ctx, "remote", "get-url", "--push", "--all", remote)
	if err != nil {
		return "", err
	}
	if strings.Contains(out, "\n") {
		return "", fmt.Errorf("%s has more than one address to push to, so it could not be all or nothing", remote)
	}
	return out, nil
}

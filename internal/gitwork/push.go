package gitwork

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// remoteRefs are the commits of the remote by full name, asked for now.
func (r *Repo) remoteRefs(ctx context.Context, names ...string) (map[string]string, error) {
	c, err := r.login(ctx)
	if err != nil {
		return nil, err
	}
	url, err := r.pushURL(ctx)
	if err != nil {
		return nil, err
	}
	out, err := r.run(ctx, c, append([]string{"ls-remote", "--quiet", "--", url}, names...)...)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for line := range strings.Lines(out) {
		if commit, ref, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok {
			refs[ref] = commit
		}
	}
	return refs, nil
}

// sending is one push: what is to be where on the remote.
type sending struct {
	heads  map[string]string // commits by the full name of the branch there
	tag    string            // its full name
	commit string            // that the tag stands at
	object string            // the tag itself
}

func (s sending) names() []string {
	var out []string
	for ref := range s.heads {
		out = append(out, ref)
	}
	if s.tag != "" {
		out = append(out, s.tag, s.tag+"^{}")
	}
	return out
}

// tagAt is the commit of the tag there.
func (s sending) tagAt(there map[string]string) string {
	return cmp.Or(there[s.tag+"^{}"], there[s.tag])
}

// missing are the refspecs of what is not there yet.
func (s sending) missing(there map[string]string) []string {
	var out []string
	for ref, commit := range s.heads {
		if there[ref] != commit {
			out = append(out, commit+":"+ref)
		}
	}
	if s.tag != "" && s.tagAt(there) != s.commit {
		out = append(out, s.object+":"+s.tag)
	}
	return out
}

// mayGo refuses what would take something away there.
func (s sending) mayGo(ctx context.Context, r *Repo, there map[string]string) error {
	for ref, commit := range s.heads {
		have := there[ref]
		if have == "" || have == commit {
			continue
		}
		if r.commitOf(ctx, have) == "" || !r.contains(ctx, have, commit) {
			return fmt.Errorf("%s on %s stands at %s, which is not in what is to go there. Somebody else pushed: begin again on the newest one", strings.TrimPrefix(ref, "refs/heads/"), remote, short(have))
		}
	}
	if s.tag == "" {
		return nil
	}
	name := strings.TrimPrefix(s.tag, "refs/tags/")
	if have := s.tagAt(there); have != "" && have != s.commit {
		return fmt.Errorf("the tag %s is on %s already, at another commit: %s and not %s", name, remote, short(have), short(s.commit))
	}
	if here := r.commitOf(ctx, s.tag); here != "" && here != s.commit {
		return fmt.Errorf("the tag %s is here already, at another commit: %s and not %s", name, short(here), short(s.commit))
	}
	return nil
}

// Push sends branches and a new tag, all of them or none, at the commit that is to go out. Nothing
// goes when the folder or one of the branches stands at another one: that was not tested. from:to
// sends a branch to another name. What is there already, at the same commit, is left as it is, so
// a push that was cut off can be made again. A tag at another commit is refused, and so is a
// branch that has commits there which are not in the one that is sent.
//
// The tag gets its name here only when it is there: one that never left takes no number.
func (r *Repo) Push(ctx context.Context, branches []string, tag, message, expected string) (commit string, err error) {
	if len(branches) == 0 && tag == "" {
		return "", errors.New("name a branch or a tag to push")
	}
	if !commitID.MatchString(expected) {
		return "", errors.New("nothing is pushed: say which commit is to go out, the one that was tested")
	}
	if commit = r.commitOf(ctx, expected); commit == "" {
		return "", fmt.Errorf("nothing is pushed: the commit %s is not here", short(expected))
	}
	if head, err := r.Head(ctx); err != nil {
		return "", err
	} else if head != commit {
		return "", fmt.Errorf("nothing is pushed: %s stands at %s, and %s is to go out. Somebody put something else there", r.dir, short(head), short(commit))
	}
	if files, err := r.changed(ctx); err != nil {
		return "", err
	} else if len(files) > 0 {
		return "", fmt.Errorf("nothing is pushed from %s, because what was tested there is not what would go out. This was changed there and is in no commit: %s", r.dir, some(files))
	}
	heads := map[string]string{}
	for _, name := range branches {
		ref, at, err := r.target(ctx, name)
		if err != nil {
			return "", err
		}
		if at != commit {
			return "", fmt.Errorf("nothing is pushed: %s stands at %s, and %s is to go out", name, short(at), short(commit))
		}
		if heads[ref] != "" {
			return "", fmt.Errorf("two branches are to go to %s", ref)
		}
		heads[ref] = commit
	}
	full, object := "", ""
	if tag != "" {
		if err := checkName(tag); err != nil {
			return "", err
		}
		full = "refs/tags/" + tag
	}
	s := sending{heads: heads, tag: full, commit: commit}
	there, err := r.remoteRefs(ctx, s.names()...)
	if err != nil {
		return "", err
	}
	if err := s.mayGo(ctx, r, there); err != nil {
		return "", fmt.Errorf("nothing is pushed: %w", err)
	}
	if tag != "" && s.tagAt(there) == "" {
		if object, _ = r.git(ctx, "rev-parse", "--verify", "--quiet", full); object == "" {
			if object, err = r.makeTag(ctx, tag, commit, message); err != nil {
				return "", err
			}
		}
		s = sending{heads: heads, tag: full, commit: commit, object: object}
	}
	if specs := s.missing(there); len(specs) > 0 {
		if err := r.send(ctx, []string{"--atomic"}, specs...); err != nil {
			// The answer can be lost after all has arrived.
			now, nerr := r.remoteRefs(context.WithoutCancel(ctx), s.names()...)
			if nerr != nil || len(s.missing(now)) > 0 {
				return "", err
			}
		}
	}
	if tag == "" || r.commitOf(ctx, full) == commit {
		return commit, nil
	}
	if object != "" {
		_, err = r.git(context.WithoutCancel(ctx), "update-ref", full, object, strings.Repeat("0", len(object)))
	} else {
		err = r.fetch(ctx, full+":"+full)
	}
	if err != nil {
		return "", &NamelessTagError{err}
	}
	return commit, nil
}

// NamelessTagError means that all is pushed, and only the tag has no name here yet.
type NamelessTagError struct{ err error }

func (e *NamelessTagError) Error() string {
	return "all is pushed, but the tag has no name here yet. The same push again gives it one: " + e.err.Error()
}

func (e *NamelessTagError) Unwrap() error { return e.err }

// send is the only place that pushes.
func (r *Repo) send(ctx context.Context, options []string, specs ...string) error {
	if os.Getenv("MAB_NO_EXEC") == "1" || os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return errors.New("MAB_NO_EXEC=1 / BRIGHT_NO_EXEC=1 keeps Mabuchii from pushing")
	}
	c, err := r.login(ctx)
	if err != nil {
		return err
	}
	args := append([]string{"push", "--porcelain", "--no-follow-tags", "--no-signed"}, options...)
	_, err = r.run(ctx, c, append(append(args, remote), specs...)...)
	return err
}

// target reads "branch" or "from:to".
func (r *Repo) target(ctx context.Context, name string) (ref, commit string, err error) {
	from, to, two := strings.Cut(name, ":")
	if from == "" {
		return "", "", fmt.Errorf("%q does not say which branch", name) // git would delete one
	}
	if !two {
		if from == "HEAD" {
			if from, err = r.git(ctx, "symbolic-ref", "--short", "--quiet", "HEAD"); err != nil {
				return "", "", errors.New("this folder is on no branch: say where it goes, as in HEAD:main")
			}
		}
		to = from
	}
	to = strings.TrimPrefix(to, "refs/heads/")
	if err := checkName(to); err != nil {
		return "", "", err
	}
	if strings.HasPrefix(to, "refs/") || strings.HasPrefix(to, remote+"/") {
		return "", "", fmt.Errorf("%q is not the name of a branch on %s", to, remote)
	}
	p, err := r.find(ctx, from)
	if err == nil && !two && p.ref != "refs/heads/"+to {
		err = fmt.Errorf("there is no branch %q here", from)
	}
	return "refs/heads/" + to, p.commit, err
}

// makeTag writes the tag without giving it a name here.
func (r *Repo) makeTag(ctx context.Context, tag, commit, message string) (string, error) {
	who, err := r.git(ctx, "var", "GIT_COMMITTER_IDENT")
	if err != nil {
		return "", err
	}
	text := fmt.Sprintf("object %s\ntype commit\ntag %s\ntagger %s\n\n%s\n", commit, tag, who, cmp.Or(strings.TrimSpace(message), tag))
	return r.run(ctx, call{stdin: text}, "mktag")
}

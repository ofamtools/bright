package gitwork

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Touches are the files on a list that a branch changes. An entry of the list is a file, a folder
// or a pattern such as docs/*.json. Upper and lower case count as one, as they do on a Mac.
func (r *Repo) Touches(ctx context.Context, base, branch string, files []string) ([]string, error) {
	var list []string
	for _, f := range files {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		f = strings.ToLower(path.Clean(f))
		if _, err := path.Match(f, ""); err != nil || strings.HasPrefix(f, "/") || f == ".." || strings.HasPrefix(f, "../") {
			return nil, fmt.Errorf("%q is not a file, folder or pattern in the repo", f)
		}
		list = append(list, f)
	}
	if len(list) == 0 {
		return nil, errors.New("name the files to look for")
	}
	of, err := r.find(ctx, branch)
	if err != nil {
		return nil, err
	}
	if base == "" {
		if base, err = r.mainBranch(ctx); err != nil {
			return nil, err
		}
	}
	on, err := r.find(ctx, base)
	if err != nil {
		return nil, err
	}
	fork, err := r.git(ctx, "merge-base", on.commit, of.commit)
	if err != nil {
		return nil, fmt.Errorf("%s and %s have no commit in common: %w", on.name, of.name, err)
	}
	out, err := r.git(ctx, "diff-tree", "-r", "-z", "--name-only", "--no-renames", fork, of.commit)
	if err != nil {
		return nil, err
	}
	found := []string{}
	for _, file := range nulList(out) {
		if slices.ContainsFunc(list, func(entry string) bool { return covers(entry, strings.ToLower(file)) }) {
			found = append(found, file)
		}
	}
	return found, nil
}

// covers looks at the file and at each folder that it is in.
func covers(entry, file string) bool {
	if entry == "." {
		return true
	}
	for at := file; at != "."; at = path.Dir(at) {
		if ok, _ := path.Match(entry, at); ok || entry == at {
			return true
		}
	}
	return false
}

// NextTag is the version after the newest one, here or on the remote.
func (r *Repo) NextTag(ctx context.Context, prefix, part string) (string, error) {
	place := slices.Index([]string{"major", "minor", "patch"}, part)
	if place < 0 {
		return "", fmt.Errorf("%q is not patch, minor or major", part)
	}
	if err := checkName(prefix + "0.0.0"); err != nil {
		return "", err
	}
	out, err := r.git(ctx, "for-each-ref", "--format=%(refname)", "refs/tags")
	if err != nil {
		return "", err
	}
	if r.hasRemote(ctx) {
		there, err := r.remoteRefs(ctx, "refs/tags/"+prefix+"*")
		if err != nil {
			return "", fmt.Errorf("the tags of %s cannot be read: %w", remote, err)
		}
		for ref := range there {
			out += "\n" + ref
		}
	}
	var newest [3]int
	for ref := range strings.Lines(out) {
		if v, ok := version(strings.TrimPrefix(strings.TrimSpace(ref), "refs/tags/"), prefix); ok && slices.Compare(v[:], newest[:]) > 0 {
			newest = v
		}
	}
	newest[place]++
	for i := place + 1; i < len(newest); i++ {
		newest[i] = 0
	}
	return fmt.Sprintf("%s%d.%d.%d", prefix, newest[0], newest[1], newest[2]), nil
}

func version(tag, prefix string) (v [3]int, ok bool) {
	text, ok := strings.CutPrefix(tag, prefix)
	parts := strings.Split(text, ".")
	if !ok || len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || strconv.Itoa(n) != p || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

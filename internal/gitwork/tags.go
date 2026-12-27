package gitwork

import (
	"context"
	"regexp"
	"strings"
	"time"
)

// Tag is a tag of the repo that is a version, such as v1.2.3.
type Tag struct {
	Name   string
	Commit string
	Date   time.Time
	Title  string // the first line of its message
}

// Merge is a branch that came into main on the way to a tag.
type Merge struct {
	Branch string
	Commit string // the last one of the branch
}

var (
	versionTag = regexp.MustCompile(`^\D*\d+\.\d+\.\d+$`)
	// mergeOf reads the messages that git and Bright write. "Merge origin/main" and "Merge a and b"
	// name no branch that came in.
	mergeOf = regexp.MustCompile(`^Merge (?:branch )?'?([^\s':]+/[^\s':]+)'?(?: \([^)]*\))?(?: into \S+)?$`)
)

// VersionTags are the tags here that are versions, in no order. Nobody asks the remote.
func (r *Repo) VersionTags(ctx context.Context) ([]Tag, error) {
	out, err := r.git(ctx, "for-each-ref", "--format=%(refname:strip=2)%00%(objectname)%00%(*objectname)%00%(creatordate:iso-strict)%00%(contents:subject)", "refs/tags")
	if err != nil {
		return nil, err
	}
	var tags []Tag
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
		if len(f) != 5 || !versionTag.MatchString(f[0]) {
			continue
		}
		t := Tag{Name: f[0], Commit: f[1], Title: f[4]}
		if f[2] != "" {
			t.Commit = f[2]
		}
		t.Date, _ = time.Parse(time.RFC3339, f[3])
		tags = append(tags, t)
	}
	return tags, nil
}

// TagAt is the commit at which a tag stands here, or empty when there is no such tag.
func (r *Repo) TagAt(ctx context.Context, tag string) string {
	if checkName(tag) != nil {
		return ""
	}
	return r.commitOf(ctx, "refs/tags/"+tag)
}

// MergedFor are the branches that were merged into main for each version tag, as far as the messages
// of the merges name them. It goes back from the newest tag.
func (r *Repo) MergedFor(ctx context.Context, newest string) (map[string][]Merge, error) {
	if err := checkName(newest); err != nil {
		return nil, err
	}
	out, err := r.git(ctx, "log", "--first-parent", "--decorate=full", "--decorate-refs=refs/tags/*", "--format=%P%x00%D%x00%s", "refs/tags/"+newest)
	if err != nil {
		return nil, err
	}
	merged, at := map[string][]Merge{}, ""
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\x00", 3)
		if len(f) != 3 {
			continue
		}
		for ref := range strings.SplitSeq(f[1], ", ") {
			if name := strings.TrimPrefix(ref, "tag: refs/tags/"); versionTag.MatchString(name) {
				at = name
			}
		}
		parents, name := strings.Fields(f[0]), mergeOf.FindStringSubmatch(f[2])
		if len(parents) == 2 && name != nil && !strings.HasPrefix(name[1], remote+"/") {
			merged[at] = append(merged[at], Merge{Branch: name[1], Commit: parents[1]})
		}
	}
	return merged, nil
}

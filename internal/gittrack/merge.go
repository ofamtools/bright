package gittrack

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxPatchSearch bounds the search for a squashed branch: older commits are not compared.
const maxPatchSearch = 3000

// target is a branch that work can be merged into.
type target struct {
	name string
	head string
}

// mergeQuestion asks whether a branch is merged.
type mergeQuestion struct {
	common  string // the shared .git folder
	branch  string
	head    string
	targets []target // the default branch, local and on origin

	// What the record says from an earlier look at this same head.
	wasAhead  int
	wasMerged bool
}

// answerKey is what decides the answer to a merge question.
type answerKey struct{ common, branch, head, targets, was string }

func (q mergeQuestion) key() answerKey {
	return answerKey{common: q.common, branch: q.branch, head: q.head, targets: fmt.Sprint(q.targets), was: fmt.Sprint(q.wasAhead, q.wasMerged)}
}

// after is the same question once the record holds answer a.
func (q mergeQuestion) after(a mergeAnswer) mergeQuestion {
	q.wasMerged, q.wasAhead = a.merged, a.ahead
	return q
}

// mergeAnswer is what git says about a branch.
type mergeAnswer struct {
	base   string // where the branch left the default branch
	ahead  int    // commits that are not in the default branch
	merged bool
	into   string
	at     time.Time // zero when git does not tell
}

// ask works out the answer. The rule: the branch had commits of its own, and they are now in
// the default branch, as the same commits, as equal patches, or as one squashed patch.
func (q mergeQuestion) ask(ctx context.Context) (mergeAnswer, error) {
	g := newGitDir(q.common)
	var a mergeAnswer
	var err error
	args := []string{q.head, "--not"}
	for _, t := range q.targets {
		args = append(args, t.head)
	}
	if a.ahead, err = countCommits(ctx, g, args...); err != nil {
		return a, err
	}
	a.base, _ = g.run(ctx, "merge-base", q.head, q.targets[0].head)
	if a.ahead == 0 {
		return q.askSameCommits(ctx, g, a), nil
	}
	for _, t := range q.targets {
		base, err := g.run(ctx, "merge-base", q.head, t.head)
		if err != nil {
			continue
		}
		if found, commit := q.hasSamePatches(ctx, g, t, base); found {
			a.merged, a.into, a.at = true, t.name, commitTime(ctx, g, commit)
			return a, nil
		}
	}
	// A squash seen before still counts. An ancestry merge that was undone (it was not ahead
	// then, and is now) does not.
	a.merged = q.wasMerged && q.wasAhead > 0
	return a, ctx.Err()
}

// askSameCommits handles a head that the default branch already contains. That alone is also
// true of a fresh branch, so it needs a sign that the branch had work of its own.
func (q mergeQuestion) askSameCommits(ctx context.Context, g gitDir, a mergeAnswer) mergeAnswer {
	var into target
	for _, t := range q.targets {
		if g.ok(ctx, "merge-base", "--is-ancestor", q.head, t.head) {
			into = t
			break
		}
	}
	if into.head == "" {
		return a
	}
	merge := mergeCommit(ctx, g, q.head, into.head)
	log := readBranchLog(ctx, g, q.branch)
	mergedAt := commitTime(ctx, g, merge)
	switch {
	case q.wasMerged || q.wasAhead > 0, log.hadWork(ctx, g, into.head):
		a.merged = true
	case merge != "":
		// Not on the default branch's own line: it came in by a merge. A branch made after
		// that merge only starts there.
		a.merged = log.madeBefore(mergedAt)
	}
	if a.merged {
		a.into, a.at = into.name, mergedAt
	}
	return a
}

// mergeCommit is the commit on the default branch that brought head in, or "" when head is
// itself on that line (a fast-forward, or a branch without commits).
func mergeCommit(ctx context.Context, g gitDir, head, into string) string {
	out, err := g.run(ctx, "rev-list", "--first-parent", "--ancestry-path", "--parents", head+".."+into)
	if err != nil || out == "" {
		return ""
	}
	lines := strings.Split(out, "\n")
	f := strings.Fields(lines[len(lines)-1])
	if len(f) < 2 || f[1] == head {
		return ""
	}
	return f[0]
}

func commitTime(ctx context.Context, g gitDir, commit string) time.Time {
	if commit == "" {
		return time.Time{}
	}
	out, err := g.run(ctx, "show", "-s", "--format=%ct", commit)
	sec, perr := strconv.ParseInt(out, 10, 64)
	if err != nil || perr != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// branchLog is what a branch's reflog says about its own work.
type branchLog struct {
	created time.Time // when the branch was made, if the log goes back that far
	work    []string  // commits made on the branch, newest first
}

func readBranchLog(ctx context.Context, g gitDir, branch string) branchLog {
	var log branchLog
	if branch == "" {
		return log
	}
	out, err := g.run(ctx, "reflog", "show", "--format=%H%x09%ct%x09%gs", "refs/heads/"+branch, "--")
	if err != nil {
		return log
	}
	for _, line := range firstLines(out, 500) {
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			continue
		}
		verb, rest, _ := strings.Cut(f[2], ":")
		switch word, _, _ := strings.Cut(verb, " "); {
		case verb == "branch" && strings.Contains(rest, "Created from"):
			// %ct is the commit's time; the entry's own time needs the selector.
			log.created = entryTime(ctx, g, branch)
			return log
		case verb == "commit (merge)":
		case word == "commit", word == "cherry-pick", word == "am", word == "revert":
			log.work = append(log.work, f[0])
		case verb == "rebase (finish)":
			// "rebase (finish): refs/heads/x onto SHA": commits were replayed when it moved past SHA.
			if _, onto, ok := strings.Cut(rest, " onto "); ok && strings.TrimSpace(onto) != f[0] {
				log.work = append(log.work, f[0])
			}
		}
	}
	return log
}

// entryTime is the time of the oldest entry in a branch's reflog.
func entryTime(ctx context.Context, g gitDir, branch string) time.Time {
	out, err := g.run(ctx, "reflog", "show", "--date=unix", "--format=%gd", "refs/heads/"+branch, "--")
	if err != nil {
		return time.Time{}
	}
	last := out[strings.LastIndex(out, "\n")+1:]
	_, last, _ = strings.Cut(last, "@{")
	sec, err := strconv.ParseInt(strings.TrimSuffix(last, "}"), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// madeBefore reports whether the branch existed before t, as far as the log tells.
func (l branchLog) madeBefore(t time.Time) bool { return l.created.IsZero() || t.After(l.created) }

// hadWork reports whether a commit made on the branch is in the default branch now.
func (l branchLog) hadWork(ctx context.Context, g gitDir, into string) bool {
	return slices.ContainsFunc(l.work[:min(len(l.work), 10)], func(commit string) bool {
		return g.ok(ctx, "merge-base", "--is-ancestor", commit, into)
	})
}

// hasSamePatches reports whether t already holds the branch's changes under other commits, and
// which commit holds them when that is one squashed commit.
func (q mergeQuestion) hasSamePatches(ctx context.Context, g gitDir, t target, base string) (bool, string) {
	if t.head == base || g.ok(ctx, "diff", "--quiet", base, q.head) {
		return false, "" // nothing new on the default branch, or nothing changed on this one
	}
	if n, err := countCommits(ctx, g, "--max-count="+strconv.Itoa(maxPatchSearch+1), base+".."+t.head); err != nil || n > maxPatchSearch {
		return false, ""
	}
	// Each commit has a twin: a rebase, or commits picked one by one.
	if out, err := g.run(ctx, "cherry", t.head, q.head); err == nil && out != "" && !strings.Contains("\n"+out, "\n+") {
		return true, ""
	}
	// Squash: the checks below make objects, so they go to a scratch folder, not to the repo.
	scratch, err := os.MkdirTemp("", "mabuchii-git-")
	if err != nil {
		return false, ""
	}
	defer os.RemoveAll(scratch)
	sg := newGitDir(q.common,
		"GIT_OBJECT_DIRECTORY="+scratch, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(q.common, "objects"),
		"GIT_AUTHOR_NAME=Mabuchii", "GIT_AUTHOR_EMAIL=mabuchii@localhost", "GIT_COMMITTER_NAME=Mabuchii", "GIT_COMMITTER_EMAIL=mabuchii@localhost")
	// The whole branch as one commit: does one commit on the default branch have the same patch?
	if squash, err := sg.run(ctx, "commit-tree", q.head+"^{tree}", "-p", base, "-m", "squash"); err == nil {
		if out, err := sg.run(ctx, "rev-list", "--cherry-mark", "--right-only", "--no-merges", "--format=%m", squash+"..."+t.head); err == nil {
			if commit := markedEqual(out); commit != "" {
				return true, commit
			}
		}
	}
	// Merging the branch would change nothing.
	want, err := sg.run(ctx, "rev-parse", t.head+"^{tree}")
	got, merr := sg.run(ctx, "merge-tree", "--write-tree", t.head, q.head)
	return err == nil && merr == nil && got == want, ""
}

// markedEqual finds the commit that `rev-list --cherry-mark` marks "=".
func markedEqual(out string) string {
	commit := ""
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(line, "commit "); ok {
			commit = strings.TrimLeft(rest, "=+-<> ")
		} else if line == "=" {
			return commit
		}
	}
	return ""
}

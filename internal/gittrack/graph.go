package gittrack

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// What reading the commits of one repo may cost. A repo with more is read up to here, and the
// answers say so.
const (
	graphCommits  = 20000
	graphBranches = 2000
	graphTimeout  = 15 * time.Second
)

// readGraph asks git for the commits, branches and worktrees of a repo. It writes nothing and
// takes no lock. main is the default branch, or empty to work it out; unsaved has the worktrees
// with work that is in no commit.
func readGraph(ctx context.Context, common, main string, unsaved []string) (*domain.CommitGraph, error) {
	ctx, cancel := context.WithTimeout(ctx, graphTimeout)
	defer cancel()
	list, err := listCheckouts(ctx, common)
	if err != nil {
		return nil, err
	}
	heads, err := readRefs(ctx, common)
	if err != nil {
		return nil, err
	}
	data := domain.GraphData{Main: main}
	if main == "" || !heads.has(main) {
		data.Main = heads.defaultBranch(list[0].branch)
	}
	g := newGitDir(common)
	args := []string{"log", "--no-show-signature", "--date-order", "-n", strconv.Itoa(graphCommits + 1), "--format=%H%x1f%P%x1f%an%x1f%ct%x1f%s", "--branches", "--remotes"}
	for _, c := range list {
		if c.bare || strings.Trim(c.head, "0") == "" {
			continue // no commit yet
		}
		data.Folders = append(data.Folders, domain.GraphFolder{Path: c.path, Branch: c.branch, Head: c.head, Unsaved: slices.Contains(unsaved, c.path)})
		if c.branch == "" {
			args = append(args, c.head)
		}
	}
	out, err := g.run(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	data.Commits = parseCommits(out)
	if len(data.Commits) > graphCommits {
		data.Commits = data.Commits[len(data.Commits)-graphCommits:]
		data.LeftOut = append(data.LeftOut, fmt.Sprintf("only the newest %d commits are read", graphCommits))
	}
	out, err = g.run(ctx, "for-each-ref", "--sort=-committerdate", "--format=%(refname)%1f%(objectname)%1f%(*objectname)%1f%(committerdate:unix)%1f%(upstream:short)", "refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return nil, err
	}
	data.Branches, data.Tags = parseBranches(out)
	if n := len(data.Branches); n > graphBranches {
		keep := slices.Clone(data.Branches[:graphBranches])
		for _, b := range data.Branches[graphBranches:] { // the default branch is never left out
			if b.Name == data.Main || b.Name == "origin/"+data.Main {
				keep = append(keep, b)
			}
		}
		data.Branches = keep
		data.LeftOut = append(data.LeftOut, fmt.Sprintf("%d older branches are not read", n-len(keep)))
	}
	return domain.NewCommitGraph(data)
}

// parseCommits turns git's order around: the oldest comes first.
func parseCommits(out string) []domain.GraphCommit {
	lines := strings.Split(out, "\n")
	commits := make([]domain.GraphCommit, 0, len(lines))
	for _, line := range slices.Backward(lines) {
		f := strings.SplitN(line, "\x1f", 5)
		if len(f) < 5 {
			continue
		}
		commits = append(commits, domain.GraphCommit{
			Commit:  domain.Commit{Hash: f[0], Author: f[2], At: unixSeconds(f[3]), Subject: f[4]},
			Parents: strings.Fields(f[1]),
		})
	}
	return commits
}

func parseBranches(out string) (branches []domain.GraphBranch, tags map[string]string) {
	tags = map[string]string{}
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.SplitN(line, "\x1f", 5)
		if len(f) < 5 || strings.HasPrefix(f[0], "refs/remotes/") && strings.HasSuffix(f[0], "/HEAD") {
			continue
		}
		hash := f[1]
		if f[2] != "" { // a tag with a message is an object of its own
			hash = f[2]
		}
		if tag, ok := strings.CutPrefix(f[0], "refs/tags/"); ok {
			tags[tag] = hash
			continue
		}
		b := domain.GraphBranch{Hash: hash, At: unixSeconds(f[3]), Upstream: f[4]}
		if b.Name, b.Remote = strings.CutPrefix(f[0], "refs/remotes/"); !b.Remote {
			b.Name = strings.TrimPrefix(f[0], "refs/heads/")
		}
		branches = append(branches, b)
	}
	return branches, tags
}

func unixSeconds(text string) time.Time {
	sec, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

// graphState is all that a graph depends on, as one string. It takes two short reads.
func graphState(ctx context.Context, common, main string, unsaved []string) (string, error) {
	g := newGitDir(common)
	list, err := g.run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	heads, err := g.run(ctx, "for-each-ref", "--format=%(objectname) %(refname) %(symref) %(upstream)")
	return shortHash(strings.Join(slices.Concat([]string{list, heads, main}, unsaved), "\n")), err
}

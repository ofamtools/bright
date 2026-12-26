// Package gittrack keeps repo and worktree records in step with git. Trace hears about git
// commands, Tracker decides when to look, and Reconciler turns what git says into records.
// Nothing here deletes a record. Only Remove deletes a folder and a branch, when it is asked to,
// and after a copy of what is nowhere else.
package gittrack

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// errNotRepo means a folder is not in a git repo, or no longer there.
var errNotRepo = errors.New("not a git repository")

const gitTimeout = 20 * time.Second

// gitDir runs read-only git commands in one folder.
type gitDir struct {
	path string
	env  []string
}

func newGitDir(path string, extraEnv ...string) gitDir {
	var env []string
	for _, kv := range os.Environ() {
		// Our own reads must not be traced, and must not follow a repo named by the caller.
		if strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "GIT_CONFIG") && !strings.HasPrefix(kv, "GIT_EXEC_PATH") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	return gitDir{path: path, env: append(env, extraEnv...)}
}

func (g gitDir) folder() string { return g.path }

// global are the options before the command. No program that watches the files is asked, and no
// setting of the repo makes git trust less than all it can see of a file.
func (g gitDir) global() []string {
	return []string{"-C", g.path, "-c", "core.fsmonitor=false", "-c", "core.checkStat=default", "-c", "core.trustctime=true"}
}

func (g gitDir) run(ctx context.Context, args ...string) (string, error) {
	out, err := g.exact(ctx, args...)
	return strings.TrimSpace(out), err
}

// exact is run with every space that git wrote, for a name that can begin or end with one.
func (g gitDir) exact(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append(g.global(), args...)...)
	cmd.Env = g.env
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func (g gitDir) ok(ctx context.Context, args ...string) bool {
	_, err := g.run(ctx, args...)
	return err == nil
}

// commonDir is the .git folder that all worktrees of a repo share.
func commonDir(ctx context.Context, dir string) (string, error) {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", errNotRepo
	}
	out, err := newGitDir(dir).run(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errNotRepo
	}
	return canonical(out), nil
}

// checkout is one entry of `git worktree list`.
type checkout struct {
	path     string
	head     string
	branch   string // empty when detached
	main     bool
	bare     bool
	prunable bool
}

func listCheckouts(ctx context.Context, dir string) ([]checkout, error) {
	out, err := newGitDir(dir).run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []checkout
	for block := range strings.SplitSeq(out, "\n\n") {
		var c checkout
		for line := range strings.SplitSeq(block, "\n") {
			key, value, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				c.path = canonical(value)
			case "HEAD":
				c.head = value
			case "branch":
				c.branch = strings.TrimPrefix(value, "refs/heads/")
			case "bare":
				c.bare = true
			case "prunable":
				c.prunable = true
			}
		}
		if c.path != "" {
			c.main = len(list) == 0
			list = append(list, c)
		}
	}
	if len(list) == 0 {
		return nil, errNotRepo
	}
	return list, nil
}

// refs are the branch heads of a repo, by short name such as "main" or "origin/main".
type refs struct {
	heads      map[string]string
	originHead string // the branch origin/HEAD points to, without "origin/"
}

func readRefs(ctx context.Context, dir string) (refs, error) {
	out, err := newGitDir(dir).run(ctx, "for-each-ref", "--format=%(objectname) %(refname) %(symref)", "refs/heads", "refs/remotes/origin")
	if err != nil {
		return refs{}, err
	}
	r := refs{heads: map[string]string{}}
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if f[1] == "refs/remotes/origin/HEAD" {
			if len(f) == 3 {
				r.originHead = strings.TrimPrefix(f[2], "refs/remotes/origin/")
			}
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(f[1], "refs/heads/"), "refs/remotes/")
		if strings.HasPrefix(f[1], "refs/heads/origin/") {
			continue // a local branch that looks like a remote one
		}
		r.heads[name] = f[0]
	}
	return r, nil
}

func (r refs) head(name string) string { return r.heads[name] }

func (r refs) has(branch string) bool {
	return r.heads[branch] != "" || r.heads["origin/"+branch] != ""
}

// defaultBranch is origin/HEAD, else main, else master, else the branch of the main checkout.
func (r refs) defaultBranch(mainCheckout string) string {
	switch {
	case r.originHead != "":
		return r.originHead
	case r.has("main"):
		return "main"
	case r.has("master"):
		return "master"
	default:
		return mainCheckout
	}
}

func isDirty(ctx context.Context, path string) (bool, error) {
	out, err := newGitDir(path).run(ctx, "status", "--porcelain", "--no-renames", "--ignore-submodules")
	return out != "", err
}

func countCommits(ctx context.Context, g gitDir, args ...string) (int, error) {
	out, err := g.run(ctx, append([]string{"rev-list", "--count"}, args...)...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// canonical resolves symlinks. For a path that is gone it resolves the part that still exists,
// so /tmp/x and /private/tmp/x stay one path after x is removed.
func canonical(path string) string {
	if path == "" {
		return ""
	}
	path = filepath.Clean(path)
	rest := ""
	for cur := path; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return path
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return dir != "" && (path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/"))
}

func firstLines(text string, limit int) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() && len(out) < limit {
		out = append(out, sc.Text())
	}
	return slices.Clip(out)
}

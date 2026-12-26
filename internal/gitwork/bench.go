package gitwork

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// bench is where branches are merged in memory. What comes out depends on the commits alone: the
// attributes come from one commit, and not from the folder that somebody asks from, from
// .git/info/attributes or from the setup of the Mac.
type bench struct {
	repo  *Repo
	dir   string // thrown away at the end
	merge call   // git merge-tree, with a .git of its own
	other call   // every other command
}

// bench needs the commit that the attributes come from. keep writes what comes out into the repo;
// without it nothing is left.
func (r *Repo) bench(ctx context.Context, attributes string, keep bool) (*bench, error) {
	common, err := r.common(ctx)
	if err != nil {
		return nil, err
	}
	format, err := r.git(ctx, "rev-parse", "--show-object-format")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "bright-git-")
	if err != nil {
		return nil, err
	}
	other, objects := call{}, filepath.Join(common, "objects")
	env := []string{"GIT_OBJECT_DIRECTORY=" + objects}
	if !keep {
		if strings.ContainsAny(objects, `:"`) {
			objects = `"` + escaped(objects) + `"`
		}
		env = []string{
			"GIT_OBJECT_DIRECTORY=" + filepath.Join(dir, "objects"), "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + objects,
			"GIT_AUTHOR_NAME=bright", "GIT_AUTHOR_EMAIL=bright@localhost", "GIT_COMMITTER_NAME=bright", "GIT_COMMITTER_EMAIL=bright@localhost",
		}
		other = call{env: env}
	}
	b := &bench{
		repo: r, dir: dir, other: other,
		merge: call{env: append([]string{"GIT_DIR=" + dir, "GIT_ATTR_NOSYSTEM=1"}, env...), attributes: attributes},
	}
	// The setup of the repo counts, such as its merge programs. What git reads before that is said here.
	config := fmt.Sprintf("[core]\n\trepositoryformatversion = 1\n\tbare = true\n[extensions]\n\tobjectformat = %s\n[include]\n\tpath = \"%s\"\n",
		format, escaped(filepath.Join(common, "config")))
	shallow, serr := os.ReadFile(filepath.Join(common, "shallow"))
	if errors.Is(serr, os.ErrNotExist) {
		serr = nil
	}
	err = errors.Join(serr, os.Mkdir(filepath.Join(dir, "refs"), 0o700), os.Mkdir(filepath.Join(dir, "objects"), 0o700),
		os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/none\n"), 0o600), os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o600))
	if err == nil && len(shallow) > 0 {
		err = os.WriteFile(filepath.Join(dir, "shallow"), shallow, 0o600)
	}
	if err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

func escaped(path string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(path) }

func (b *bench) close() { _ = os.RemoveAll(b.dir) }

// knot is why two commits cannot be merged without a person. The files can be empty: git has
// clashes that are about no file, such as a folder that one side took apart. No knot is a nil one.
type knot struct {
	in  []string
	say string
}

func (k *knot) files() []string { return append([]string{}, k.in...) }
func (k *knot) why() string     { return k.say }
func (k *knot) text() string {
	if len(k.in) > 0 {
		return some(k.in)
	}
	return k.say
}

// knotOf reads it from what git says after the tree: the files, an empty one, and then its reasons.
func knotOf(parts []string) *knot {
	files, says := parts, []string{}
	if at := slices.Index(parts, ""); at >= 0 {
		files = parts[:at]
	}
	for _, part := range parts[len(files):] {
		if text := strings.TrimSpace(part); strings.HasPrefix(text, "CONFLICT") && strings.Contains(text, "): ") {
			says = append(says, text)
		}
	}
	return &knot{in: slices.Clone(files), say: cmp.Or(strings.Join(says, "\n"), "git says that they clash, and not where")}
}

// mergeTree merges two commits in memory. With a knot the tree has the marks in it.
func (b *bench) mergeTree(ctx context.Context, ours, theirs string) (tree string, k *knot, err error) {
	out, err := b.repo.run(ctx, b.merge, "merge-tree", "--write-tree", "-z", "--name-only", "--messages", ours, theirs)
	clash := exitCode(err) == 1
	if err != nil && !clash {
		return "", nil, err
	}
	parts := strings.Split(out, "\x00")
	if parts[0] == "" {
		return "", nil, errors.New("git merge-tree gave no answer")
	}
	if !clash {
		return parts[0], nil, nil
	}
	return parts[0], knotOf(parts[1:]), nil
}

func (b *bench) commit(ctx context.Context, tree, message string, parents ...string) (string, error) {
	args := []string{"commit-tree", tree}
	for _, p := range parents {
		args = append(args, "-p", p)
	}
	return b.repo.run(ctx, b.other, append(args, "-m", message)...)
}

// join puts one branch on a commit. What is in it already makes no new commit.
func (b *bench) join(ctx context.Context, on string, branch point) (commit string, k *knot, err error) {
	if _, err := b.repo.run(ctx, b.other, "merge-base", "--is-ancestor", branch.commit, on); err == nil {
		return on, nil, nil
	}
	tree, k, err := b.mergeTree(ctx, on, branch.commit)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", branch.name, err)
	}
	if k != nil {
		return "", k, nil
	}
	commit, err = b.commit(ctx, tree, "Merge "+branch.name, on, branch.commit)
	return commit, nil, err
}

// text is a file of a commit, and empty when it is not in it.
func (b *bench) text(ctx context.Context, commit, path string) string {
	text, err := b.repo.run(ctx, b.other, "cat-file", "blob", commit+":"+path)
	if err != nil {
		return ""
	}
	return text
}

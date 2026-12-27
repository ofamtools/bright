package gitwork

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
)

// fetchWait is how long a new folder waits for the remote. Then it begins with what is known here.
const fetchWait = 10 * time.Second

// Begin is where a new branch began, and why there.
type Begin struct {
	Commit string
	Main   string // the main branch of the remote, without the remote; empty when it has none here
	Says   string // one line for people
	// Doubt means that somebody should know of it: the remote did not answer, or the checkout had
	// commits of its own.
	Doubt bool
}

// NewFolder makes a folder with a new branch, which begins at the newest main branch of the remote.
// When the checkout has commits that the remote does not have, it begins at those. A remote that is
// not there or does not answer stops nothing. The branch follows no other one, so that a plain push
// or pull never goes to main.
func (r *Repo) NewFolder(ctx context.Context, path, branch string) (Begin, error) {
	if err := checkName(branch); err != nil {
		return Begin{}, err
	}
	b, err := r.begin(ctx, fetchWait)
	if err != nil {
		return Begin{}, err
	}
	_, err = r.git(ctx, "worktree", "add", "--quiet", "--no-track", "-b", branch, "--", path, b.Commit)
	return b, err
}

func (r *Repo) begin(ctx context.Context, wait time.Duration) (Begin, error) {
	head, err := r.Head(ctx)
	if err != nil {
		return Begin{}, err
	}
	here := Begin{Commit: head, Says: fmt.Sprintf("The branch began at %s, where the checkout is. No main branch of %s is known here.", short(head), remote)}
	name, err := r.mainBranch(ctx)
	if err != nil {
		return here, nil
	}
	main, err := r.find(ctx, name)
	if err != nil {
		return here, nil
	}
	branch, isRemote := strings.CutPrefix(main.ref, "refs/remotes/"+remote+"/")
	if !isRemote {
		return here, nil
	}
	quick := r.at(r.dir)
	quick.limit = wait
	problem := quick.fetch(ctx, "+refs/heads/"+branch+":"+main.ref)
	newest := cmp.Or(r.commitOf(ctx, main.ref), main.commit)

	b := Begin{Commit: newest, Main: branch, Doubt: problem != nil}
	if !r.contains(ctx, head, newest) {
		b.Commit, b.Doubt = head, true
		b.Says = fmt.Sprintf("The branch began at %s, where the checkout is, because that has commits that %s does not have.", short(head), name)
		if behind, err := r.git(ctx, "rev-list", "--count", newest, "--not", head); err == nil && behind != "0" {
			b.Says += fmt.Sprintf(" It lacks %s of %s.", behind, name)
		}
	} else if problem == nil {
		b.Says = fmt.Sprintf("The branch began at %s, the newest %s.", short(newest), name)
	} else {
		b.Says = fmt.Sprintf("The branch began at %s, which is %s as it was last seen here.", short(newest), name)
	}
	if problem != nil {
		why, _, _ := strings.Cut(problem.Error(), "\n")
		b.Says += fmt.Sprintf(" The newest could not be fetched: %s", why)
	}
	return b, nil
}

package checkouts

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
)

// Both pages read their lines in the background. A record that enter went to is kept as
// wanted until its line is there, and Facts names it meanwhile.

// seek puts the cursor on the wanted worktree. It leaves a view that does not list it, and
// shows the removed worktrees when it is one of them. It answers the worktree when the lines
// are read and it is not among them.
func (p *Trees) seek(s page.Snapshot) (lost domain.Ref) {
	find := func() bool {
		rows := p.rows(s)
		i := slices.IndexFunc(rows, func(t domain.WorkTree) bool { return t.ID == p.want })
		if i >= 0 {
			p.cursor.Select(i, len(rows))
			p.want = ""
		}
		return i >= 0
	}
	if p.want == "" || find() {
		return lost
	}
	if !slices.ContainsFunc(p.src.trees(), func(t domain.WorkTree) bool { return t.ID == p.want }) {
		if p.src.extra() != nil {
			lost, p.want = domain.Ref{Kind: "worktree", ID: p.want}, ""
		}
		return lost
	}
	view, all := p.view, p.all
	p.view = 0
	if find() {
		return lost
	}
	p.all = true
	if !find() {
		p.view, p.all = view, all
	}
	return lost
}

// afterRead opens a record as itself when enter went to it and the read did not bring it.
func afterRead(lost domain.Ref) []page.Effect {
	if lost.ID == "" {
		return nil
	}
	return []page.Effect{page.Open{Ref: lost, NoHistory: true}}
}

// seek puts the cursor on the wanted repo or worktree, and opens the repo that folds it away.
// It answers the record when the lines are read and it is not among them.
func (p *Repos) seek(s page.Snapshot) (lost domain.Ref) {
	if p.want.ID == "" {
		return lost
	}
	for _, repo := range p.src.all() {
		if repo.ID == p.want.ID || slices.ContainsFunc(repo.Trees, func(t domain.WorkTree) bool { return t.ID == p.want.ID }) {
			if p.want.Kind == "worktree" {
				delete(p.folded, repo.ID)
			}
			all := p.all
			for _, p.all = range []bool{all, true} {
				rows := p.rows(s)
				if i := slices.IndexFunc(rows, func(l line) bool { return refOf(l) == p.want }); i >= 0 {
					p.cursor.Select(i, len(rows))
					p.want = domain.Ref{}
					return lost
				}
			}
			p.all = all
		}
	}
	if p.src.extra() != nil {
		lost, p.want = p.want, domain.Ref{}
	}
	return lost
}

// wanted adds the record that is still looked for to the facts of a page.
func wanted(extra map[string]string, ref domain.Ref) map[string]string {
	if ref.ID == "" {
		return extra
	}
	out := map[string]string{ref.Kind: ref.ID}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

package checkouts

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
)

func (p *Trees) seek(s page.Snapshot) (lost domain.Ref) {
	find := func() bool {
		p.host.Refresh(s)
		if p.host.Focus(p.want) {
			p.want = ""
			return true
		}
		return false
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
		p.host.Refresh(s)
	}
	return lost
}

func afterRead(lost domain.Ref) []page.Effect {
	if lost.ID == "" {
		return nil
	}
	return []page.Effect{page.Open{Ref: lost, NoHistory: true}}
}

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
				p.host.Refresh(s)
				if p.host.Focus(p.want.String()) {
					p.want = domain.Ref{}
					return lost
				}
			}
			p.all = all
			p.host.Refresh(s)
		}
	}
	if p.src.extra() != nil {
		lost, p.want = p.want, domain.Ref{}
	}
	return lost
}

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

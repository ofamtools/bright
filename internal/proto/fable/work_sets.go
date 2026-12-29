package fable

import "ofam.dev/mabuchii/internal/proto"

// WorkSets are the Work pages: designs of new pages for Bright itself, one set per
// tab of the section. Each Blurb names the owner design the page comes from.
func WorkSets() []proto.Set {
	sec := proto.Sections()[0]
	set := func(tab int, title, thesis string, build ...func() proto.Component) proto.Set {
		return proto.Set{ModelID: sec.ID, ModelLabel: sec.Label, SkillID: sec.Tabs[tab].ID, SkillLabel: sec.Tabs[tab].Label, Title: title, Thesis: thesis, New: build}
	}
	page := func(kind proto.Kind, title, blurb string, first func(w *world) view) func() proto.Component {
		return func() proto.Component {
			w := newWorld()
			return mk(kind, title, blurb, newPages(w, first(w)))
		}
	}
	return []proto.Set{
		set(0, "Worktrees", "What every worktree is for, and whether its work is done and merged: two marks, never one.",
			page(proto.KindList, "1 · Worktrees", "From the Git Topology Studio mockup of the noun showcase, in the Tasks lanes look: one line per worktree, done and merged apart; enter opens the drawer.",
				func(w *world) view { return newTreeList(w) }),
			page(proto.KindRecord, "2 · Worktree page", "From the show-pages council's ledger outline and the showcase's Workspace Card: what it is for on top, done and merged as two toggles, every link a row you can follow.",
				func(w *world) view { return newTreeShow(w, treeOf(w, "proto/work-pages")) })),
		set(1, "Repos", "Each repo with its worktrees under it, its open lanes and tasks, its releases and its project.",
			page(proto.KindList, "3 · Repos", "From the Git Topology Studio mockup (repo, branch, worktree on one screen): an outline of repos; enter opens a repo's or a worktree's page.",
				func(w *world) view { return newRepoList(w) }),
			page(proto.KindRecord, "3 · Repo page", "From the showcase's repo row of the 57-noun matrix (worktrees, branches, active panes) drawn as the council's ledger outline.",
				func(w *world) view { return newRepoShow(w, repoOf(w, "gemini-neon")) })),
		set(2, "Bindings", "The keys that work on a record, by where they come from, and how one key is resolved.",
			page(proto.KindRecord, "4 · Bindings panel", "From the ochazuke animation, chapter One stack walk (focus outward, exact row first) and its pending chords: press t, then any key, and watch it resolve.",
				func(w *world) view { return newBindings(w, treeOf(w, "feat/store-worktree-nouns")) })),
		set(3, "Code review", "Everything a release adds or changes gets an entry: where to go, which keys, what should happen, and a sandbox to try it in.",
			page(proto.KindPage, "5 · Code review", "From the owner's code review brief and the handoffs design (every merge makes an entry; broken makes a task): open an entry and press its steps in the sandbox.",
				func(w *world) view { return newReview(w) })),
		set(4, "Features", "Tags with parents, and what carries each of them.",
			page(proto.KindList, "6 · Features", "From the unified work queue council's Domain > Feature > Task tree and the tag-with-a-parent proposal: counts include everything under a tag.",
				func(w *world) view { return newFeatures(w) })),
		set(5, "History", "One row per action, with who did it and the note written on it.",
			page(proto.KindList, "7 · History", "From the handoffs design, Action history (one item per action, with a note and a restore): destructive rows stand out and say where the kept copy is.",
				func(w *world) view { return newHistory(w) })),
		set(6, "Artifacts", "One filter for every list: what by, then which values, checked means shown.",
			page(proto.KindList, "8 · Artifacts and the filter", "From the handoffs design, Second example: one filter for every list. Press f, pick Kind, switch Code files off; History and Worktrees use the same picker.",
				func(w *world) view { return newArtifactList(w) })),
	}
}

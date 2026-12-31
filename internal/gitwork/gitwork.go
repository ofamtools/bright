// Package gitwork adapts github.com/ofamtools/o-gitkit/worktree with Mabuchii's
// on-disk layout, gittrack crash-safe remover, and NO_EXEC push guard.
package gitwork

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/ofamtools/o-gitkit/worktree"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
)

const TryLimit = worktree.TryLimit

type (
	Repo             = worktree.Repo
	Gate             = worktree.Gate
	Claim            = worktree.Claim
	Begin            = worktree.Begin
	Clash            = worktree.Clash
	MergedSet        = worktree.MergedSet
	Leaving          = worktree.Leaving
	Tag              = worktree.Tag
	Merge            = worktree.Merge
	Try              = worktree.Try
	Broken           = worktree.Broken
	Place            = worktree.Place
	NamelessTagError = worktree.NamelessTagError
)

// ClaimFor describes the run that owns a merge folder.
func ClaimFor(run string, goesOn func(context.Context, string) (bool, error)) Claim {
	return worktree.ClaimFor(run, goesOn)
}

// In opens dir with Mabuchii's layout, gittrack crash-safe remover, and NO_EXEC push guard.
func In(dir, pushKey string) *Repo {
	r := worktree.In(dir, pushKey)
	r.UseLayout(worktree.Layout{
		ToolName:         "Mabuchii",
		CommitLock:       "mabuchii-commit.lock",
		MergeNote:        "mabuchii-merge-set.json",
		MergeStateDir:    "mabuchii-merge-set",
		WorktreesDir:     ".mabuchii-worktrees",
		AsideSuffix:      gittrack.AsideSuffix,
		KeptRefs:         gittrack.KeptRefs,
		StripEnvPrefixes: []string{"MABUCHII_", "MAB_", "BRIGHT_"},
	})
	r.BeforePush(func(context.Context) error {
		if domain.Env("NO_EXEC") == "1" {
			return errors.New("MABUCHII_NO_EXEC=1 / MAB_NO_EXEC=1 keeps Mabuchii from pushing")
		}
		return nil
	})
	r.UseRemover(gittrackRemover{})
	return r
}

type gittrackRemover struct{}

func (gittrackRemover) Remove(ctx context.Context, req worktree.Removal) (worktree.Kept, error) {
	kept, err := gittrack.Remove(ctx, gittrack.Removal{
		Worktree:  req.Worktree,
		Base:      req.Base,
		Name:      req.Name,
		Force:     req.Force,
		IgnoredTo: req.IgnoredTo,
		Save: func(u gittrack.Unfinished) error {
			if req.Save == nil {
				return nil
			}
			raw, err := json.Marshal(u)
			if err != nil {
				return err
			}
			return req.Save(raw, worktree.Kept{Ref: u.Kept.Ref, Refs: u.Kept.Refs, Notes: u.Kept.Notes})
		},
	})
	return worktree.Kept{Ref: kept.Ref, Refs: kept.Refs, Notes: kept.Notes}, err
}

func (gittrackRemover) Resume(ctx context.Context, state json.RawMessage) (worktree.ResumeResult, error) {
	var u gittrack.Unfinished
	if err := json.Unmarshal(state, &u); err != nil {
		return worktree.ResumeResult{Invalid: true}, nil
	}
	if err := u.Check(ctx); err != nil {
		return worktree.ResumeResult{Invalid: true}, nil
	}
	back, copied, err := gittrack.Resume(ctx, u)
	return worktree.ResumeResult{
		Back:    back,
		InPlace: u.InPlace(),
		Where:   u.Where(),
		Kept:    worktree.Kept{Ref: copied.Ref, Refs: copied.Refs, Notes: copied.Notes},
	}, err
}

func (gittrackRemover) RestoreAside(ctx context.Context, home, aside, admin, repoDir string) error {
	u := gittrack.Unfinished{Home: home, Aside: aside, Admin: admin, Repo: repoDir}
	back, _, err := gittrack.Resume(ctx, u)
	if err != nil {
		return err
	}
	if !back {
		return errors.New("could not restore worktree from aside folder")
	}
	return nil
}

func (gittrackRemover) InPlace(state json.RawMessage) bool {
	var u gittrack.Unfinished
	return json.Unmarshal(state, &u) == nil && u.InPlace()
}

func (gittrackRemover) IsOwnLock(reason string) bool {
	return gittrack.IsOwnLock(reason)
}

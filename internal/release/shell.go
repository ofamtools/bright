package release

import (
	"context"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

// shellRelease follows the queue's data flow. A shipping step takes a prepared
// tag, commit and merged branches together. Step names and script paths can change.
func shellRelease(steps []pipeline.StepSpec) (prep, ship string) {
	taken := false
	for i, s := range steps {
		if s.Action == "queue.take" {
			taken = true
			continue
		}
		if !taken || s.Kind != "shell" {
			continue
		}
		for _, p := range steps[:i] {
			if p.Kind != "shell" || p.ID == "" {
				continue
			}
			uses := func(field string) bool { return strings.Contains(s.Command, "{{"+p.ID+"."+field+"}}") }
			if uses("tag") && uses("commit") && uses("merged") {
				return p.ID, s.ID
			}
		}
	}
	return "", ""
}

// StepPassed receives the full output before the engine shortens it for the run log.
func (b *Book) StepPassed(ctx context.Context, runID string, steps []pipeline.StepSpec, index int, output string) {
	step := steps[index]
	if step.Kind != "shell" {
		return
	}
	prep, ship := shellRelease(steps)
	if ship == "" {
		return
	}
	var result struct {
		Tag, Commit, Program, Version, Base string
		Merged                              []string
	}
	if !pipeline.DecodeOutput(output, &result) {
		return
	}
	switch step.ID {
	case prep:
		if result.Tag != "" && len(result.Merged) > 0 {
			b.Merged(ctx, runID, result.Base, nil)
			b.Numbered(ctx, runID, result.Tag)
		}
	case ship:
		if result.Tag == "" || result.Commit == "" || result.Program == "" {
			return
		}
		b.note(ctx, runID, "what went out", func(ctx context.Context) error {
			rel, ok, err := b.at(ctx, runID)
			if err != nil || !ok || rel.StringProp("state") == domain.ReleaseOut {
				return err
			}
			run, err := b.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
			if err != nil {
				return err
			}
			d, _, _ := b.whatDid(ctx, run)
			if err := b.isOut(ctx, rel, result.Tag, result.Commit, "", time.Now()); err != nil {
				return err
			}
			// A successful push also counts when the command's queue.done failed.
			return b.settleParts(ctx, rel, func(p domain.Record) (string, string) {
				if d.went(p.StringProp("branch")) {
					return domain.PartWentOut, ""
				}
				return "", ""
			})
		})
	default:
		if result.Version == "" || !slices.ContainsFunc(steps[:index], func(s pipeline.StepSpec) bool { return s.ID == ship }) {
			return
		}
		run, err := b.store.Get(ctx, domain.Ref{Kind: "run", ID: runID})
		if err != nil {
			return
		}
		d, _, _ := b.whatDid(ctx, run)
		if d.tag() == result.Version && d.pushed.Program != "" {
			b.Installed(ctx, runID, d.pushed.Program)
		}
	}
}

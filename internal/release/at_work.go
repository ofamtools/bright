package release

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

// AmongRuns are those of the runs that make a release.
func (b *Book) AmongRuns(ctx context.Context, runIDs []string) (making []domain.Record) {
	for _, id := range runIDs {
		run, err := b.store.Get(ctx, domain.Ref{Kind: "run", ID: id})
		if err == nil && makesReleases(pipeline.StepsOfRun(ctx, b.store, run)) {
			making = append(making, run)
		}
	}
	return making
}

// Others are the names of those of the runs that are not of a pipeline.
func (b *Book) Others(ctx context.Context, runIDs []string, pipelineID string) string {
	var titles []string
	for _, id := range runIDs {
		run, err := b.store.Get(ctx, domain.Ref{Kind: "run", ID: id})
		if err == nil && run.StringProp("pipelineId") != pipelineID {
			titles = append(titles, run.Title())
		}
	}
	return strings.Join(titles, " and ")
}

// Pipelines are the IDs of all pipelines that make releases.
func (b *Book) Pipelines(ctx context.Context) (ids []string, err error) {
	pipes, err := b.store.List(ctx, domain.Query{Kind: "pipeline", IncludeArchived: true})
	for _, p := range pipes {
		if makesReleases(pipeline.StepsOfRun(ctx, b.store, domain.Record{Kind: "run", Props: map[string]any{"pipelineId": p.ID}})) {
			ids = append(ids, p.ID)
		}
	}
	return ids, err
}

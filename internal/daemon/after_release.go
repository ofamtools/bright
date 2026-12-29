package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"bright/internal/buildinfo"
	"bright/internal/domain"
	"bright/internal/pipeline"
	"bright/internal/store"
)

// An update that comes while a release runs does not cut it off. It is a run of the pipeline that
// updates Bright, so it is seen on the Pipelines page, is there once, and outlives every window.

const followsAfterRelease = "Bright's background program follows after the release that is running"

// releaseAtWork names the runs that make a release now, and gives their pipelines.
func (s *Server) releaseAtWork(ctx context.Context) (names string, pipelines []string) {
	var titles []string
	for _, run := range s.dispatcher.Releases().AmongRuns(ctx, s.pipeline.AtWork()) {
		titles, pipelines = append(titles, run.Title()), append(pipelines, run.StringProp("pipelineId"))
	}
	return strings.Join(titles, " and "), pipelines
}

func (s *Server) updatePipeline(ctx context.Context) string {
	ref := domain.Ref{Kind: "setting", ID: domain.UpdatePipelineSetting}
	if rec, err := s.store.Get(ctx, ref); err == nil {
		return rec.StringProp("value")
	}
	b, _ := store.Default(ref) // the data are not moved on yet
	return domain.FormatValue(b.Value)
}

// followsLater says that the update waits for a release, or nothing.
func (s *Server) followsLater(ctx context.Context) string {
	if len(s.pipeline.WaitsOnlyFor(s.updatePipeline(ctx))) == 0 {
		return ""
	}
	if release, _ := s.releaseAtWork(ctx); release == "" {
		return ""
	}
	return followsAfterRelease
}

// waitForRelease has the update begin when the release is done. It says so, or nothing when the update
// can be done now.
func (s *Server) waitForRelease(ctx context.Context) string {
	release, running := s.releaseAtWork(ctx)
	if release == "" || !s.store.SettingOn(ctx, domain.WaitForReleaseSetting) {
		return ""
	}
	var after []string
	var err error
	if !s.store.SettingOn(ctx, "daemon.upgrade_waits_for_all_pipelines") {
		var all []string
		if all, err = s.dispatcher.Releases().Pipelines(ctx); err == nil {
			after = slices.Compact(slices.Sorted(slices.Values(append(all, running...))))
		}
	}
	if err == nil {
		_, err = s.pipeline.Start(ctx, pipeline.RunRequest{PipelineID: s.updatePipeline(ctx), NoWait: true, After: after})
	}
	if err != nil {
		return fmt.Sprintf("Bright's background program stays on %s while %s runs. Update it after that, because it cannot follow by itself: %v", buildinfo.Current().Version, release, err)
	}
	return followsAfterRelease
}

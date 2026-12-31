package daemon

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// An update that comes while a release runs does not cut it off. It is a run of the pipeline that
// updates Mabuchii, so it is seen on the Pipelines page, is there once, and outlives every window.

const (
	followsAfterRelease = "Mabuchii's background program follows after the release that is running"
	followsAfterAll     = "Mabuchii's background program follows after all pipelines that are running"

	waitForAllSetting = "daemon.upgrade_waits_for_all_pipelines"
)

// releaseAtWork names the runs that make a release now, and gives their pipelines.
func (s *Server) releaseAtWork(ctx context.Context) (names string, pipelines []string) {
	var titles []string
	for _, run := range s.dispatcher.Releases().AmongRuns(ctx, s.pipeline.AtWork()) {
		titles, pipelines = append(titles, run.Title()), append(pipelines, run.StringProp("pipelineId"))
	}
	return strings.Join(titles, " and "), pipelines
}

func (s *Server) updatePipeline(ctx context.Context) string {
	return domain.FormatValue(s.setting(ctx, domain.UpdatePipelineSetting))
}

// waitsForAll reports whether an update waits for every pipeline. Store.SettingOn is no help here: it
// takes a switch that was never saved for on, and this one is off.
func (s *Server) waitsForAll(ctx context.Context) bool {
	return domain.Truthy(s.setting(ctx, waitForAllSetting))
}

func (s *Server) setting(ctx context.Context, id string) any {
	ref := domain.Ref{Kind: "setting", ID: id}
	if rec, err := s.store.Get(ctx, ref); err == nil {
		value, _ := rec.Prop("value")
		return value
	}
	b, _ := store.Default(ref) // the data are not moved on yet
	return b.Value
}

// followsLater says that the update waits for a release, or for all pipelines, or nothing.
func (s *Server) followsLater(ctx context.Context) string {
	after, waits := s.pipeline.WaitsFor(s.updatePipeline(ctx))
	if waits && s.waitsForAll(ctx) {
		return followsAfterAll
	}
	if len(after) == 0 {
		return ""
	}
	if release, _ := s.releaseAtWork(ctx); release == "" {
		return ""
	}
	return followsAfterRelease
}

// waitForRelease has the update begin when the release, or all that runs, is done. It says so, or
// nothing when the update can be done now.
func (s *Server) waitForRelease(ctx context.Context) string {
	release, running := s.releaseAtWork(ctx)
	if release == "" && s.waitsForAll(ctx) {
		release = s.dispatcher.Releases().Others(ctx, s.pipeline.AtWork(), s.updatePipeline(ctx))
	}
	if release == "" || !s.store.SettingOn(ctx, domain.WaitForReleaseSetting) {
		return ""
	}
	all, err := s.dispatcher.Releases().Pipelines(ctx)
	follows, after := followsAfterRelease, slices.Compact(slices.Sorted(slices.Values(append(all, running...))))
	if s.waitsForAll(ctx) {
		follows, after = followsAfterAll, nil
	}
	if err == nil {
		_, err = s.pipeline.Start(ctx, pipeline.RunRequest{PipelineID: s.updatePipeline(ctx), NoWait: true, After: after})
	}
	if err != nil {
		return fmt.Sprintf("Mabuchii's background program stays on %s while %s runs. Update it after that, because it cannot follow by itself: %v", buildinfo.Current().Version, release, err)
	}
	return follows
}

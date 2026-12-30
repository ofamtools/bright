package app

import (
	"slices"
	"time"
)

type frameStage int

const (
	stageFollowRun frameStage = iota
	stageRefreshCache
	stageSyncDots
	stageFacts
	stageDrawTopBar
	stageDrawPage
	stageDrawInspector
	stageDrawSideTabs
	stageRenderTermViewports
	stageDrawBottomBar
	stageFlush
	stageFrameWithoutFlush
	frameStageCount
)

// frameTiming belongs to one measurement run on the render goroutine.
// The normal renderer passes nil. Only a measured frame reads the clock at
// stage boundaries or retains samples. Sorting happens after the run.
type frameTiming struct {
	last    time.Time
	current [frameStageCount]time.Duration
	samples [frameStageCount][]time.Duration
}

// start excludes unlabelled work from the next named stage.
func (t *frameTiming) start() {
	if t != nil {
		t.last = time.Now()
	}
}

func (t *frameTiming) mark(stage frameStage) {
	if t != nil {
		t.record(stage)
	}
}

func (t *frameTiming) record(stage frameStage) {
	now := time.Now()
	t.current[stage] += now.Sub(t.last)
	t.last = now
}

func (t *frameTiming) finish(elapsed time.Duration) {
	if t != nil {
		t.save(elapsed)
	}
}

func (t *frameTiming) save(elapsed time.Duration) {
	t.current[stageFrameWithoutFlush] = elapsed - t.current[stageFlush]
	for i, d := range t.current {
		t.samples[i] = append(t.samples[i], d)
	}
	clear(t.current[:])
}

// report uses nearest ranks. Stages skipped in a frame cost zero in that
// frame, so each distribution describes the same population.
func (t *frameTiming) report(emit func(string, time.Duration, time.Duration, time.Duration)) {
	names := [frameStageCount]string{
		stageFollowRun: "followRun", stageRefreshCache: "refreshCache",
		stageSyncDots: "syncDots", stageFacts: "facts",
		stageDrawTopBar: "drawTopBar", stageDrawPage: "drawPage",
		stageDrawInspector: "drawInspector", stageDrawSideTabs: "drawSideTabs",
		stageRenderTermViewports: "renderTermViewports", stageDrawBottomBar: "drawBottomBar",
		stageFlush: "flush", stageFrameWithoutFlush: "frameWithoutFlush",
	}
	for i, values := range t.samples {
		reportFrameTimes(names[i], values, emit)
	}
}

func reportFrameTimes(name string, values []time.Duration, emit func(string, time.Duration, time.Duration, time.Duration)) {
	if n := len(values); n > 0 {
		slices.Sort(values)
		emit(name, values[(n-1)/2], values[n-1-n/100], values[n-1])
	}
}

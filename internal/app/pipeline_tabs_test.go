package app

import (
	"strings"
	"testing"

	"bright/internal/domain"
)

func TestTheListOfPagesCountsTheRunsThatNeedYou(t *testing.T) {
	u := newHub(t, 132, 40)
	count := func() int {
		u.a.refreshCacheIfNeeded()
		for _, row := range u.a.pageRows() {
			if row.ID == string(pagePipelines) {
				return row.Waiting
			}
		}
		return -1
	}
	was := count()
	u.add("run", "run-broken", map[string]any{"title": "Broken", "pipelineId": "pipe-tdd-7step", "taskId": "full", "status": "failed"})
	if n := count(); n != was+1 {
		t.Errorf("after a run failed: %d, want %d", n, was+1)
	}
	u.set("run", "run-broken", "status", "passed")
	if n := count(); n != was {
		t.Errorf("after it passed: %d, want %d", n, was)
	}
}

func TestPipelineTabs(t *testing.T) {
	u := newHub(t, 132, 40)
	row := func() string { return strings.Split(u.screen(), "\n")[1] }
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "pipelines"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []pageID{pageHelpers, pageLanes, pagePipelines} {
		if got := row(); !strings.Contains(got, "Pipelines   Helpers   Lanes") {
			t.Fatalf("the tabs: %q", got)
		}
		u.press(")")
		if !u.a.ui.onPage(want) {
			t.Fatalf("on %s, want %s", u.a.ui.page, want)
		}
		if top := strings.Split(u.screen(), "\n")[0]; !strings.Contains(top, "Pipelines") {
			t.Errorf("the top line on %s: %q", want, top)
		}
	}
	u.set("setting", domain.HelpersPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if got := row(); strings.Contains(got, "Helpers") || !strings.Contains(got, "Lanes") {
		t.Errorf("without Helpers: %q", got)
	}
	u.set("setting", domain.PipelinesPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if got := u.screen(); strings.Contains(got, "( ) tab") || strings.Contains(got, "need you ·") {
		t.Errorf("the page as it was:\n%s", got)
	}
	if u.a.shownPage(pageLanes) != pagePipelines {
		t.Error("the lanes are on Pipelines again")
	}
}

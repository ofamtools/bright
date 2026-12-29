package app

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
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

func TestABranchThatNeedsYouCountsBeforeAnythingRan(t *testing.T) {
	u := newHub(t, 132, 40)
	for rec := range u.a.lib.cachedRecords("run") {
		t.Fatalf("there is a run already: %s", rec.ID)
	}
	u.add("queue", "q-count", map[string]any{"title": "Out", "repoId": "repo-count"})
	u.add("release", "rel-count", map[string]any{"title": "v1.0.0", "version": "v1.0.0", "state": "out", "repoId": "repo-count"})
	u.add("queue_entry", "entry-count", map[string]any{"title": "Needs a word", "queueId": "q-count", "state": "waits_for_you"})
	u.a.refreshCacheIfNeeded()
	if n := u.a.runsThatNeedYou(); n != 1 {
		t.Errorf("%d need you, want 1", n)
	}
	u.set("setting", domain.PipelinesGroupSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if n := u.a.runsThatNeedYou(); n != 0 {
		t.Errorf("without grouping %d need you, want 0", n)
	}
}

func TestPipelineTabs(t *testing.T) {
	u := newHub(t, 132, 40)
	row := func() string { return strings.Split(u.screen(), "\n")[1] }
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "pipelines"}); err != nil {
		t.Fatal(err)
	}
	// By default (ui.lanes_own_page=true), Lanes is its own standalone page, not a tab of Pipelines.
	for _, want := range []pageID{pageHelpers, pageReleases, pagePipelines} {
		if got := row(); !strings.Contains(got, "Pipelines   Helpers   Releases") || strings.Contains(got, "Lanes") {
			t.Fatalf("the tabs with lanes own page: %q", got)
		}
		u.press(")")
		if !u.a.ui.onPage(want) {
			t.Fatalf("on %s, want %s", u.a.ui.page, want)
		}
		if top := strings.Split(u.screen(), "\n")[0]; !strings.Contains(top, "Pipelines") {
			t.Errorf("the top line on %s: %q", want, top)
		}
	}
	// Standalone Lanes page has no Pipelines tab row and stays independent.
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "lanes"}); err != nil {
		t.Fatal(err)
	}
	if !u.a.ui.onPage(pageLanes) {
		t.Fatalf("expected standalone pageLanes, got %s", u.a.ui.page)
	}
	if got := row(); strings.Contains(got, "Helpers   Releases") {
		t.Fatalf("standalone Lanes should not draw Pipelines tabs: %q", got)
	}
	// Opt-out (ui.lanes_own_page=false) brings Lanes back as a tab of Pipelines.
	u.set("setting", domain.LanesOwnPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "pipelines"}); err != nil {
		t.Fatal(err)
	}
	if got := row(); !strings.Contains(got, "Pipelines   Helpers   Lanes   Releases") {
		t.Fatalf("the tabs with lanes opt-out: %q", got)
	}
	u.set("setting", domain.HelpersPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if got := row(); strings.Contains(got, "Helpers") || !strings.Contains(got, "Lanes") {
		t.Errorf("without Helpers: %q", got)
	}
	u.press("g", "Z")
	if !u.a.ui.onPage(pageReleases) {
		t.Errorf("g Z opens %s", u.a.ui.page)
	}
	u.set("setting", domain.ReleasesPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.press("g", "6")
	if got := row(); strings.Contains(got, "Releases") || !strings.Contains(got, "Pipelines") {
		t.Errorf("without Releases: %q", got)
	}
	u.set("setting", domain.PipelinesPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	if got := u.screen(); strings.Contains(got, "( ) tab") || strings.Contains(got, "need you ·") {
		t.Errorf("the page as it was:\n%s", got)
	}
	if u.a.ui.shownPage(pageLanes) != pagePipelines {
		t.Error("the lanes are on Pipelines again when both settings are off")
	}
	if slices.ContainsFunc(u.a.lib.pagePinItems(), func(it picker.Item) bool { return it.ID == "lanes" }) {
		t.Error("the page pins still have Lanes when both settings are off")
	}
}

func TestTheOrderOfThePipelineTabs(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("run", "run-link", map[string]any{"title": "Linked", "pipelineId": "pipe-tdd-7step", "taskId": "full", "status": "failed"})
	on := func(what string, want pageID) {
		t.Helper()
		if !u.a.ui.onPage(want) {
			t.Errorf("%s: on %s, want %s", what, u.a.ui.page, want)
		}
	}
	click := func(tab pageID) {
		t.Helper()
		u.screen()
		for x := range 132 {
			if z, ok := u.a.screen.HitAt(x, 1); ok && z.Sub == tabOfPage && z.ID == string(tab) {
				clickHitCenter(u.a, z)
				on("a click on the tab", tab)
				return
			}
		}
		t.Errorf("no tab %s to click", tab)
	}
	u.press("g", "6")
	on("g 6", pagePipelines)
	u.press("g", "1")
	u.a.openSideTab(string(pagePipelines))
	on("the row in the list of pages", pagePipelines)
	click(pageHelpers)
	click(pagePipelines)
	click(pageHelpers)
	run, _ := u.a.lib.storedRecord(domain.Ref{Kind: "run", ID: "run-link"})
	u.a.openHome(run)
	on("a link to a run", pagePipelines)

	u.set("setting", domain.LanesOwnPageSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	for value, want := range map[string]string{
		"pipelines, helpers, lanes":        "pipelines helpers lanes releases",
		"Helpers, nothing, helpers, lanes": "helpers lanes pipelines releases",
		"pipelines":                        "pipelines helpers lanes releases",
	} {
		u.set("setting", domain.PipelinesTabsSetting, "value", value)
		u.a.refreshCacheIfNeeded()
		var got []string
		for _, tab := range u.a.ui.shownPipelineTabs() {
			got = append(got, string(tab.id))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("order %q: %v, want %s", value, got, want)
		}
		u.press("g", "1", "g", "6")
		on("g 6 with "+value, pageID(got[0]))
	}
}

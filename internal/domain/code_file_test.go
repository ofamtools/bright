package domain

import "testing"

func TestCodeFileClassification(t *testing.T) {
	codePaths := []string{
		"internal/domain/autotag.go",
		"scroll.go",
		"src/App.tsx",
		"scripts/release/build.sh",
		"Makefile",
		"Dockerfile",
		"go.mod",
		"styles/app.scss",
		"train.py",
		"main.rs",
	}
	for _, p := range codePaths {
		if !IsCodeFilePath(p) {
			t.Errorf("IsCodeFilePath(%q) = false, want true", p)
		}
		if CodeLanguage(p, "") == "" {
			t.Errorf("CodeLanguage(%q) = empty", p)
		}
	}

	docPaths := []string{
		"docs/purpose.md",
		"docs/designs/handoffs-design.html",
		"report.pdf",
		"manifest.json",
		"config.yaml",
		"notes.txt",
		"diagram.png",
		"data.csv",
		"/Users/me/README",
	}
	for _, p := range docPaths {
		if IsCodeFilePath(p) {
			t.Errorf("IsCodeFilePath(%q) = true, want false", p)
		}
	}

	// Authored document with a prose body stays a document even if its title/path looks code-like.
	authored := Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "main.go", "path": "main.go", "body": "# Design notes"}}
	if ShouldFileAsCodeFile(authored) {
		t.Errorf("document with body should not be classified as code_file")
	}

	capturedCode := Record{Kind: "document", ID: "d2", Props: map[string]any{"title": "scroll.go", "path": "internal/app/scroll.go", "format": "go"}}
	if !ShouldFileAsCodeFile(capturedCode) {
		t.Errorf("captured .go document should be classified as code_file")
	}
}

func TestStandardMainPagesByPanePosition2AndOptOut(t *testing.T) {
	allOn := func(string) bool { return true }
	std := StandardMainPages(allOn)
	if len(std) != 9 || std[0].ID != "focus" || std[0].Key != "1" || std[1].ID != "by_pane" || std[1].Title != "Panes" || std[1].Key != "2" || std[2].ID != "feed" || std[2].Key != "3" || std[3].ID != "agents" || std[3].Key != "4" || std[4].ID != "tasks" || std[4].Key != "5" {
		t.Fatalf("StandardMainPages(allOn) = %+v", std)
	}
	if std[8].ID != "questions" || std[8].Key != "9" {
		t.Fatalf("expected Decisions=9, got %+v", std)
	}

	// ListedPages should not duplicate by_pane in pinned even when pinned.
	main, pinned := ListedPages([]string{"by_pane", "files"}, allOn)
	if main[1].ID != "by_pane" || main[1].Title != "Panes" || main[1].Key != "2" || main[3].ID != "agents" || main[3].Key != "4" {
		t.Fatalf("ListedPages main = %+v, want Panes #2 and Agents #4", main[:5])
	}
	for _, p := range pinned {
		if p.ID == "by_pane" {
			t.Fatalf("by_pane duplicated in pinned: %+v", pinned)
		}
	}

	// With ui.by_pane_standard_page=false while ui.always_show_agents_in_nav and ui.panes_replaces_agents are on,
	// Panes sits right before Agents so both remain visible.
	pos3Both := func(id string) bool { return id != ByPaneStandardPageSetting }
	mainPos3Both, _ := ListedPages([]string{"by_pane"}, pos3Both)
	if mainPos3Both[1].ID != "feed" || mainPos3Both[1].Key != "2" || mainPos3Both[2].ID != "by_pane" || mainPos3Both[2].Title != "Panes" || mainPos3Both[2].Key != "3" || mainPos3Both[3].ID != "agents" || mainPos3Both[3].Key != "4" {
		t.Fatalf("pos3Both main = %+v, want feed #2, Panes #3, Agents #4", mainPos3Both[:5])
	}

	// Opt-out ui.always_show_agents_in_nav=false restores hiding Agents when ui.panes_replaces_agents is on.
	hideAgents := func(id string) bool { return id != AlwaysShowAgentsInNavSetting }
	stdHidden := StandardMainPages(hideAgents)
	if len(stdHidden) != 8 || stdHidden[1].ID != "by_pane" || stdHidden[1].Key != "2" || stdHidden[2].ID != "feed" || stdHidden[2].Key != "3" || stdHidden[3].ID != "tasks" || stdHidden[3].Key != "4" || stdHidden[7].ID != "questions" || stdHidden[7].Key != "8" {
		t.Fatalf("StandardMainPages(hideAgents) = %+v", stdHidden)
	}
	for _, p := range stdHidden {
		if p.ID == "agents" {
			t.Fatalf("agents should be hidden when ui.always_show_agents_in_nav is false: %+v", stdHidden)
		}
	}

	// Opt-out ui.by_pane_standard_page + ui.always_show_agents_in_nav while ui.panes_replaces_agents is on places Panes in Agents' slot (#3).
	pos3 := func(id string) bool { return id != ByPaneStandardPageSetting && id != AlwaysShowAgentsInNavSetting }
	mainPos3, _ := ListedPages([]string{"by_pane"}, pos3)
	if mainPos3[1].ID != "feed" || mainPos3[1].Key != "2" || mainPos3[2].ID != "by_pane" || mainPos3[2].Title != "Panes" || mainPos3[2].Key != "3" || mainPos3[3].ID != "tasks" || mainPos3[3].Key != "4" {
		t.Fatalf("pos3 main = %+v, want feed #2, Panes #3, tasks #4", mainPos3[:4])
	}

	// Full opt-out (ByPaneStandardPageSetting and PanesReplacesAgentsSetting off) restores classic Agents at #3 and keeps by_pane pinnable.
	optOut := func(id string) bool { return id != ByPaneStandardPageSetting && id != PanesReplacesAgentsSetting }
	mainOpt, pinnedOpt := ListedPages([]string{"by_pane"}, optOut)
	if mainOpt[1].ID != "feed" || mainOpt[1].Key != "2" || mainOpt[2].ID != "agents" || mainOpt[2].Key != "3" {
		t.Fatalf("opt-out main = %+v, want feed #2 and agents #3", mainOpt[:4])
	}
	if len(pinnedOpt) != 1 || pinnedOpt[0].ID != "by_pane" {
		t.Fatalf("opt-out pinned = %+v, want [by_pane]", pinnedOpt)
	}
}

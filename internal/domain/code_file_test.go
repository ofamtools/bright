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
	if len(std) < 10 || std[0].ID != "focus" || std[0].Key != "1" || std[1].ID != "by_pane" || std[1].Key != "2" || std[2].ID != "feed" || std[2].Key != "3" {
		t.Fatalf("StandardMainPages(allOn) = %+v", std)
	}
	if std[8].ID != "questions" || std[8].Key != "9" || std[9].ID != "prototypes" || std[9].Key != "" {
		t.Fatalf("expected Decisions=9 and Prototypes unnumbered, got %+v %+v", std[8], std[9])
	}

	// ListedPages should not duplicate by_pane in pinned even when pinned.
	main, pinned := ListedPages([]string{"by_pane", "files"}, allOn)
	if main[1].ID != "by_pane" || main[1].Key != "2" {
		t.Fatalf("ListedPages main[1] = %+v, want by_pane key 2", main[1])
	}
	for _, p := range pinned {
		if p.ID == "by_pane" {
			t.Fatalf("by_pane duplicated in pinned: %+v", pinned)
		}
	}

	// Opt-out ui.by_pane_standard_page restores classic order and keeps by_pane pinnable.
	optOut := func(id string) bool { return id != ByPaneStandardPageSetting }
	mainOpt, pinnedOpt := ListedPages([]string{"by_pane"}, optOut)
	if mainOpt[1].ID != "feed" || mainOpt[1].Key != "2" {
		t.Fatalf("opt-out main[1] = %+v, want feed key 2", mainOpt[1])
	}
	if len(pinnedOpt) != 1 || pinnedOpt[0].ID != "by_pane" {
		t.Fatalf("opt-out pinned = %+v, want [by_pane]", pinnedOpt)
	}
}

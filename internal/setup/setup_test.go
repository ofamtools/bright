package setup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/store"
)

func TestSyncStatusAndPurgeAreIdempotentAndSkipSymlinks(t *testing.T) {
	home := t.TempDir()
	stateDir := filepath.Join(home, ".local", "share", "bright")

	// Create detected tool dirs: .claude (with regular CLAUDE.md), .codex (with symlink AGENTS.md), .gemini (with regular GEMINI.md).
	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex")
	geminiDir := filepath.Join(home, ".gemini")
	for _, d := range []string{claudeDir, codexDir, geminiDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	claudeMD := filepath.Join(claudeDir, "CLAUDE.md")
	geminiMD := filepath.Join(geminiDir, "GEMINI.md")
	symlinkTarget := filepath.Join(home, "external-AGENTS.md")
	codexLink := filepath.Join(codexDir, "AGENTS.md")
	_ = os.WriteFile(claudeMD, []byte("# User Claude Rules\n"), 0o644)
	_ = os.WriteFile(geminiMD, []byte("# User Gemini Rules\n"), 0o644)
	_ = os.WriteFile(symlinkTarget, []byte("# Tracked Hub Rules\n"), 0o644)
	if err := os.Symlink(symlinkTarget, codexLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	opts := Options{HomeDir: home, StateDir: stateDir, BrightBin: "/usr/local/bin/bright"}

	// 1. Sync installs SKILL.md into all 4 skill dirs + inserts marker into regular instruction files, skipping symlink.
	rep1, err := Sync(opts)
	if err != nil {
		t.Fatalf("sync 1: %v", err)
	}
	if !rep1.Synced || !rep1.Changed {
		t.Fatalf("expected synced=true changed=true, got %+v", rep1)
	}
	if len(rep1.SkillFiles) != 4 {
		t.Fatalf("expected 4 skill files (.agents/.claude/.codex/.gemini), got %v", rep1.SkillFiles)
	}
	if len(rep1.InstructionFiles) != 2 {
		t.Fatalf("expected 2 regular instruction files updated, got %v", rep1.InstructionFiles)
	}
	if len(rep1.SkippedSymlinks) != 1 || rep1.SkippedSymlinks[0] != codexLink {
		t.Fatalf("expected symlink skipped, got %v", rep1.SkippedSymlinks)
	}
	// Verify symlink target was NOT mutated.
	if raw, _ := os.ReadFile(symlinkTarget); string(raw) != "# Tracked Hub Rules\n" {
		t.Fatalf("symlink target was mutated: %q", string(raw))
	}
	// Verify user content preserved alongside bright marker.
	if raw, _ := os.ReadFile(claudeMD); !strings.Contains(string(raw), "# User Claude Rules") || !strings.Contains(string(raw), markerBegin) {
		t.Fatalf("unexpected CLAUDE.md: %q", string(raw))
	}

	// 2. Second Sync is idempotent (changed=false).
	rep2, err := Sync(opts)
	if err != nil {
		t.Fatalf("sync 2: %v", err)
	}
	if rep2.Changed {
		t.Fatalf("expected second sync to be no-op, got changed=true")
	}

	// 3. Status confirms synced.
	stRep := Status(opts)
	if !stRep.Synced || len(stRep.SkillFiles) != 4 {
		t.Fatalf("expected status synced=true with 4 skills, got %+v", stRep)
	}

	// 4. Purge cleanly removes skills & marker blocks while preserving user rules.
	pRep, err := Purge(opts)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if !pRep.Changed || pRep.Synced {
		t.Fatalf("expected purge changed=true synced=false, got %+v", pRep)
	}
	if raw, _ := os.ReadFile(claudeMD); strings.Contains(string(raw), markerBegin) || !strings.Contains(string(raw), "# User Claude Rules") {
		t.Fatalf("purge should remove only bright block, got %q", string(raw))
	}
}

func TestFormatPrimeIncludesTaskTreeAndLinkedPages(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	tk, _ := st.Create(ctx, "task", "tk-prime-1", map[string]any{"title": "Ship Custom Pages", "status": "in_progress"})
	_, _ = st.Create(ctx, "page", "arch-overview", map[string]any{
		"title":    "Architecture Overview",
		"pageKind": "blocks",
		"taskId":   tk.ID,
	})

	out := FormatPrime(ctx, st, "pane-123", tk.ID)
	for _, want := range []string{"pane-123", "Ship Custom Pages", "Architecture Overview", "bright page create", "bright skill"} {
		if !strings.Contains(out, want) {
			t.Fatalf("prime output missing %q:\n%s", want, out)
		}
	}
}

func TestSkillAndPrimeInformAgentOfCurrentProjectAndContext(t *testing.T) {
	for _, want := range []string{"$BRIGHT_PROJECT_ID", "bright project context", "project.context", "important context"} {
		if !strings.Contains(SkillMarkdown, want) {
			t.Errorf("SkillMarkdown missing %q", want)
		}
	}
	for _, want := range []string{"BRIGHT_PROJECT_ID", "bright project context", "project.context"} {
		if !strings.Contains(PrimePointerBlock, want) {
			t.Errorf("PrimePointerBlock missing %q", want)
		}
	}

	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	proj, _ := st.Create(ctx, "project", "proj-core", map[string]any{
		"title":       "Bright Core",
		"icon":        "◈",
		"cwd":         "/tmp/bright-core",
		"description": "Zero-lag TUI agent orchestrator",
	})
	parentTask, _ := st.Create(ctx, "task", "tk-parent", map[string]any{"title": "Epic", "projectId": proj.ID})
	childTask, _ := st.Create(ctx, "task", "tk-child", map[string]any{"title": "Subtask", "parentId": parentTask.ID})
	ctxItem, _ := st.Create(ctx, "context", "ctx-1", map[string]any{
		"title":     "Encapsulation Rules",
		"body":      "Zero exported fields on stateful structs.",
		"projectId": proj.ID,
	})
	_, _ = st.Relate(ctx, parentTask.Ref(), "in_project", proj.Ref(), nil)
	_, _ = st.Relate(ctx, ctxItem.Ref(), "in_project", proj.Ref(), nil)

	// Resolves project through parent task chain even when BRIGHT_PROJECT_ID is unset!
	out := FormatPrimeFor(ctx, st, "pane-77", childTask.ID, "")
	for _, want := range []string{
		"proj-core",
		"Bright Core",
		"/tmp/bright-core",
		"bright project context --id proj-core",
		"project.context",
		"Encapsulation Rules",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("FormatPrimeFor missing %q:\n%s", want, out)
		}
	}
}

func TestSkillAndPrimeIncludeOwnerQALoggingGuidance(t *testing.T) {
	for _, want := range []string{
		"bright decision ask",
		"--recommended",
		"exact words",
		"My Questions",
		"questionKind",
		"my_question",
		"for_me",
		"bright question ask",
		"bright record create --kind question",
		"question.ask",
		"never counts as waiting",
	} {
		if !strings.Contains(SkillMarkdown, want) {
			t.Errorf("SkillMarkdown missing %q", want)
		}
	}
	for _, want := range []string{"My Questions", "my_question", "bright question ask", "bright record create --kind question"} {
		if !strings.Contains(PrimePointerBlock, want) {
			t.Errorf("PrimePointerBlock missing %q", want)
		}
	}

	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	out := FormatPrime(ctx, st, "pane-qa", "")
	for _, want := range []string{
		"bright decision ask",
		"my_question",
		"My Questions",
		"bright question ask",
		"bright record create --kind question",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("FormatPrime missing %q:\n%s", want, out)
		}
	}
}

func TestSkillAndPrimeIncludeLaneTrackingGuidance(t *testing.T) {
	for _, want := range []string{
		"$BRIGHT_LANE_ID",
		"Make Sure You Fill Out",
		"lane.orchestratorPaneId",
		"lane.paneId",
		"pane.laneId",
		"soft warnings",
		"agent.lane_soft_warnings",
	} {
		if !strings.Contains(SkillMarkdown, want) {
			t.Errorf("SkillMarkdown missing %q", want)
		}
	}
	for _, want := range []string{"lane.orchestratorPaneId", "lane.paneId", "pane.laneId"} {
		if !strings.Contains(PrimePointerBlock, want) {
			t.Errorf("PrimePointerBlock missing %q", want)
		}
	}

	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	_ = store.SeedDefaults(ctx, st)

	_, _ = st.Create(ctx, "lane", "lane-prime-root", map[string]any{"title": "Root", "orchestratorPaneId": "pane-orch"})
	_, _ = st.Create(ctx, "lane", "lane-prime-sub", map[string]any{
		"title":              "Sub Slice",
		"laneStatus":         "running",
		"parentId":           "lane-prime-root",
		"orchestratorPaneId": "pane-orch",
	})
	_, _ = st.Create(ctx, "pane", "pane-worker-1", map[string]any{"title": "Worker", "laneId": "lane-prime-sub"})

	t.Setenv("BRIGHT_LANE_ID", "")
	out := FormatPrime(ctx, st, "pane-worker-1", "")
	for _, want := range []string{
		"lane-prime-sub",
		"Sub Slice",
		"orchestrator=pane-orch",
		"parent=lane-prime-root",
		"orchestratorPaneId",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("FormatPrime missing %q:\n%s", want, out)
		}
	}
}

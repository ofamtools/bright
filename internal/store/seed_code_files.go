package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bright/internal/domain"
)

func codeFileNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        domain.CodeFileKind,
		LabelProp:   "title",
		Plural:      "Code Files",
		Icon:        "⌗",
		Color:       "sky",
		Description: "Source code and build files referenced by agents, panes, or tasks, kept separate from documents and artifacts.",
		Columns:     []string{"title", "language", "path", "location", "taskId", "paneId"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "path", Type: domain.PropPath},
			{Name: "language", Type: domain.PropString},
			{Name: "format", Type: domain.PropString},
			{Name: "location", Type: domain.PropString},
			{Name: "status", Type: domain.PropEnum, Options: []string{"captured", "draft", "final"}, Default: "captured"},
			{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
			{Name: "paneId", Type: domain.PropRef, TargetKind: "pane"},
			{Name: "runId", Type: domain.PropRef, TargetKind: "run"},
			{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
			{Name: "repoId", Type: domain.PropRef, TargetKind: "repo"},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			{Name: "starred", Type: domain.PropBool, Default: false},
			{Name: "pinned", Type: domain.PropBool, Default: false},
			{Name: "fromUserPrompt", Type: domain.PropBool, Default: false},
			{Name: "captureSource", Type: domain.PropString},
			{Name: "tags", Type: domain.PropTags},
		},
	}
}

func codeFileSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.CodeFileSeparateNounSetting: {
			"title":       "Separate Code Files Noun",
			"value":       true,
			"valueType":   "bool",
			"category":    "signals",
			"description": "Classify captured source code and build files under the code_file noun instead of document. Off: capture code files as documents.",
		},
		domain.CodeFileInArtifactsSetting: {
			"title":       "Show Code Files in Artifact/Document Lists",
			"value":       false,
			"valueType":   "bool",
			"category":    "display",
			"description": "Include code_file records (and unmigrated code-file documents) in Artifact/Document lists on Tasks, By pane, Feed, and project context. Off: keep code files separate from artifacts and documents (browse them under Code Files in Data).",
		},
	}
}

// seedCodeFileDefaults ensures the code_file noun exists and migrates legacy captured
// code-file document records into code_file when signals.separate_code_files is enabled.
func seedCodeFileDefaults(ctx context.Context, s *Store) error {
	n := codeFileNoun()
	if err := ensure(ctx, s, "noun", n.Kind, map[string]any{
		"title":       n.Plural,
		"labelProp":   n.EffectiveLabelProp(),
		"plural":      n.Plural,
		"icon":        n.Icon,
		"color":       n.Color,
		"description": n.Description,
		"columns":     n.Columns,
		"properties":  n.Properties,
	}); err != nil {
		return err
	}
	if setRec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: domain.CodeFileSeparateNounSetting}); err == nil {
		if val, ok := setRec.Prop("value"); ok && val != nil && !domain.Truthy(val) {
			return nil
		}
	}
	return fileCodeFiles(ctx, s)
}

// fileCodeFiles moves legacy captured code-file records from document to code_file.
// IDs, timestamps, stars, pins, tags, and relations stay intact. Idempotent.
func fileCodeFiles(ctx context.Context, s *Store) error {
	docs, err := s.List(ctx, domain.Query{Kind: "document", IncludeArchived: true})
	if err != nil {
		return err
	}
	var failed error
	for _, doc := range docs {
		if !domain.ShouldFileAsCodeFile(doc) {
			continue
		}
		patch := map[string]any{
			"kind":      domain.CodeFileKind,
			"updatedAt": doc.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
		if doc.StringProp("language") == "" {
			if lang := domain.CodeLanguage(doc.StringProp("path"), doc.StringProp("format")); lang != "" {
				patch["language"] = lang
			}
		}
		if _, err := s.Patch(ctx, doc.Ref(), patch); err != nil && !errors.Is(err, ErrAlreadyExists) {
			failed = errors.Join(failed, fmt.Errorf("move %s to %s: %w", doc.Ref(), domain.CodeFileKind, err))
		}
	}
	return failed
}

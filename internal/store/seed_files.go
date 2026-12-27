package store

import (
	"context"

	"bright/internal/domain"
)

// FilesTrackMarksSetting controls whether marking files/dirs on the Files page
// persists tracked `file` and `dir` records in Bright's store.
const FilesTrackMarksSetting = "files.track_marks"

// fileNoun defines the first-class `file` noun for tracked and inspected files.
func fileNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "file",
		LabelProp:   "title",
		Plural:      "Files",
		Icon:        "▤",
		Color:       "cyan",
		Description: "Tracked filesystem files with full path, dirname, basename, extension, size, marks, and links to projects, tasks, and directories.",
		MinorMode:   "minor.file",
		Columns:     []string{"title", "dirname", "ext", "size", "marked", "projectId"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "path", Type: domain.PropFile},
			{Name: "dirname", Type: domain.PropDir},
			{Name: "basename", Type: domain.PropString},
			{Name: "ext", Type: domain.PropString},
			{Name: "size", Type: domain.PropString},
			{Name: "sizeBytes", Type: domain.PropInt},
			{Name: "modifiedAt", Type: domain.PropString},
			{Name: "mode", Type: domain.PropString},
			{Name: "marked", Type: domain.PropBool, Default: false},
			{Name: "description", Type: domain.PropText},
			{Name: "content", Type: domain.PropText, Description: "The beginning of the file, read from the disk when its page is shown"},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			{Name: "dirId", Type: domain.PropRef, TargetKind: "dir"},
		},
	}
}

func fileSettings() map[string]map[string]any {
	return map[string]map[string]any{
		FilesTrackMarksSetting: {
			"title":       "Track Marked Files & Directories",
			"value":       false,
			"valueType":   "bool",
			"category":    "files",
			"description": "Save files and directories you mark on the Files page as persisted file/dir records in Bright. Off (default): browsed and marked files stay in-memory only until you take a real action (star, pin, tag, edit, relate, add to project, or track).",
		},
	}
}

func seedFileDefaults(ctx context.Context, s *Store) error {
	// Ensure minor.file and minor.dir modes exist on both fresh and upgraded DBs.
	for id, props := range map[string]map[string]any{
		"minor.file": {
			"title":       "File Minor Mode",
			"kind":        "minor",
			"targetKind":  "file",
			"enabled":     true,
			"description": "File actions: open in Bright, open in OS, reveal in OS, copy full path / dirname / basename, mark & track.",
		},
		"minor.dir": {
			"title":       "Directory Minor Mode",
			"kind":        "minor",
			"targetKind":  "dir",
			"enabled":     true,
			"description": "Directory actions: open in Bright, open in Files, open in OS, reveal in OS, copy full path / dirname / basename, mark & track.",
		},
	} {
		if err := ensure(ctx, s, "mode", id, props); err != nil {
			return err
		}
	}

	// Non-destructively enrich existing `noun:dir` with path parts & filesystem metadata.
	if rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "dir"}); err == nil {
		rawProps, ok := rec.Props["properties"].([]any)
		if ok {
			schema := rec.NounSchema()
			have := len(rawProps)
			extras := []map[string]any{
				{"name": "dirname", "type": string(domain.PropDir)},
				{"name": "basename", "type": string(domain.PropString)},
				{"name": "modifiedAt", "type": string(domain.PropString)},
				{"name": "mode", "type": string(domain.PropString)},
				{"name": "marked", "type": string(domain.PropBool), "default": false},
			}
			for _, sp := range extras {
				if _, exists := schema.PropertySpec(sp["name"].(string)); !exists {
					rawProps = append(rawProps, sp)
				}
			}
			if len(rawProps) > have {
				if _, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": rawProps}); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

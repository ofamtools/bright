package store

import (
	"context"

	"bright/internal/domain"
)

// ActionsShowRelatedSetting controls whether `;` contextual actions include
// actions from related parent records under the RELATED section after THIS NOUN.
const ActionsShowRelatedSetting = "ui.actions_show_related"

// imageNoun defines the first-class `image` noun composed with `file`.
func imageNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "image",
		LabelProp:   "title",
		Plural:      "Images",
		Icon:        "🖼",
		Color:       "magenta",
		Description: "Image files and screenshots with dimensions, format, MIME type, clipboard copy, and Markdown embed helpers.",
		MinorMode:   "minor.image",
		Also:        []string{"file"},
		Columns:     []string{"title", "format", "width", "height", "mimeType", "sizeBytes", "path"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "path", Type: domain.PropFile},
			{Name: "mimeType", Type: domain.PropString},
			{Name: "format", Type: domain.PropString},
			{Name: "width", Type: domain.PropInt},
			{Name: "height", Type: domain.PropInt},
			{Name: "sizeBytes", Type: domain.PropInt},
			{Name: "sha256", Type: domain.PropString},
			{Name: "description", Type: domain.PropText},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
			{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
		},
	}
}

// clipboardNoun defines the first-class `clipboard` noun for clipboard captures and content actions.
func clipboardNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "clipboard",
		LabelProp:   "title",
		Plural:      "Clipboard",
		Icon:        "📋",
		Color:       "amber",
		Description: "Clipboard payloads and captures supporting content copy, capture, and attachment workflows.",
		MinorMode:   "minor.clipboard",
		Columns:     []string{"title", "source", "mimeType", "sizeBytes", "path"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "source", Type: domain.PropString},
			{Name: "mimeType", Type: domain.PropString},
			{Name: "content", Type: domain.PropText},
			{Name: "path", Type: domain.PropFile},
			{Name: "sizeBytes", Type: domain.PropInt},
			{Name: "sha256", Type: domain.PropString},
		},
	}
}

func compositionNouns() []domain.NounSchema {
	return []domain.NounSchema{imageNoun(), clipboardNoun()}
}

func compositionSettings() map[string]map[string]any {
	return map[string]map[string]any{
		ActionsShowRelatedSetting: {
			"title":       "Contextual Actions Include Related Records",
			"value":       true,
			"valueType":   "bool",
			"category":    "layout",
			"description": "Include actions for related parent records (under RELATED) after THIS NOUN in the ; contextual actions list. Turn it off to show only this noun, this page, and global.",
		},
	}
}

// seedNounComposition non-destructively wires composable noun metadata (`also`),
// ensures `minor.image` and `minor.clipboard` modes exist, and relaxes legacy
// `focusedKind==file` guards on built-in `minor.file` bindings so composed nouns
// (such as `attachment` and `image`) inherit all `minor.file` bindings.
func seedNounComposition(ctx context.Context, s *Store) error {
	for id, props := range map[string]map[string]any{
		"minor.image": {
			"title":       "Image Mode",
			"kind":        "minor",
			"targetKind":  "image",
			"enabled":     true,
			"priority":    64,
			"description": "Image actions: copy image to clipboard, inspect dimensions/format, and copy Markdown image embed.",
		},
		"minor.clipboard": {
			"title":       "Clipboard Mode",
			"kind":        "minor",
			"targetKind":  "clipboard",
			"enabled":     true,
			"priority":    62,
			"description": "Clipboard actions: copy record content to clipboard and capture current clipboard.",
		},
	} {
		if err := ensure(ctx, s, "mode", id, props); err != nil {
			return err
		}
	}

	// Ensure `noun:noun` exposes `also` as a first-class inspectable property.
	if rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "noun"}); err == nil {
		if rawProps, ok := rec.Props["properties"].([]any); ok {
			sc := rec.NounSchema()
			if _, has := sc.PropertySpec("also"); !has {
				rawProps = append(rawProps, map[string]any{
					"name":        "also",
					"type":        string(domain.PropJSON),
					"listOf":      "noun",
					"description": "Other nouns this noun composes actions, modes, and capabilities from (e.g. [\"file\", \"image\", \"clipboard\"]).",
				})
				if _, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": rawProps}); lockedOut(err) != nil {
					return err
				}
			}
		}
	}

	// Non-destructively attach default compositions on existing databases when `also` is unset.
	// An empty list is a choice of the owner: that noun composes nothing.
	for kind, also := range map[string][]string{
		"attachment": {"file", "image", "clipboard"},
		"image":      {"file"},
	} {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
			if rec.Props["also"] == nil {
				if _, err := s.SetProperty(ctx, rec.Ref(), "also", also); lockedOut(err) != nil {
					return err
				}
			}
		}
	}

	// Non-destructively relax legacy `focusedKind==file` guards on built-in `minor.file` bindings
	// so composed nouns (`attachment`, `image`, etc.) inherit `minor.file` keybindings cleanly.
	for _, id := range []string{
		"spec.file.open_bright",
		"spec.file.open_os",
		"spec.file.reveal",
		"spec.file.copy_path",
		"spec.file.copy_dirname",
		"spec.file.copy_basename",
		"spec.file.edit",
	} {
		if bRec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: id}); err == nil {
			if bRec.BoolProp("builtin") && bRec.StringProp("when") == "focusedKind==file" {
				if _, err := s.SetProperty(ctx, bRec.Ref(), "when", ""); lockedOut(err) != nil {
					return err
				}
			}
		}
	}
	return nil
}

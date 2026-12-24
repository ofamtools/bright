package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"bright/internal/domain"
)

// prepareCreateLocked fills automatic project colors (when omitted) under Store.mu
// and marshals the final props JSON so TUI, CLI, and MCP creates share one path.
func (s *Store) prepareCreateLocked(ctx context.Context, db *sql.DB, kind string, cleanProps map[string]any) ([]byte, error) {
	if kind == "project" && !hasExplicitColor(cleanProps) {
		used := projectColorCountsLocked(ctx, db)
		cleanProps["color"] = domain.PickProjectColor(used)
	}
	raw, err := json.Marshal(cleanProps)
	if err != nil {
		return nil, fmt.Errorf("marshal props: %w", err)
	}
	return raw, nil
}

func hasExplicitColor(props map[string]any) bool {
	v, ok := props["color"]
	if !ok || v == nil {
		return false
	}
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func projectColorCountsLocked(ctx context.Context, db *sql.DB) map[string]int {
	counts := map[string]int{}
	rows, err := db.QueryContext(ctx, `SELECT props_json FROM records WHERE kind = 'project'`)
	if err != nil {
		return counts
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var props map[string]any
		if err := json.Unmarshal([]byte(raw), &props); err != nil {
			continue
		}
		if domain.Truthy(props["archived"]) {
			continue
		}
		if c, ok := props["color"].(string); ok {
			if norm := strings.ToLower(strings.TrimSpace(c)); norm != "" {
				counts[norm]++
			}
		}
	}
	return counts
}

// seedProjectColorDefaults registers ui.project_colors, updates noun:project color options,
// and exposes noProject on noun:theme and default themes without touching existing projects.
func seedProjectColorDefaults(ctx context.Context, s *Store) error {
	if err := ensure(ctx, s, "setting", "ui.project_colors", map[string]any{
		"title":       "Project Colors on Panes & Tasks",
		"value":       true,
		"valueType":   "bool",
		"category":    "appearance",
		"description": "Color Agents pane borders and headers (and task indicators) by their resolved project, or warning orange when unassigned.",
	}); err != nil {
		return err
	}

	if nRec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "project"}); err == nil {
		if rawProps, ok := nRec.Props["properties"].([]any); ok {
			wantOpts := domain.ProjectColorOptions()
			changed := false
			for _, item := range rawProps {
				m, ok := item.(map[string]any)
				if !ok || m["name"] != "color" {
					continue
				}
				if m["default"] == "cyan" {
					delete(m, "default")
					changed = true
				}
				existing := domain.Strings(m["options"])
				if len(existing) < len(wantOpts) {
					m["options"] = wantOpts
					changed = true
				}
			}
			if changed {
				_, _ = s.Patch(ctx, nRec.Ref(), map[string]any{"properties": rawProps})
			}
		}
	}

	if tRec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "theme"}); err == nil {
		if _, has := tRec.NounSchema().PropertySpec("noProject"); !has {
			if rawProps, ok := tRec.Props["properties"].([]any); ok {
				rawProps = append(rawProps, map[string]any{"name": "noProject", "type": string(domain.PropColor)})
				_, _ = s.Patch(ctx, tRec.Ref(), map[string]any{"properties": rawProps})
			}
		}
	}

	for _, id := range []string{"obsidian", "midnight", "emerald"} {
		if th, err := s.Get(ctx, domain.Ref{Kind: "theme", ID: id}); err == nil {
			if strings.TrimSpace(th.StringProp("noProject")) == "" {
				_, _ = s.SetProperty(ctx, th.Ref(), "noProject", "#FF5C1A")
			}
		}
	}
	return nil
}

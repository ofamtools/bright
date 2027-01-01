package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// ModeMark is the canonical content mark of a mode record's properties.
// It normalizes JSON-decoded numeric and default values so round-tripping through SQLite
// produces the exact same 16-char hex digest.
func ModeMark(props map[string]any) string {
	content := map[string]any{
		"enabled": modeEnabledProp(props["enabled"]),
	}
	for _, k := range []string{"title", "targetKind", "when", "description"} {
		if v, _ := props[k].(string); v != "" {
			content[k] = v
		}
	}
	if p := modeIntProp(props["priority"]); p != 0 {
		content["priority"] = p
	}
	raw, _ := json.Marshal(content)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func modeEnabledProp(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return x
	case string:
		return !strings.EqualFold(strings.TrimSpace(x), "false")
	default:
		return true
	}
}

func modeIntProp(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case int32:
		return int(x)
	case float64:
		return int(x)
	case float32:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	default:
		return 0
	}
}

func isExplicitlyDisabled(props map[string]any) bool {
	return !modeEnabledProp(props["enabled"])
}

// modeSyncProps returns the canonical schema properties for a built-in mode record,
// stamping builtin=true and seeded=ModeMark(props) while excluding core keys like "kind".
func modeSyncProps(props map[string]any) map[string]any {
	title, _ := props["title"].(string)
	targetKind, _ := props["targetKind"].(string)
	when, _ := props["when"].(string)
	desc, _ := props["description"].(string)
	return map[string]any{
		"title":       title,
		"targetKind":  targetKind,
		"when":        when,
		"enabled":     modeEnabledProp(props["enabled"]),
		"priority":    modeIntProp(props["priority"]),
		"description": desc,
		"builtin":     true,
		"seeded":      ModeMark(props),
	}
}

// allBuiltinBindings returns the canonical built-in binding map matching catalog precedence
// (catalog.BuiltinBindings() overrides catalog.BuiltinActions() on ID match).
func allBuiltinBindings() map[string]catalog.DefaultBinding {
	actions := catalog.BuiltinActions()
	explicit := catalog.BuiltinBindings()
	out := make(map[string]catalog.DefaultBinding, len(explicit)+len(actions))
	for _, spec := range actions {
		if b, ok := spec.Binding(); ok {
			out[b.ID] = b
		}
	}
	for _, b := range explicit {
		out[b.ID] = b
	}
	return out
}

// allBuiltinModes returns the single source of truth for all built-in mode records,
// combining modesInFiles() with minor.decision.
func allBuiltinModes() map[string]map[string]any {
	modes := modesInFiles()
	modes[decisionNoun().MinorMode] = decisionModeProps()
	return modes
}

// syncBuiltinBindings installs missing built-in bindings, upgrades untouched older built-ins
// whose catalog content changed, and retires untouched built-ins removed from the catalog.
// User-edited, disabled, archived, or custom bindings are never overwritten or deleted.
func (s *Store) syncBuiltinBindings(ctx context.Context) error {
	existing, err := s.List(ctx, domain.Query{Kind: "binding", IncludeArchived: true})
	if err != nil {
		return err
	}
	byID := make(map[string]domain.Record, len(existing))
	for _, rec := range existing {
		byID[rec.ID] = rec
	}
	defaults := allBuiltinBindings()

	var toCreate []seedItem
	for _, id := range slices.Sorted(maps.Keys(defaults)) {
		if _, ok := byID[id]; !ok {
			toCreate = append(toCreate, seedItem{id: id, props: defaults[id].Props()})
		}
	}
	if len(toCreate) > 0 {
		if err := s.ensureBulk(ctx, "binding", toCreate); err != nil {
			return err
		}
	}

	var userUpdated map[string]bool
	loadedLegacy := false
	loadLegacy := func() error {
		if loadedLegacy {
			return nil
		}
		var err error
		userUpdated, err = s.userUpdatedEventIDs(ctx, "binding")
		if err != nil {
			return err
		}
		loadedLegacy = true
		return nil
	}

	for _, rec := range existing {
		if rec.BoolProp("archived") {
			continue
		}
		if seeded := rec.StringProp("seeded"); seeded != "" {
			if !rec.BoolProp("builtin") || catalog.BindingMark(rec.Props) != seeded {
				continue
			}
			if def, ok := defaults[rec.ID]; ok {
				if seeded != def.Mark() {
					if _, err := s.Patch(ctx, rec.Ref(), def.Props()); lockedOut(err) != nil {
						return err
					}
				}
			} else if err := lockedOut(s.Delete(ctx, rec.Ref())); err != nil {
				return err
			}
			continue
		}

		// Legacy pre-`seeded` binding record.
		if isExplicitlyDisabled(rec.Props) {
			continue
		}
		if !rec.BoolProp("builtin") {
			def, ok := defaults[rec.ID]
			if !ok || catalog.BindingMark(rec.Props) != def.Mark() {
				continue
			}
			if err := loadLegacy(); err != nil {
				return err
			}
			if userUpdated[rec.ID] {
				continue
			}
			if _, err := s.Patch(ctx, rec.Ref(), map[string]any{"builtin": true, "seeded": def.Mark()}); lockedOut(err) != nil {
				return err
			}
			continue
		}

		if err := loadLegacy(); err != nil {
			return err
		}
		if userUpdated[rec.ID] {
			continue
		}
		if def, ok := defaults[rec.ID]; ok {
			if _, err := s.Patch(ctx, rec.Ref(), def.Props()); lockedOut(err) != nil {
				return err
			}
		} else if err := lockedOut(s.Delete(ctx, rec.Ref())); err != nil {
			return err
		}
	}
	return nil
}

// syncBuiltinModes installs missing built-in modes, upgrades untouched older built-in modes
// whose catalog content changed, and retires untouched auto-created modes removed from the
// catalog. User-edited, disabled, archived, or custom modes are never overwritten or deleted.
func (s *Store) syncBuiltinModes(ctx context.Context) error {
	existing, err := s.List(ctx, domain.Query{Kind: "mode", IncludeArchived: true})
	if err != nil {
		return err
	}
	byID := make(map[string]domain.Record, len(existing))
	for _, rec := range existing {
		byID[rec.ID] = rec
	}
	builtinModes := allBuiltinModes()

	var toCreate []seedItem
	for _, id := range slices.Sorted(maps.Keys(builtinModes)) {
		if _, ok := byID[id]; !ok {
			toCreate = append(toCreate, seedItem{id: id, props: modeSyncProps(builtinModes[id])})
		}
	}
	if len(toCreate) > 0 {
		if err := s.ensureBulk(ctx, "mode", toCreate); err != nil {
			return err
		}
	}

	var userUpdated, autoCreated map[string]bool
	loadedLegacy := false
	loadLegacy := func() error {
		if loadedLegacy {
			return nil
		}
		var err error
		userUpdated, err = s.userUpdatedEventIDs(ctx, "mode")
		if err != nil {
			return err
		}
		autoCreated, err = s.autoCreatedEventIDs(ctx, "mode")
		if err != nil {
			return err
		}
		loadedLegacy = true
		return nil
	}

	var referencedModes, pageIDs map[string]bool
	loadedOrphanRefs := false
	loadOrphanRefs := func() error {
		if loadedOrphanRefs {
			return nil
		}
		bindings, err := s.List(ctx, domain.Query{Kind: "binding", IncludeArchived: true})
		if err != nil {
			return err
		}
		referencedModes = make(map[string]bool, len(bindings))
		for _, b := range bindings {
			if m := b.StringProp("mode"); m != "" {
				referencedModes[m] = true
			}
		}
		pageIDs, err = s.existingIDs(ctx, "page")
		if err != nil {
			return err
		}
		loadedOrphanRefs = true
		return nil
	}

	for _, rec := range existing {
		if rec.BoolProp("archived") {
			continue
		}
		if seeded := rec.StringProp("seeded"); seeded != "" {
			if !rec.BoolProp("builtin") || ModeMark(rec.Props) != seeded {
				continue
			}
			if defProps, ok := builtinModes[rec.ID]; ok {
				if seeded != ModeMark(defProps) {
					if _, err := s.Patch(ctx, rec.Ref(), modeSyncProps(defProps)); lockedOut(err) != nil {
						return err
					}
				}
			} else if err := lockedOut(s.Delete(ctx, rec.Ref())); err != nil {
				return err
			}
			continue
		}

		// Legacy pre-`seeded` mode record.
		if isExplicitlyDisabled(rec.Props) {
			continue
		}
		if err := loadLegacy(); err != nil {
			return err
		}
		if userUpdated[rec.ID] {
			continue
		}
		if defProps, ok := builtinModes[rec.ID]; ok {
			if _, err := s.Patch(ctx, rec.Ref(), modeSyncProps(defProps)); lockedOut(err) != nil {
				return err
			}
		} else if rec.BoolProp("builtin") || autoCreated[rec.ID] {
			if err := lockedOut(s.Delete(ctx, rec.Ref())); err != nil {
				return err
			}
		} else if _, hasBuiltin := rec.Props["builtin"]; !hasBuiltin && strings.HasPrefix(rec.ID, "minor.page.") {
			if err := loadOrphanRefs(); err != nil {
				return err
			}
			pageSlug, _, _ := strings.Cut(strings.TrimPrefix(rec.ID, "minor.page."), ".")
			if !referencedModes[rec.ID] && !pageIDs[pageSlug] {
				if err := lockedOut(s.Delete(ctx, rec.Ref())); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Store) userUpdatedEventIDs(ctx context.Context, kind string) (map[string]bool, error) {
	return s.eventRefIDs(ctx,
		`SELECT DISTINCT ref_id FROM events WHERE ref_kind = ? AND kind = 'record.updated' AND COALESCE(json_extract(payload_json, '$.automatic'), 0) = 0`,
		kind,
	)
}

func (s *Store) autoCreatedEventIDs(ctx context.Context, kind string) (map[string]bool, error) {
	return s.eventRefIDs(ctx,
		`SELECT DISTINCT ref_id FROM events WHERE ref_kind = ? AND kind = 'record.created' AND COALESCE(json_extract(payload_json, '$.automatic'), 0) = 1`,
		kind,
	)
}

func (s *Store) eventRefIDs(ctx context.Context, query string, args ...any) (map[string]bool, error) {
	now, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := now.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

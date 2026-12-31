package store

import (
	"context"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// oldSettingGroups are the groups that settings had before there were ten.
var oldSettingGroups = []string{
	"", "ui", "display", "layout", "behavior", "summary", "signals", "editor", "projects",
	"workspace", "files", "config", "data", "performance", "multiplexer", "safety",
	"terminal", "storage",
}

// regroupedSettings went from one of the ten groups to another: the group they came with before.
var regroupedSettings = map[string]string{
	"ui.feed_prompt_launch_picker": "feed", "releases.record": "git",
	"topics.calls_per_hour": "agents", "topics.harness": "agents", "topics.model": "agents", "topics.sort": "agents",
}

// moveSettingsToTenGroups moves the settings of an older database once, so that a group that the
// user chooses later stays. A group that never came with Mabuchii is the user's own and stays too.
func moveSettingsToTenGroups(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(ctx, s, "setting-groups-v1", "Settings in Ten Groups", "1", func() (int, error) {
		existing, err := s.List(ctx, domain.Query{Kind: "setting"})
		if err != nil {
			return 0, lockedOut(err)
		}
		byID := make(map[string]domain.Record, len(existing))
		for _, rec := range existing {
			byID[rec.ID] = rec
		}
		moved := 0
		for id, props := range allSettings() {
			rec, ok := byID[id]
			if !ok {
				continue
			}
			was, want := rec.StringProp("category"), props["category"]
			old, regrouped := regroupedSettings[id]
			if was == want || !slices.Contains(oldSettingGroups, was) && (!regrouped || was != old) {
				continue
			}
			if _, err := s.SetProperty(ctx, rec.Ref(), "category", want); lockedOut(err) != nil {
				return moved, err
			}
			moved++
		}
		return moved, suggestSettingGroups(ctx, s)
	})
	return err
}

// suggestSettingGroups offers the ten groups where the category of a setting is edited.
func suggestSettingGroups(ctx context.Context, s *Store) error {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: "setting"})
	if err != nil {
		return lockedOut(err)
	}
	specs, _ := rec.Props["properties"].([]any)
	for _, item := range specs {
		spec, ok := item.(map[string]any)
		if !ok || spec["name"] != "category" || spec["suggestions"] != nil {
			continue
		}
		var ids []string
		for _, group := range domain.SettingCategories {
			ids = append(ids, group.ID)
		}
		spec["suggestions"] = ids
		_, err := s.Patch(ctx, rec.Ref(), map[string]any{"properties": specs})
		return lockedOut(err)
	}
	return nil
}

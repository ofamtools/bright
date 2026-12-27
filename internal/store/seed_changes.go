package store

import (
	"context"
	"errors"

	"bright/internal/buildinfo"
	"bright/internal/domain"
)

// changeNoun is one line of a release: what changed and how to try it.
func changeNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        "change",
		LabelProp:   "title",
		Plural:      "Changes",
		Icon:        "✦",
		Color:       "sky",
		Description: "What each release changed: how to get there, the keys to press and what should happen. Made from the changelog when a new version starts.",
		Columns:     []string{"title", "version", "state", "feature", "setting"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "version", Type: domain.PropString},
			{Name: "releasedAt", Label: "Released", Type: domain.PropString},
			{Name: "release", Label: "Release Summary", Type: domain.PropText},
			{Name: "changed", Label: "What Changed", Type: domain.PropText},
			{Name: "where", Label: "How To Get There", Type: domain.PropText},
			{Name: "open", Label: "Take Me There Opens", Type: domain.PropString},
			{Name: "steps", Label: "Steps (key => what happens)", Type: domain.PropText},
			{Name: "look", Label: "What To Look For", Type: domain.PropText},
			{Name: "expect", Label: "Expected Result", Type: domain.PropText},
			{Name: "setting", Label: "Setting That Turns It Off", Type: domain.PropRef, TargetKind: "setting"},
			{Name: "state", Type: domain.PropEnum, Options: domain.ChangeStates(), Default: domain.ChangeNew},
			{Name: "note", Type: domain.PropText},
			{Name: "taskId", Type: domain.PropRef, TargetKind: "task"},
			{Name: "laneId", Type: domain.PropRef, TargetKind: "lane"},
			{Name: "worktreeId", Type: domain.PropRef, TargetKind: "worktree"},
			{Name: "commit", Type: domain.PropString},
			{Name: "feature", Type: domain.PropString},
		},
	}
}

func changeSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.WhatsNewPageSetting: {
			"title": "What's New Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the What's new page in the page picker and the page pins. Off: only the palette opens it.",
		},
		domain.WhatsNewOwnPageSetting: {
			"title": "What's New as a Page of Its Own", "value": true, "valueType": "bool", "category": "display",
			"description": "What's new stands once in the list of pages: where you pinned it, or below the last page of Bright. Off: it is the last tab of the Work page, as before.",
		},
		domain.WhatsNewCountSetting: {
			"title": "What's New Count", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the number of new What's new entries in the top bar.",
		},
		domain.WhatsNewStripSetting: {
			"title": "What's New Steps Strip", "value": true, "valueType": "bool", "category": "display",
			"description": "After \"take me there\", keep the steps on the screen in a small strip that ticks off the keys you press. Off: only the page opens.",
		},
		domain.WhatsNewHereSetting: {
			"title": "What's New: Where You Are", "value": true, "valueType": "bool", "category": "display",
			"description": "On What's new, mark the release that you are running and draw a line below the releases that it gets only with its next update. Off: every release looks the same.",
		},
		domain.WhatsNewIncomingSetting: {
			"title": "What's New: Highlight What an Update Brings", "value": true, "valueType": "bool", "category": "display",
			"description": "On What's new and in About, releases that are not in the app you are running yet have a badge (NEW IN and the version, pending update), a bar and a colour of their own, which a theme sets with incoming. Off: they are grey. Needs What's New: Where You Are.",
		},
		domain.WhatsNewReleaseSetting: {
			"title": "What's New: A Page for Each Release", "value": true, "valueType": "bool", "category": "display",
			"description": "On What's new, l opens a release: its changes, and the keys, settings, actions, pages and nouns that are new or different, each usable there. A release on Releases and Pipelines opens as a page with its branches, tries and news. Off: only the list of changes, and a release opens in the list and as its record.",
		},
		domain.WhatsNewVersionsSetting: {
			"title": "What's New: Versions That Start As New", "value": 3, "valueType": "int", "category": "display",
			"description": "When Bright makes the What's new entries, those of this many of the last versions start as new; older ones start as seen.",
		},
	}
}

// seedChanges makes a change record for every changelog line that has none. It does nothing
// when the newest version already has its records, so a start costs one read.
func seedChanges(ctx context.Context, s *Store) error {
	return seedChangesFrom(ctx, s, buildinfo.Changelog())
}

func seedChangesFrom(ctx context.Context, s *Store, log []buildinfo.ChangelogEntry) error {
	if len(log) == 0 || len(log[0].Details) == 0 {
		return nil
	}
	if _, err := s.Get(ctx, domain.Ref{Kind: "change", ID: domain.ChangeID(log[0].Version, 0)}); !errors.Is(err, ErrNotFound) {
		return err
	}
	fresh := 3
	if rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: domain.WhatsNewVersionsSetting}); err == nil {
		fresh = rec.IntProp("value")
	}
	for at, entry := range log {
		state := domain.ChangeSeen
		if at < fresh {
			state = domain.ChangeNew
		}
		for i, c := range entry.Details {
			props := changeProps(ctx, s, entry, i, c)
			props["state"] = state
			if _, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: props["setting"].(string)}); err != nil {
				props["setting"] = "" // a link needs something at its end
			}
			if err := ensure(ctx, s, "change", domain.ChangeID(entry.Version, i), props); err != nil {
				return err
			}
		}
	}
	return nil
}

// ChangeRecords are the change records of log as Bright would store them. It stores nothing.
func (s *Store) ChangeRecords(ctx context.Context, log []buildinfo.ChangelogEntry) []domain.Record {
	var out []domain.Record
	for _, entry := range log {
		for i, c := range entry.Details {
			props := changeProps(ctx, s, entry, i, c)
			props["state"] = domain.ChangeNew
			out = append(out, domain.Record{Kind: "change", ID: domain.ChangeID(entry.Version, i), Props: props})
		}
	}
	return out
}

// changeProps is line i of a release as a record, without its state.
func changeProps(ctx context.Context, s *Store, entry buildinfo.ChangelogEntry, i int, c buildinfo.Change) map[string]any {
	steps := make([]domain.ChangeStep, len(c.Steps))
	for j, st := range c.Steps {
		steps[j] = domain.ChangeStep{Key: st.Key, Does: st.Does}
	}
	return map[string]any{
		"title": buildinfo.PlainText(c.Text), "version": entry.Version, "releasedAt": entry.Date, "release": entry.Summary,
		"changed": c.Text, "where": c.Where, "open": c.Open, "steps": domain.ChangeStepsText(steps),
		"look": c.Look, "expect": c.Expect, "setting": changeSetting(ctx, s, c), "feature": entry.FeatureOf(i),
	}
}

// changeSetting is the setting that turns a change off: the one it names, else the first
// thing in backticks that is a setting.
func changeSetting(ctx context.Context, s *Store, c buildinfo.Change) string {
	if c.Setting != "" {
		return c.Setting
	}
	for _, id := range buildinfo.CodeSpans(c.Text) {
		if _, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
			return id
		}
	}
	return ""
}

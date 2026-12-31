package store

import (
	"context"
	"errors"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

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
	settings, err := s.existingIDs(ctx, "setting")
	if err != nil {
		return err
	}
	items := make([]seedItem, 0, len(log)*2)
	for at, entry := range log {
		state := domain.ChangeSeen
		if at < fresh {
			state = domain.ChangeNew
		}
		for i, c := range entry.Details {
			props := changePropsWithSettings(entry, i, c, settings)
			props["state"] = state
			if !settings[props["setting"].(string)] {
				props["setting"] = "" // a link needs something at its end
			}
			items = append(items, seedItem{id: domain.ChangeID(entry.Version, i), props: props})
		}
	}
	return s.ensureBulk(ctx, "change", items)
}

// ChangeRecords are the change records of log as Mabuchii would store them. It stores nothing.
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
	return changePropsResolved(entry, i, c, changeSetting(ctx, s, c))
}

func changePropsResolved(entry buildinfo.ChangelogEntry, i int, c buildinfo.Change, setting string) map[string]any {
	steps := make([]domain.ChangeStep, len(c.Steps))
	for j, st := range c.Steps {
		steps[j] = domain.ChangeStep{Key: st.Key, Does: st.Does}
	}
	return map[string]any{
		"title": buildinfo.PlainText(c.Text), "version": entry.Version, "releasedAt": entry.Date, "release": entry.Summary,
		"changed": c.Text, "where": c.Where, "open": c.Open, "steps": domain.ChangeStepsText(steps),
		"look": c.Look, "expect": c.Expect, "setting": setting, "feature": entry.FeatureOf(i),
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

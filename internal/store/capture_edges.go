package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const DedupeCaptureEdgesSetting = "store.dedupe_capture_edges"

type captureSpec struct {
	Kinds []string `json:"kinds"`
	Links []struct {
		Target   string `json:"target"`
		Property string `json:"property"`
		Edge     string `json:"edge"`
		Incoming bool   `json:"incoming"`
	} `json:"links"`
}

var captureDefaults = func() captureSpec {
	props := readBuiltinFile("capture_edges.json").Settings[DedupeCaptureEdgesSetting]
	raw, err := json.Marshal(props["capture"])
	if err != nil {
		panic(err)
	}
	var spec captureSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		panic(err)
	}
	return spec
}()

// Load the setting inside the same transaction as the link. A missing setting
// (including stores opened before seeding) uses the same definition as seeding.
func (t tables) captureRules(ctx context.Context) (captureSpec, bool, error) {
	var raw string
	err := t.QueryRowContext(ctx, `SELECT props_json FROM records WHERE kind='setting' AND id=?`, DedupeCaptureEdgesSetting).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return captureDefaults, true, nil
	}
	if err != nil {
		return captureSpec{}, false, err
	}
	var setting struct {
		Value   any          `json:"value"`
		Capture *captureSpec `json:"capture"`
	}
	if err := json.Unmarshal([]byte(raw), &setting); err != nil {
		return captureSpec{}, false, err
	}
	if setting.Capture == nil {
		setting.Capture = &captureDefaults
	}
	return *setting.Capture, setting.Value == nil || domain.Truthy(setting.Value), nil
}

// named returns the explicit link that can stand in for this automatic reference.
func (spec captureSpec) named(artifact domain.Ref, e refEdge) (linkKey, bool) {
	if slices.Contains(spec.Kinds, artifact.Kind) {
		for _, rule := range spec.Links {
			if rule.Target == e.target.Kind && rule.Property == e.prop {
				if rule.Incoming {
					return linkKey{e.target, rule.Edge, artifact}, true
				}
				return linkKey{artifact, rule.Edge, e.target}, true
			}
		}
	}
	return linkKey{}, false
}

// reference returns the auto edge covered by a named link. Match the direction and both kinds.
func (spec captureSpec) reference(key linkKey) (linkKey, bool) {
	for _, rule := range spec.Links {
		artifact, target := key.source(), key.target()
		if rule.Incoming {
			artifact, target = target, artifact
		}
		if rule.Edge == key.name() && rule.Target == target.Kind && slices.Contains(spec.Kinds, artifact.Kind) {
			return linkKey{artifact, rule.Property, target}, true
		}
	}
	return linkKey{}, false
}

type captureKey struct{}

// Capturing marks the links made by an extractor without changing caller attribution
// or undo policy for the other records written while processing a hook or prompt.
func Capturing(ctx context.Context) context.Context {
	return context.WithValue(ctx, captureKey{}, true)
}

func (t tables) settingBool(ctx context.Context, id string, fallback bool) (bool, error) {
	rec, err := t.get(ctx, domain.Ref{Kind: "setting", ID: id})
	if errors.Is(err, ErrNotFound) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return domain.SettingBool(rec, fallback), nil
}

func (t tables) covers(ctx context.Context, k linkKey) (bool, error) {
	var found bool
	err := t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM relations WHERE from_kind=? AND from_id=? AND edge=? AND to_kind=? AND to_id=?)`,
		k.columns()...).Scan(&found)
	return found, err
}

func refMeta(prop string) string {
	raw, _ := json.Marshal(map[string]any{"auto": true, "prop": prop})
	return string(raw)
}

// reconcileCaptureTx exchanges a generated reference for a named link. On unlink,
// put the reference back only if the property still points at this exact target.
func reconcileCaptureTx(ctx context.Context, tx *sql.Tx, key linkKey, adding bool) (bool, error) {
	db := tables{from: tx}
	source, edge := key.source(), key.name()
	args := append(key.columns(), refMeta(edge))
	var res sql.Result
	var err error
	if adding {
		res, err = tx.ExecContext(ctx, `DELETE FROM relations WHERE from_kind=? AND from_id=? AND edge=? AND to_kind=? AND to_id=? AND meta_json=?`, args...)
	} else {
		rec, getErr := db.get(ctx, source)
		if errors.Is(getErr, ErrNotFound) {
			return false, nil
		}
		if getErr != nil {
			return false, getErr
		}
		noun, getErr := db.get(ctx, domain.Ref{Kind: "noun", ID: source.Kind})
		if getErr != nil && !errors.Is(getErr, ErrNotFound) {
			return false, getErr
		}
		schema := domain.ResolveFields(noun.NounSchema(), func(ref domain.Ref) (domain.Record, bool) {
			field, err := db.get(ctx, ref)
			return field, err == nil
		})
		if !slices.Contains(slices.Collect(domain.PropertyRefs(schema, rec, edge)), key.target()) {
			return false, nil
		}
		res, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO relations(from_kind,from_id,edge,to_kind,to_id,meta_json,created_at) VALUES(?,?,?,?,?,?,?)`, append(args, time.Now().UTC().Format(time.RFC3339Nano))...)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// logRelationTx tells both local and outside snapshots about every changed source.
// Only automatic capture creation may use a coalesced signal instead of history.
func (s *Store) logRelationTx(ctx context.Context, tx *sql.Tx, key linkKey, kind string, payload map[string]any) (domain.Event, error) {
	adding, source := kind == "relation.created", key.source()
	var rules captureSpec
	var dedupe bool
	if slices.Contains(captureDefaults.Kinds, source.Kind) || slices.Contains(captureDefaults.Kinds, key.target().Kind) {
		var err error
		rules, dedupe, err = (tables{from: tx}).captureRules(ctx)
		if err != nil {
			return domain.Event{}, err
		}
	}
	ref, named := rules.reference(key)
	quiet := false
	if named && dedupe {
		changed, err := reconcileCaptureTx(ctx, tx, ref, adding)
		if err != nil {
			return domain.Event{}, err
		}
		if holder := ref.source(); changed && holder != source {
			s.moveEpochLocked(linked(holder))
			if err := s.signalTx(ctx, tx, holder); err != nil {
				return domain.Event{}, err
			}
		}
	}
	if adding && (ctx.Value(captureKey{}) != nil || ctx.Value(automaticKey{}) != nil) {
		_, property := rules.named(source, refEdge{key.name(), key.target()})
		if named || property {
			all, err := (tables{from: tx}).settingBool(ctx, KeepAllHistorySetting, false)
			if err != nil {
				return domain.Event{}, err
			}
			quiet = !all
			ctx = Automatic(ctx)
		}
	}
	s.moveEpochLocked(linked(source))
	if !quiet {
		return s.appendEventTx(ctx, tx, kind, source, payload)
	}
	if err := s.signalTx(ctx, tx, source); err != nil {
		return domain.Event{}, err
	}
	markAutomatic(ctx, payload)
	return domain.Event{Kind: kind, Ref: source, Timestamp: time.Now().UTC(), Payload: payload}, nil
}

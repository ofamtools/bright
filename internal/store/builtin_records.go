package store

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"maps"

	"bright/internal/domain"
)

// Nouns, settings and later fields of other nouns that come with Bright, as data. A new file in the
// folder is enough: they go the same way into the store as all others.
//
//go:embed builtin_records/*.json
var builtinRecordFiles embed.FS

type builtinRecords struct {
	Settings map[string]map[string]any `json:"settings"`
	Nouns    []domain.NounSchema       `json:"nouns"`
	// Fields are added to nouns that are there already, by their kind.
	Fields map[string][]map[string]any `json:"fields"`
	// Records are of any noun, by their kind and ID.
	Records map[string]map[string]map[string]any `json:"records"`
	// Types say what properties of other nouns hold, by kind and property.
	Types map[string]map[string]domain.PropertyType `json:"types"`
}

// readBuiltinRecords gives new values each time, so that a caller may change them. A mistake in
// a file is one of the build, and the tests find it.
func readBuiltinRecords() builtinRecords {
	all := builtinRecords{Settings: map[string]map[string]any{}, Fields: map[string][]map[string]any{},
		Records: map[string]map[string]map[string]any{}, Types: map[string]map[string]domain.PropertyType{}}
	const folder = "builtin_records"
	entries, err := builtinRecordFiles.ReadDir(folder)
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		raw, err := builtinRecordFiles.ReadFile(folder + "/" + e.Name())
		if err != nil {
			panic(err)
		}
		var one builtinRecords
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&one); err != nil {
			panic(fmt.Sprintf("%s: %v", e.Name(), err))
		}
		maps.Copy(all.Settings, one.Settings)
		all.Nouns = append(all.Nouns, one.Nouns...)
		for kind, fields := range one.Fields {
			all.Fields[kind] = append(all.Fields[kind], fields...)
		}
		mergeInto(all.Records, one.Records)
		mergeInto(all.Types, one.Types)
	}
	return all
}

func mergeInto[V any](all, more map[string]map[string]V) {
	for kind, values := range more {
		if all[kind] == nil {
			all[kind] = map[string]V{}
		}
		maps.Copy(all[kind], values)
	}
}

// seedRecordsInFiles adds the records of the files that are missing.
func seedRecordsInFiles(ctx context.Context, s *Store) error {
	for kind, records := range readBuiltinRecords().Records {
		for id, props := range records {
			if err := ensure(ctx, s, kind, id, props); err != nil {
				return err
			}
		}
	}
	return nil
}

func nounsInFiles() []domain.NounSchema { return readBuiltinRecords().Nouns }

func settingsInFiles() map[string]map[string]any { return readBuiltinRecords().Settings }

func fieldsInFiles() map[string][]map[string]any { return readBuiltinRecords().Fields }

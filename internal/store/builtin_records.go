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
	// Records are made once, by noun and ID: one that the owner deletes does not come back.
	Records map[string]map[string]map[string]any `json:"records"`
}

// readBuiltinRecords gives new values each time, so that a caller may change them. A mistake in
// a file is one of the build, and the tests find it.
func readBuiltinRecords() builtinRecords {
	all := builtinRecords{Settings: map[string]map[string]any{}, Fields: map[string][]map[string]any{}, Records: map[string]map[string]map[string]any{}}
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
		for kind, recs := range one.Records {
			if all.Records[kind] == nil {
				all.Records[kind] = map[string]map[string]any{}
			}
			maps.Copy(all.Records[kind], recs)
		}
	}
	return all
}

func nounsInFiles() []domain.NounSchema { return readBuiltinRecords().Nouns }

func settingsInFiles() map[string]map[string]any { return readBuiltinRecords().Settings }

func fieldsInFiles() map[string][]map[string]any { return readBuiltinRecords().Fields }

// seedRecordsInFiles makes the records of the files, each one once in the life of a database.
func seedRecordsInFiles(ctx context.Context, s *Store) error {
	for kind, recs := range readBuiltinRecords().Records {
		for id, props := range recs {
			_, err := ApplySeedBatchOnce(ctx, s, kind+"-"+id, fmt.Sprint(props["title"]), "1", func() (int, error) {
				added, err := ensureCounted(ctx, s, kind, id, props)
				if added {
					return 1, err
				}
				return 0, err
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

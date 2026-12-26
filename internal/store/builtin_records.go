package store

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"maps"

	"bright/internal/domain"
)

// Nouns and settings that come with Bright, as data. A new file in the folder is enough: they go
// the same way into the store as all others.
//
//go:embed builtin_records/*.json
var builtinRecordFiles embed.FS

type builtinRecords struct {
	Settings map[string]map[string]any `json:"settings"`
	Nouns    []domain.NounSchema       `json:"nouns"`
}

// readBuiltinRecords gives new values each time, so that a caller may change them. A mistake in
// a file is one of the build, and the tests find it.
func readBuiltinRecords() builtinRecords {
	all := builtinRecords{Settings: map[string]map[string]any{}}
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
	}
	return all
}

func nounsInFiles() []domain.NounSchema { return readBuiltinRecords().Nouns }

func settingsInFiles() map[string]map[string]any { return readBuiltinRecords().Settings }

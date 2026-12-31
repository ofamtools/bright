package glyphs

import (
	"bytes"
	_ "embed"
	"encoding/json"
)

// Glyph describes one curated visual symbol in the known glyph table.
type Glyph struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Keywords string `json:"keywords"`
}

type categoryDef struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type catalogFile struct {
	Categories []categoryDef `json:"categories"`
	Glyphs     []Glyph       `json:"glyphs"`
}

//go:embed catalog.json
var catalogJSON []byte

// Categories is the ordered tab list for browsing glyphs and emojis.
var Categories []string

// Known is Mabuchii's data-driven table of curated Unicode glyphs and
// terminal-safe emojis loaded from embedded catalog.json.
var Known []Glyph

var categoryLabels map[string]string

func init() {
	var data catalogFile
	dec := json.NewDecoder(bytes.NewReader(catalogJSON))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&data); err != nil {
		panic("glyphs catalog.json: " + err.Error())
	}
	Categories = make([]string, len(data.Categories))
	categoryLabels = make(map[string]string, len(data.Categories))
	for i, c := range data.Categories {
		Categories[i] = c.Name
		if c.Label != "" {
			categoryLabels[c.Name] = c.Label
		} else {
			categoryLabels[c.Name] = c.Name
		}
	}
	Known = data.Glyphs
}

func categoryTabLabel(cat string) string {
	if lbl, ok := categoryLabels[cat]; ok && lbl != "" {
		return lbl
	}
	return cat
}

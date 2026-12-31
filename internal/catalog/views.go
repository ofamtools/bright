package catalog

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
)

// The built-in views are data: one JSON file each, seeded into the store as `view` records.
//
//go:embed views/*.json
var viewFiles embed.FS

// BuiltinView is one built-in view as its file says it.
type BuiltinView struct {
	ID    string
	props map[string]any
}

// Props is what the view's record holds. The layout inside is shared: do not write to it.
func (v BuiltinView) Props() map[string]any { return maps.Clone(v.props) }

// Mark changes whenever the built-in changes. Seeding stores it, to tell an unedited copy
// of an older version from a copy that its owner has edited.
func (v BuiltinView) Mark() string { return ViewMark(v.props) }

// ViewMark is the mark of a view's content, read from its record.
func ViewMark(props map[string]any) string {
	content := map[string]any{}
	for _, k := range []string{"title", "noun", "shape", "description", "template", "layout"} {
		if v := props[k]; v != nil && v != "" {
			content[k] = v
		}
	}
	raw, _ := json.Marshal(content)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// BuiltinViews are the views that ship with mabuchii, in ID order.
var BuiltinViews = sync.OnceValue(func() []BuiltinView {
	entries, err := viewFiles.ReadDir("views")
	if err != nil {
		panic(err)
	}
	var out []BuiltinView
	for _, e := range entries {
		raw, err := viewFiles.ReadFile("views/" + e.Name())
		if err != nil {
			panic(err)
		}
		props := map[string]any{}
		if err := json.Unmarshal(raw, &props); err != nil {
			panic("built-in view " + e.Name() + ": " + err.Error())
		}
		id, _ := props["id"].(string)
		delete(props, "id")
		out = append(out, BuiltinView{ID: id, props: props})
	}
	slices.SortFunc(out, func(a, b BuiltinView) int { return strings.Compare(a.ID, b.ID) })
	return out
})

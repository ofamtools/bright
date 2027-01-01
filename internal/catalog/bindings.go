package catalog

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/defs"
)

// DefaultBinding describes a binding shared by the catalog, resolver and store.
type DefaultBinding struct {
	ID       string         `json:"id"`
	Key      string         `json:"key"`
	Mode     string         `json:"mode"`
	Action   string         `json:"action"`
	Label    string         `json:"label"`
	When     string         `json:"when,omitempty"`
	Args     map[string]any `json:"args,omitempty"`
	Priority int            `json:"priority,omitempty"`
}

// RegisterBinding adds or replaces a binding by its stable record ID.
func (c *Catalog) RegisterBinding(b DefaultBinding) error {
	if b.ID == "" || b.Key == "" || b.Action == "" {
		return fmt.Errorf("binding id, key and action are required")
	}
	b.Args = maps.Clone(b.Args)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, old := range c.bindings {
		if b.ID == old.ID {
			c.bindings[i] = b
			return nil
		}
	}
	c.bindings = append(c.bindings, b)
	return nil
}

// DefaultBindings returns an independent snapshot of the registered defaults.
func (c *Catalog) DefaultBindings() []DefaultBinding {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]DefaultBinding, len(c.bindings))
	for i, b := range c.bindings {
		b.Args = maps.Clone(b.Args)
		out[i] = b
	}
	return out
}

// Binding is the default key of an action, as the binding that is saved for it.
func (s ActionSpec) Binding() (DefaultBinding, bool) {
	if strings.TrimSpace(s.DefaultKey) == "" {
		return DefaultBinding{}, false
	}
	b := DefaultBinding{ID: "spec." + s.ID, Key: s.DefaultKey, Mode: cmp.Or(s.Mode, "normal"), Action: s.ID, Label: cmp.Or(s.ShortLabel, s.Title), When: s.When, Priority: 10}
	if strings.HasPrefix(b.Mode, "minor.trait.") {
		b.Priority = 40
	} else if strings.HasPrefix(b.Mode, "minor.page.") {
		b.Priority = 50
	} else if strings.HasPrefix(b.Mode, "minor.") {
		b.Priority = 60
	}
	return b, true
}

// Mark changes whenever the built-in binding's content changes. Seeding stores it as
// "seeded" to tell an untouched older built-in from a copy that its owner has edited.
func (b DefaultBinding) Mark() string {
	return BindingMark(map[string]any{
		"key":      b.Key,
		"mode":     b.Mode,
		"action":   b.Action,
		"when":     b.When,
		"label":    b.Label,
		"args":     b.Args,
		"priority": b.Priority,
		"enabled":  true,
	})
}

// BindingMark is the canonical content mark of a binding record's properties.
// It normalizes JSON-decoded numeric and default values so round-tripping through SQLite
// produces the exact same 16-char hex digest.
func BindingMark(props map[string]any) string {
	content := map[string]any{
		"mode":    cmp.Or(bindingStringProp(props["mode"]), "normal"),
		"enabled": bindingEnabledProp(props["enabled"]),
	}
	for _, k := range []string{"key", "action", "when", "label"} {
		if v := bindingStringProp(props[k]); v != "" {
			content[k] = v
		}
	}
	if p := bindingIntProp(props["priority"]); p != 0 {
		content["priority"] = p
	}
	switch a := props["args"].(type) {
	case nil:
	case map[string]any:
		if len(a) > 0 {
			content["args"] = a
		}
	default:
		content["args"] = a
	}
	raw, _ := json.Marshal(content)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func bindingStringProp(v any) string {
	s, _ := v.(string)
	return s
}

func bindingEnabledProp(v any) bool {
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

func bindingIntProp(v any) int {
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

// Props are the properties of the saved binding. Without args it takes away those that were there.
func (b DefaultBinding) Props() map[string]any {
	props := map[string]any{
		"key": b.Key, "mode": b.Mode, "action": b.Action, "when": b.When, "label": b.Label,
		"args": nil, "priority": b.Priority, "enabled": true, "builtin": true, "seeded": b.Mark(),
	}
	if len(b.Args) > 0 {
		props["args"] = maps.Clone(b.Args)
	}
	return props
}

// DefaultBinding is the binding with this record ID as it comes with the catalog.
func (c *Catalog) DefaultBinding(id string) (DefaultBinding, bool) {
	if c == nil {
		return DefaultBinding{}, false
	}
	for _, b := range c.DefaultBindings() {
		if b.ID == id {
			return b, true
		}
	}
	spec, ok := c.Get(strings.TrimPrefix(id, "spec."))
	if !ok || !strings.HasPrefix(id, "spec.") {
		return DefaultBinding{}, false
	}
	return spec.Binding()
}

//go:embed bindings.json
var defaultBindingsJSON []byte

var cachedBuiltinBindings = sync.OnceValue(func() []DefaultBinding {
	rows, probs := defs.DecodeStrict[[]DefaultBinding]("bindings.json", defaultBindingsJSON)
	if len(probs) > 0 {
		panic(probs[0].Message)
	}
	return rows
})

// BuiltinBindings returns fresh copies of the default binding records shared with SQLite.
func BuiltinBindings() []DefaultBinding {
	src := cachedBuiltinBindings()
	out := make([]DefaultBinding, len(src))
	for i, b := range src {
		b.Args = maps.Clone(b.Args)
		out[i] = b
	}
	return out
}

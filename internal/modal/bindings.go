package modal

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
)

// Binding is one row of the key table. Keys are key names with spaces between, as in "g g".
// Mode is normal, visual or insert, or one of two that the others share: motion is also for
// operators and visual, and object only for those two.
type Binding struct {
	Mode    string `json:"mode"`
	Keys    string `json:"keys"`
	Command string `json:"command"` // see Commands; empty takes the key away
}

//go:embed bindings.json
var defaultBindings []byte

// DefaultBindings are the keys that an Editor starts with.
func DefaultBindings() []Binding {
	var out []Binding
	if err := json.Unmarshal(defaultBindings, &out); err != nil {
		panic("modal: bindings.json: " + err.Error()) // it is part of the program
	}
	return out
}

// CommandInfo describes a command that a Binding can name.
type CommandInfo struct{ Name, About string }

// Commands lists all commands by name.
func Commands() []CommandInfo {
	out := make([]CommandInfo, 0, len(commands))
	for name, c := range commands {
		out = append(out, CommandInfo{Name: name, About: c.about})
	}
	slices.SortFunc(out, func(a, b CommandInfo) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// keyTable finds commands by mode and keys.
type keyTable struct {
	commands map[string]string
	prefixes map[string]bool
}

func newKeyTable(extra []Binding) *keyTable {
	t := &keyTable{commands: map[string]string{}, prefixes: map[string]bool{}}
	for _, b := range append(DefaultBindings(), extra...) {
		names := strings.Fields(b.Keys)
		if len(names) > 0 {
			t.commands[b.Mode+" "+strings.Join(names, " ")] = b.Command
		}
	}
	for keys, command := range t.commands {
		if command == "" {
			continue
		}
		names := strings.Split(keys, " ")
		for i := 2; i < len(names); i++ {
			t.prefixes[strings.Join(names[:i], " ")] = true
		}
	}
	return t
}

// find gives the command of the keys in the first mode that has one, or whether more keys can
// lead to one.
func (t *keyTable) find(modes []string, keys string) (command string, more bool) {
	for _, mode := range modes {
		if c := t.commands[mode+" "+keys]; c != "" {
			return c, false
		}
		more = more || t.prefixes[mode+" "+keys]
	}
	return "", more
}

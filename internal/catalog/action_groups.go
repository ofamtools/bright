package catalog

import (
	"embed"
	"fmt"
	"math"
	"sync"

	"ofam.dev/mabuchii/internal/defs"
)

//go:embed builtin_actions/*.json
var builtinActionFiles embed.FS

type builtinActionGroup struct {
	Actions []ActionSpec `json:"actions"`
}

var loadedGroupedActions = sync.OnceValue(func() []ActionSpec {
	const folder = "builtin_actions"
	entries, err := builtinActionFiles.ReadDir(folder)
	if err != nil {
		panic(err)
	}
	var all []ActionSpec
	for _, e := range entries {
		raw, err := builtinActionFiles.ReadFile(folder + "/" + e.Name())
		if err != nil {
			panic(err)
		}
		group, probs := defs.DecodeStrict[builtinActionGroup](e.Name(), raw)
		if len(probs) > 0 {
			panic(fmt.Sprintf("%s: %s", e.Name(), probs[0].Message))
		}
		for i := range group.Actions {
			normalizeParamDefaults(group.Actions[i].Params)
		}
		all = append(all, group.Actions...)
	}
	return all
})

// normalizeParamDefaults restores Go int defaults decoded from JSON float64 numbers.
func normalizeParamDefaults(params []ParamSpec) {
	for i := range params {
		if f, ok := params[i].Default.(float64); ok && params[i].Type == "int" && math.Trunc(f) == f {
			params[i].Default = int(f)
		}
	}
}

// groupedActions returns copies of every declarative action loaded from builtin_actions/*.json.
func groupedActions() []ActionSpec {
	src := loadedGroupedActions()
	out := make([]ActionSpec, len(src))
	for i, sp := range src {
		if len(sp.Params) > 0 {
			sp.Params = append([]ParamSpec(nil), sp.Params...)
		}
		if len(sp.Composes) > 0 {
			sp.Composes = append([]CompositionStep(nil), sp.Composes...)
		}
		out[i] = sp
	}
	return out
}

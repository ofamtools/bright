// Package hyper is Fable's set for the skill tui-design-hyperskills.
package hyper

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/columns"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/editor"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/monitor"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/panels"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/picker"
	"ofam.dev/mabuchii/internal/proto/fable/hyper/stream"
)

// Set returns one component per kind. Each takes one row of the skill's
// table "Choose the layout from the work" and builds the layout it names.
func Set() proto.Set {
	return proto.Set{
		ModelID: "fable", ModelLabel: "Fable 5.2",
		SkillID: "tui-design-hyperskills", SkillLabel: "Hyperskills",
		Title:  "Layout from the work",
		Thesis: "Six kinds of work from the skill's own table, each in the layout it names: a dashboard, panels, Miller columns, an editor with results, a picker and a log that follows. Focus, selection, age and pending work are always written out, never only coloured.",
		New: []func() proto.Component{
			monitor.New,
			panels.New,
			columns.New,
			editor.New,
			picker.New,
			stream.New,
		},
	}
}

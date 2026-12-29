// Package pageton is Fable's set for the design skill tui-design-pageton: six
// screens of one quiet data tool over bright's sample records.
package pageton

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/browse"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/detail"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/entry"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/overview"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/palette"
	"ofam.dev/mabuchii/internal/proto/fable/pageton/states"
)

// Set returns the six components, one per kind.
func Set() proto.Set {
	return proto.Set{
		ModelID: "fable", ModelLabel: "Fable 5.2",
		SkillID: "tui-design-pageton", SkillLabel: "Pageton",
		Title:  "Quiet console",
		Thesis: "Start monochrome and let whitespace do the dividing: no box around anything but an overlay, colour only for a state that needs you, one status line that always reads state, then context, and a designed screen for empty, loading and failed.",
		New: []func() proto.Component{
			overview.New, browse.New, detail.New, entry.New, palette.New, states.New,
		},
	}
}

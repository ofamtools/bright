// Package pageton is sonnet's template set for the tui-design-pageton skill.
package pageton

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/cleanup"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/daemonlink"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/daemonlog"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/newpipeline"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/pipelinerun"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/taskstore"
)

// Set returns the six components.
func Set() proto.Set {
	return proto.Set{
		ModelID: "sonnet", ModelLabel: "Sonnet 5.6",
		SkillID: "tui-design-pageton", SkillLabel: "Pageton",
		Title:  "You keep your place",
		Thesis: "A data tool that never moves you: the log holds still while it streams, esc steps back one level to the same row, drafts and old rows survive, and whatever destroys names its target first.",
		New: []func() proto.Component{
			daemonlog.New, taskstore.New, pipelinerun.New,
			newpipeline.New, cleanup.New, daemonlink.New,
		},
	}
}

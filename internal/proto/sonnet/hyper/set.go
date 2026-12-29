// Package hyper is sonnet's set for the tui-design-hyperskills skill. Each
// component is a package of its own.
package hyper

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper/alertrule"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper/drill"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper/eventlog"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper/laneboard"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper/removal"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper/signals"
)

// Set returns the set.
func Set() proto.Set {
	return proto.Set{
		ModelID: "sonnet", ModelLabel: "Sonnet 5.6",
		SkillID: "tui-design-hyperskills", SkillLabel: "Hyperskills",
		Title: "Hold still",
		Thesis: "The world changes while you read: rows reorder, replies come late, colour goes away. " +
			"Each screen can cause it, and your selection, scroll and text stay where you put them.",
		New: []func() proto.Component{laneboard.New, eventlog.New, drill.New, alertrule.New, removal.New, signals.New},
	}
}

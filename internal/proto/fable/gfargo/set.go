// Package gfargo is Fable's template set for the skill tui-design-gfargo.
//
// The six components are screens of one drill-down app. They answer the
// skill's two audits the same way:
//
//   - Clutter: no border around a screen or a pane; only a dialog has one. A
//     state has at most one colour and one other cue, and a row that is fine
//     has neither. No marker stands on every row.
//   - Floor: from 110 columns a second pane stands beside the first; below
//     that there is one pane and enter drills in; columns drop by priority
//     down to 44 columns; below 44x12 the screen says what it needs.
//
// Keys are data (package keys): the hint bar, the help screen and the command
// palette read the list that also dispatches the keys.
package gfargo

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/fleet"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/palette"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/pullreq"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/release"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/runform"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/tasklist"
)

// Set returns the six components of the set.
func Set() proto.Set {
	return proto.Set{
		ModelID: "fable", ModelLabel: "Fable 5.2",
		SkillID: "tui-design-gfargo", SkillLabel: "gfargo",
		Title:  "Quiet rows",
		Thesis: "One drill-down app with no boxes: a row speaks up only when it needs you, every screen folds to one pane at the floor, and the hint bar, the help and the palette read one key list.",
		New: []func() proto.Component{
			fleet.New,
			tasklist.New,
			pullreq.New,
			runform.New,
			palette.New,
			release.New,
		},
	}
}

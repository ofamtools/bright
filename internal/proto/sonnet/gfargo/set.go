// Package gfargo is sonnet's set for the tui-design-gfargo skill.
package gfargo

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/sonnet/gfargo/act"
	"ofam.dev/mabuchii/internal/proto/sonnet/gfargo/board"
	"ofam.dev/mabuchii/internal/proto/sonnet/gfargo/browse"
	"ofam.dev/mabuchii/internal/proto/sonnet/gfargo/live"
)

// Set returns the six components.
func Set() proto.Set {
	return proto.Set{
		ModelID: "sonnet", ModelLabel: "Sonnet 5.6",
		SkillID: "tui-design-gfargo", SkillLabel: "gfargo",
		Title:  "Plain answers",
		Thesis: "The skill asks what just happened and what is left at the floor, so each screen answers in words: one border at most, reverse video for the selection, a fallback for narrow terminals and a way back from every change.",
		New:    []func() proto.Component{board.Fleet, browse.Tree, browse.Pull, act.Cleanup, act.Switcher, live.Release},
	}
}

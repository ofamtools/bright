// Package fable holds the fable template sets.
package fable

import (
	"bright/internal/proto"
	"bright/internal/proto/fable/gfargo"
	"bright/internal/proto/fable/hyper"
	"bright/internal/proto/fable/pageton"
)

func set(skill, label, title, thesis string, build ...func() proto.Component) proto.Set {
	return proto.Set{
		ModelID: "fable", ModelLabel: "Fable 5.2",
		SkillID: skill, SkillLabel: label,
		Title: title, Thesis: thesis, New: build,
	}
}

// Sets returns one set per design skill.
func Sets() []proto.Set {
	return []proto.Set{agentSet(), gfargo.Set(), hyper.Set(), pageton.Set()}
}

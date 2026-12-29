// Package sonnet holds the sonnet template sets, one package per design skill.
package sonnet

import (
	"bright/internal/proto"
	"bright/internal/proto/sonnet/gfargo"
	"bright/internal/proto/sonnet/hyper"
	"bright/internal/proto/sonnet/pageton"
)

// Sets returns one set per design skill.
func Sets() []proto.Set {
	return []proto.Set{gfargo.Set(), hyper.Set(), pageton.Set()}
}

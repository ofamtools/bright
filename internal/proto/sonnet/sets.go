// Package sonnet holds the sonnet template sets, one package per design skill.
package sonnet

import (
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/sonnet/gfargo"
	"ofam.dev/mabuchii/internal/proto/sonnet/hyper"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton"
)

// Sets returns one set per design skill.
func Sets() []proto.Set {
	return []proto.Set{gfargo.Set(), hyper.Set(), pageton.Set()}
}

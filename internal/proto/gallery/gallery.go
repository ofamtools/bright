// Package gallery joins every model's template sets for the Prototypes page.
package gallery

import (
	"slices"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/astra"
	"ofam.dev/mabuchii/internal/proto/fable"
	"ofam.dev/mabuchii/internal/proto/neon"
	"ofam.dev/mabuchii/internal/proto/opus"
	"ofam.dev/mabuchii/internal/proto/sonnet"
)

// All returns the Work pages section, then every set in model tab order.
func All() []proto.Set {
	return slices.Concat(fable.WorkSets(), neon.Sets(), astra.Sets(), opus.Sets(), fable.Sets(), sonnet.Sets())
}

// New returns the complete gallery behind the narrow 5-method proto.Gallery facade.
func New() proto.Gallery {
	return proto.NewLauncher(All())
}

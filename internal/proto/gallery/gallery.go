// Package gallery joins every model's template sets for the Prototypes page.
package gallery

import (
	"slices"

	"bright/internal/proto"
	"bright/internal/proto/astra"
	"bright/internal/proto/fable"
	"bright/internal/proto/neon"
	"bright/internal/proto/opus"
	"bright/internal/proto/sonnet"
)

// All returns the Work pages section, then every set in model tab order.
func All() []proto.Set {
	return slices.Concat(fable.WorkSets(), neon.Sets(), astra.Sets(), opus.Sets(), fable.Sets(), sonnet.Sets())
}

// New returns the complete gallery behind the narrow 5-method proto.Gallery facade.
func New() proto.Gallery {
	return proto.NewLauncher(All())
}

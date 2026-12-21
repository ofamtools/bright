// Package gallery joins every model's template sets for the Prototypes page.
package gallery

import (
	"slices"

	"bright/internal/proto"
	"bright/internal/proto/astra"
	"bright/internal/proto/fable"
	"bright/internal/proto/neon"
	"bright/internal/proto/opus"
)

// All returns every set in model tab order.
func All() []proto.Set {
	return slices.Concat(neon.Sets(), astra.Sets(), opus.Sets(), fable.Sets())
}

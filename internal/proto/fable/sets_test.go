package fable

import (
	"testing"

	"bright/internal/proto/prototest"
)

// Switch to prototest.CheckComplete when all five sets are finished.
func TestSets(t *testing.T) { prototest.Check(t, Sets()) }

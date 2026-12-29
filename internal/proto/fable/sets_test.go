package fable

import (
	"testing"

	"ofam.dev/mabuchii/internal/proto/prototest"
)

// Switch to prototest.CheckComplete when all five sets are finished.
func TestSets(t *testing.T) { prototest.Check(t, Sets()) }

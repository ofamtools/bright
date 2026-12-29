package astra

import (
	"testing"

	"ofam.dev/mabuchii/internal/proto/prototest"
)

func TestSets(t *testing.T) { prototest.CheckComplete(t, Sets()) }

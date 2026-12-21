package astra

import (
	"testing"

	"bright/internal/proto/prototest"
)

func TestSets(t *testing.T) { prototest.CheckComplete(t, Sets()) }

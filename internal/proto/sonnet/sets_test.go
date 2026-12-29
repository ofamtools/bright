package sonnet

import (
	"testing"

	"bright/internal/proto/prototest"
)

func TestSets(t *testing.T) { prototest.Check(t, Sets()) }

package sonnet

import (
	"testing"

	"ofam.dev/mabuchii/internal/proto/prototest"
)

func TestSets(t *testing.T) { prototest.Check(t, Sets()) }

package pipeline

import (
	"os"
	"testing"

	"ofam.dev/mabuchii/internal/shelltest"
)

func TestMain(m *testing.M) { os.Exit(shelltest.Main(m)) }

package pipeline

import (
	"os"
	"testing"

	"bright/internal/shelltest"
)

func TestMain(m *testing.M) { os.Exit(shelltest.Main(m)) }

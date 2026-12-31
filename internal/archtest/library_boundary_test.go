package archtest

import (
	"os"
	"path/filepath"
	"testing"
)

// Wave 1 extracted packages now live in ofam.dev/* modules; make sure they are not
// accidentally re-duplicated under internal/.
func TestExtractedLibrariesAreNotDuplicatedLocally(t *testing.T) {
	extracted := []string{
		"modal", "structdoc", "textedit",
		"tui/value", "tui/presenter", "tui/views", "tui/renderer", "tui/fb",
		"vt", "runlayer", "pipeline/recover", "gitwork/bisect",
		"sysstats", "daemon/rpcpipe", "shortcuts",
		"audio", "checker", "ghcli", "defs/harnesses", "agenttasks",
	}
	for _, dir := range extracted {
		if _, err := os.Stat(filepath.Join("..", dir)); err == nil {
			t.Errorf("internal/%s was extracted to an ofam.dev/* module and must not be duplicated in Bright", dir)
		}
	}
}

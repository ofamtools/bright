package archtest

import (
	"os"
	"path/filepath"
	"testing"
)

// Extracted packages and files now live in ofam.dev/* modules; make sure they are not
// accidentally re-duplicated under internal/.
func TestExtractedLibrariesAreNotDuplicatedLocally(t *testing.T) {
	extracted := []string{
		"modal", "structdoc", "textedit",
		"tui/value", "tui/presenter", "tui/views", "tui/renderer", "tui/fb",
		"vt", "runlayer", "pipeline/recover", "gitwork/bisect",
		"sysstats", "daemon/rpcpipe", "shortcuts",
		"audio", "checker", "ghcli", "defs/harnesses", "agenttasks",
		"providerusage/enrich.go", "defs/fieldval/value.go", "render/widgets.go",
		"dedup", "motion", "view/nearest", "mdcomp/parse", "brandicon/kitty.go",
		"watch/github/pull.go", "watch/github/detail.go", "web/webauth", "web/webtls",
		"mux/input_box.go", "mux/handoff.go", "mux/status.go", "mux/deliver.go",
		"mux/keyboard.go", "mux/shell_init.go",
		"gitwork/merge_folder.go", "gitwork/bring_in.go", "gitwork/breaking.go",
		"gitwork/checkouts.go", "gitwork/move_on.go", "gitwork/push.go",
		"sysmon", "page/list/columns.go", "page/list/kept.go",
		"page/declarative/heading.go", "page/declarative/lines.go", "page/declarative/screen.go",
	}
	for _, rel := range extracted {
		if _, err := os.Stat(filepath.Join("..", rel)); err == nil {
			t.Errorf("internal/%s was extracted to an ofam.dev/* module and must not be duplicated in Mabuchii", rel)
		}
	}
}

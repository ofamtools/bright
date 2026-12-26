package store

import (
	"context"

	"bright/internal/domain"
)

func systemSourceNoun() domain.NounSchema {
	return domain.NounSchema{
		Kind:        domain.SystemSourceKind,
		LabelProp:   "title",
		Plural:      "System Sources",
		Icon:        "▤",
		Color:       "sky",
		Description: "Tools that add rows to the System page. A command is a list of words; {id} in it is the ID of the row. Bright runs it without a shell.",
		Columns:     []string{"title", "part", "enabled", "list", "everyMinutes"},
		Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "part", Type: domain.PropEnum, Options: []string{domain.PartCPU, domain.PartMemory, domain.PartDisk}, Default: domain.PartDisk, Description: "Where its rows go"},
			{Name: "enabled", Type: domain.PropBool, Default: true},
			{Name: "list", Type: domain.PropJSON, Description: "Answers JSON with every row"},
			{Name: "one", Type: domain.PropJSON, Description: "Answers JSON with one row, measured now. Without it nothing can be freed"},
			{Name: "rowsAt", Label: "Rows At", Type: domain.PropString, Description: "Where the rows are in the answer of list: names with dots between them, [] for each item"},
			{Name: "fields", Type: domain.PropJSON, Description: "Where each fact is in a row: id, name, purpose, paths, bytes, cpu, used, rebuildable (true or false), advice (delete means that it can go), rebuild, note, trims. a|b takes the first that is there, [state=present] only the items that say so"},
			{Name: "free", Type: domain.PropJSON, Description: "Clears a row"},
			{Name: "plan", Type: domain.PropJSON, Description: "Says what trim would remove, and removes nothing"},
			{Name: "planFields", Label: "Plan Fields", Type: domain.PropJSON, Description: "Where paths and bytes are in the answer of plan"},
			{Name: "trim", Type: domain.PropJSON, Description: "Removes only what is too old"},
			{Name: "busy", Type: domain.PropJSON, Description: "By row: programs, separated by commas. While one runs, the row is in use and careful"},
			{Name: "careIf", Label: "Careful If Note Says", Type: domain.PropString, Description: "A row is careful while its note has this word, such as first in: quit the browser first"},
			{Name: "everyMinutes", Label: "Every Minutes", Type: domain.PropInt, Default: 10},
			{Name: "timeoutSeconds", Label: "Time Limit in Seconds", Type: domain.PropInt, Default: 120},
		},
	}
}

func seedSystemSources(ctx context.Context, s *Store) error {
	for id, props := range systemSources() {
		if err := ensure(ctx, s, domain.SystemSourceKind, id, props); err != nil {
			return err
		}
	}
	return nil
}

// BuiltinSystemSource is a source as Bright brings it, whatever the record says now.
func BuiltinSystemSource(id string) (domain.SystemSource, bool) {
	props, ok := systemSources()[id]
	return domain.ParseSystemSource(domain.Record{Kind: domain.SystemSourceKind, ID: id, Props: props}), ok
}

func systemSources() map[string]map[string]any {
	return map[string]map[string]any{"o-df": {
		"title": "o df", "part": domain.PartDisk, "enabled": true,
		"list":   []any{"o-df", "list", "--json"},
		"one":    []any{"o-df", "show", "{id}", "--json"},
		"rowsAt": "[].data",
		"fields": map[string]any{
			"id": "name", "name": "title", "paths": "found[state=present].path", "bytes": "bytes", "used": "last_used",
			"rebuildable": "rebuildable", "advice": "recommend", "rebuild": "rebuild", "note": "notes", "trims": "keep|days",
		},
		"free":       []any{"o-df", "clean", "{id}", "--yes"},
		"plan":       []any{"o-df", "trim", "{id}"},
		"planFields": map[string]any{"paths": "remove[].path", "bytes": "bytes"},
		"trim":       []any{"o-df", "trim", "{id}", "--apply", "--yes"},
		"busy": map[string]any{
			"go-build-cache": "go, compile, link, vet, golangci-lint", "go-tmp": "go, compile, link, vet", "go-mod-cache": "go, compile",
			"cargo-registry": "cargo, rustc", "npm-cache": "npm, npx", "pnpm-store": "pnpm", "yarn-cache": "yarn", "bun-cache": "bun",
			"swiftpm-cache": "swift-build, swift, xcodebuild", "xcode-derived-data": "Xcode, xcodebuild", "homebrew-cache": "brew", "pip-cache": "pip, pip3",
		},
		"careIf": "first", "everyMinutes": 10, "timeoutSeconds": 120,
	}}
}

func systemSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.SystemPageSetting: {
			"title": "System Page", "value": true, "valueType": "bool", "category": "display",
			"description": "Show the System page (what uses the processor, the memory and the disk, and what is safe to stop or free) in the page picker and the page pins, and open it with a click on the meters at the bottom. Off: only the palette and its key open it.",
		},
		domain.SystemSecondsSetting: {
			"title": "System: Measure Every Seconds", "value": 3, "valueType": "int", "category": "display",
			"description": "How often the meters at the bottom and the System page measure. The meters measure while they are shown, the programs only while the page is open.",
		},
		domain.SystemQuietSetting: {
			"title": "System: Quiet for Minutes", "value": 10, "valueType": "int", "category": "display",
			"description": "A place on the disk that was used more recently than this is careful, not safe.",
		},
		domain.SystemLeftoverSetting: {
			"title": "System: Leftover After Minutes", "value": 60, "valueType": "int", "category": "display",
			"description": "A program whose parent is gone is a safe leftover only when it is older than this, seems to do nothing and has nothing open to others.",
		},
		domain.SystemWaitSetting: {
			"title": "System: Wait Seconds for a Stop", "value": 8, "valueType": "int", "category": "display",
			"description": "How long a program has to end after it was asked, before Bright offers to end it by force.",
		},
		domain.SystemKeepSetting: {
			"title": "System: Folders to Keep", "value": "/Volumes/yaba", "valueType": "string", "category": "display",
			"description": "Nothing in these folders is ever offered to be freed, also not through a link. Separated by commas. When it is empty or has something that is no folder, Bright frees nothing at all. /Volumes/yaba is always kept.",
		},
		domain.SystemWaitsSetting: {
			"title": "System: Programs That Wait on Purpose", "value": "sh,bash,zsh,dash,ksh,fish,csh,tcsh,sleep,tail,caffeinate,watch,node,bun,deno,python,ruby,perl,osascript,screen,tmux,ssh,nc", "valueType": "string", "category": "display",
			"description": "A leftover with one of these is careful, never safe: a shell or a script can do nothing and still wait for something. Separated by commas.",
		},
		domain.SystemOwnSetting: {
			"title": "System: Folders of the System", "value": "/System/Library,/usr/libexec,/usr/sbin,/sbin,/Library/Apple,/usr/lib/systemd,/lib/systemd", "valueType": "string", "category": "display",
			"description": "Programs from these folders are a part of the system and are never offered to be stopped. Separated by commas.",
		},
		domain.SystemTempSetting: {
			"title": "System: Folders for Temporary Work", "value": "/tmp,/var/tmp,$TMPDIR,~/.claude/jobs", "valueType": "string", "category": "display",
			"description": "A program that was started from one of these folders and whose parent is gone is a leftover. Separated by commas.",
		},
	}
}

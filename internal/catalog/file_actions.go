package catalog

// fileActions defines first-class catalog actions for `file` and `dir` records
// (tracking, opening in Bright, opening in OS, revealing in Finder/file manager,
// and copying full path, dirname, or basename).
func fileActions() []ActionSpec {
	fileRef := ParamSpec{Name: "id", Type: "ref", TargetKind: "file", AllowNew: true, Description: "Tracked file ID"}
	dirRef := ParamSpec{Name: "id", Type: "ref", TargetKind: "dir", AllowNew: true, Description: "Tracked directory ID"}
	pathOpt := ParamSpec{Name: "path", Type: "file", Description: "Filesystem path (supports ~)"}
	pathReq := ParamSpec{Name: "path", Type: "file", Required: true, Description: "Filesystem path (supports ~)"}
	dirOpt := ParamSpec{Name: "path", Type: "dir", Description: "Filesystem path (supports ~)"}
	dirReq := ParamSpec{Name: "path", Type: "dir", Required: true, Description: "Filesystem path (supports ~)"}
	projOpt := ParamSpec{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project to link"}
	markedOpt := ParamSpec{Name: "marked", Type: "bool", Description: "Optional marked state to store"}
	descOpt := ParamSpec{Name: "description", Type: "string", Description: "Optional note or description"}

	return []ActionSpec{
		{
			ID: "record.read_file", Noun: "record", Verb: "read_file", Tier: "atomic", Mode: "normal",
			DefaultKey: "g .", ShortLabel: "read file", When: "hasPlace",
			Title: "Read file", Description: "Open a window with the whole file of a record: Markdown laid out, JSON as an outline, CSV as a table, code with colours. A folder opens on the Files page. From the command line it says where the file is and what it is.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Noun of the record"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", Description: "The record"},
				{Name: "path", Type: "path", Description: "A path instead of the record's own. With a record it can be relative to its folder"},
				{Name: "property", Type: "string", Description: "Which property holds the path, when the record has several"},
			},
		},
		{
			ID: "file.pick", Noun: "file", Verb: "pick", Tier: "atomic", Mode: "normal",
			DefaultKey: "g /", ShortLabel: "find a file",
			Title: "File picker", Description: "Open the file picker in the window. With kind, id and key, the picked file or folder goes into that property of the record. Without key, the page of the picked file opens.",
			Params: []ParamSpec{
				{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Noun of the record to fill in"},
				{Name: "id", Type: "ref", TargetKindFrom: "kind", AllowNew: true, Description: "The record to fill in"},
				{Name: "key", Type: "string", Description: "Its property that gets the path, such as cwd"},
				{Name: "path", Type: "path", Description: "Where the picker opens"},
			},
		},
		// --- File minor mode (minor.file) ---
		{
			ID: "file.track", Noun: "file", Verb: "track", Tier: "atomic", Mode: "minor.file",
			Title: "Track file", ShortLabel: "track file",
			Description: "Save or update a filesystem file as a tracked file record in Bright with full path, dirname, basename, extension, size, and optional mark state.",
			Params:      []ParamSpec{pathReq, markedOpt, projOpt, descOpt},
		},
		{
			ID: "file.open_bright", Noun: "file", Verb: "open_bright", Tier: "atomic", Mode: "minor.file",
			DefaultKey: "o", ShortLabel: "open in bright", When: "focusedKind==file",
			Title: "Open file in Bright", Description: "Track the file (if needed) and open its Bright Show page with full path, dirname, basename, live content preview, and links.",
			Params: []ParamSpec{fileRef, pathOpt},
		},
		{
			ID: "file.open_os", Noun: "file", Verb: "open_os", Tier: "atomic", Mode: "minor.file",
			DefaultKey: "O", ShortLabel: "open in OS", When: "focusedKind==file",
			Title: "Open file in OS", Description: "Open the file with the operating system default application (open / xdg-open).",
			Params: []ParamSpec{fileRef, pathOpt},
		},
		{
			ID: "file.reveal", Noun: "file", Verb: "reveal", Tier: "atomic", Mode: "minor.file",
			DefaultKey: "r", ShortLabel: "reveal in OS", When: "focusedKind==file",
			Title: "Reveal file in OS", Description: "Reveal and select the file in Finder (macOS open -R) or open its folder in the OS file manager.",
			Params: []ParamSpec{fileRef, pathOpt},
		},
		{
			ID: "file.copy_path", Noun: "file", Verb: "copy_path", Tier: "atomic", Mode: "minor.file",
			DefaultKey: "Y", ShortLabel: "copy full path", When: "focusedKind==file",
			Title: "Copy file full path", Description: "Copy the file's canonical full path to the system clipboard.",
			Params: []ParamSpec{fileRef, pathOpt},
		},
		{
			ID: "file.copy_dirname", Noun: "file", Verb: "copy_dirname", Tier: "atomic", Mode: "minor.file",
			DefaultKey: "D", ShortLabel: "copy dirname", When: "focusedKind==file",
			Title: "Copy file dirname", Description: "Copy the file's parent directory path (dirname) to the system clipboard.",
			Params: []ParamSpec{fileRef, pathOpt},
		},
		{
			ID: "file.copy_basename", Noun: "file", Verb: "copy_basename", Tier: "atomic", Mode: "minor.file",
			DefaultKey: "B", ShortLabel: "copy basename", When: "focusedKind==file",
			Title: "Copy file basename", Description: "Copy the file's filename (basename) to the system clipboard.",
			Params: []ParamSpec{fileRef, pathOpt},
		},

		// --- Directory minor mode (minor.dir) ---
		{
			ID: "dir.track", Noun: "dir", Verb: "track", Tier: "atomic", Mode: "minor.dir",
			Title: "Track directory", ShortLabel: "track dir",
			Description: "Save or update a filesystem directory as a tracked dir record in Bright with full path, dirname, basename, and optional mark state.",
			Params:      []ParamSpec{dirReq, markedOpt, projOpt, descOpt},
		},
		{
			ID: "dir.open_bright", Noun: "dir", Verb: "open_bright", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "o", ShortLabel: "open in bright", When: "focusedKind==dir",
			Title: "Open directory in Bright", Description: "Track the directory (if needed) and open its Bright Show page with full path, dirname, basename, tracked files, and links.",
			Params: []ParamSpec{dirRef, dirOpt},
		},
		{
			ID: "dir.open_files", Noun: "dir", Verb: "open_files", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "f", ShortLabel: "open in Files", When: "focusedKind==dir",
			Title: "Open directory in Files page", Description: "Navigate the Bright Files page directly to this directory.",
			Params: []ParamSpec{dirRef, dirOpt},
		},
		{
			ID: "dir.open_os", Noun: "dir", Verb: "open_os", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "O", ShortLabel: "open in OS", When: "focusedKind==dir",
			Title: "Open directory in OS", Description: "Open the directory in Finder or the operating system file manager (open / xdg-open).",
			Params: []ParamSpec{dirRef, dirOpt},
		},
		{
			ID: "dir.reveal", Noun: "dir", Verb: "reveal", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "r", ShortLabel: "reveal in OS", When: "focusedKind==dir",
			Title: "Reveal directory in OS", Description: "Reveal and select the directory in Finder (macOS open -R) or open its parent in the OS file manager.",
			Params: []ParamSpec{dirRef, dirOpt},
		},
		{
			ID: "dir.copy_path", Noun: "dir", Verb: "copy_path", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "Y", ShortLabel: "copy full path", When: "focusedKind==dir",
			Title: "Copy directory full path", Description: "Copy the directory's canonical full path to the system clipboard.",
			Params: []ParamSpec{dirRef, dirOpt},
		},
		{
			ID: "dir.copy_dirname", Noun: "dir", Verb: "copy_dirname", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "D", ShortLabel: "copy dirname", When: "focusedKind==dir",
			Title: "Copy directory dirname", Description: "Copy the directory's parent directory path (dirname) to the system clipboard.",
			Params: []ParamSpec{dirRef, dirOpt},
		},
		{
			ID: "dir.copy_basename", Noun: "dir", Verb: "copy_basename", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "B", ShortLabel: "copy basename", When: "focusedKind==dir",
			Title: "Copy directory basename", Description: "Copy the directory's folder name (basename) to the system clipboard.",
			Params: []ParamSpec{dirRef, dirOpt},
		},
	}
}

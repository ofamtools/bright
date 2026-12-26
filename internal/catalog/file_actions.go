package catalog

// fileActions defines first-class catalog actions for `file` and `dir` records
// (tracking, opening in Bright, opening in OS, revealing in Finder/file manager,
// and copying full path, dirname, or basename).
func fileActions() []ActionSpec {
	fileRef := ParamSpec{Name: "id", Type: "ref", TargetKind: "file", AllowNew: true, Description: "Tracked file ID"}
	dirRef := ParamSpec{Name: "id", Type: "ref", TargetKind: "dir", AllowNew: true, Description: "Tracked directory ID"}
	pathOpt := ParamSpec{Name: "path", Type: "string", Description: "Filesystem path (supports ~)"}
	pathReq := ParamSpec{Name: "path", Type: "string", Required: true, Description: "Filesystem path (supports ~)"}
	projOpt := ParamSpec{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional project to link"}
	markedOpt := ParamSpec{Name: "marked", Type: "bool", Description: "Optional marked state to store"}
	descOpt := ParamSpec{Name: "description", Type: "string", Description: "Optional note or description"}

	return []ActionSpec{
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
			Params:      []ParamSpec{pathReq, markedOpt, projOpt, descOpt},
		},
		{
			ID: "dir.open_bright", Noun: "dir", Verb: "open_bright", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "o", ShortLabel: "open in bright", When: "focusedKind==dir",
			Title: "Open directory in Bright", Description: "Track the directory (if needed) and open its Bright Show page with full path, dirname, basename, tracked files, and links.",
			Params: []ParamSpec{dirRef, pathOpt},
		},
		{
			ID: "dir.open_files", Noun: "dir", Verb: "open_files", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "f", ShortLabel: "open in Files", When: "focusedKind==dir",
			Title: "Open directory in Files page", Description: "Navigate the Bright Files page directly to this directory.",
			Params: []ParamSpec{dirRef, pathOpt},
		},
		{
			ID: "dir.open_os", Noun: "dir", Verb: "open_os", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "O", ShortLabel: "open in OS", When: "focusedKind==dir",
			Title: "Open directory in OS", Description: "Open the directory in Finder or the operating system file manager (open / xdg-open).",
			Params: []ParamSpec{dirRef, pathOpt},
		},
		{
			ID: "dir.reveal", Noun: "dir", Verb: "reveal", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "r", ShortLabel: "reveal in OS", When: "focusedKind==dir",
			Title: "Reveal directory in OS", Description: "Reveal and select the directory in Finder (macOS open -R) or open its parent in the OS file manager.",
			Params: []ParamSpec{dirRef, pathOpt},
		},
		{
			ID: "dir.copy_path", Noun: "dir", Verb: "copy_path", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "Y", ShortLabel: "copy full path", When: "focusedKind==dir",
			Title: "Copy directory full path", Description: "Copy the directory's canonical full path to the system clipboard.",
			Params: []ParamSpec{dirRef, pathOpt},
		},
		{
			ID: "dir.copy_dirname", Noun: "dir", Verb: "copy_dirname", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "D", ShortLabel: "copy dirname", When: "focusedKind==dir",
			Title: "Copy directory dirname", Description: "Copy the directory's parent directory path (dirname) to the system clipboard.",
			Params: []ParamSpec{dirRef, pathOpt},
		},
		{
			ID: "dir.copy_basename", Noun: "dir", Verb: "copy_basename", Tier: "atomic", Mode: "minor.dir",
			DefaultKey: "B", ShortLabel: "copy basename", When: "focusedKind==dir",
			Title: "Copy directory basename", Description: "Copy the directory's folder name (basename) to the system clipboard.",
			Params: []ParamSpec{dirRef, pathOpt},
		},
	}
}

package catalog

// attachmentActions defines first-class actions for the composable `image`,
// `clipboard`, and `attachment` nouns (composed together with `file` on `attachment`).
func attachmentActions() []ActionSpec {
	recKindOpt := ParamSpec{Name: "kind", Type: "ref", TargetKind: "noun", Description: "Optional source record noun kind"}
	recIDOpt := ParamSpec{Name: "id", Type: "ref", TargetKindFrom: "kind", AllowNew: true, Description: "Optional source record ID"}
	pathOpt := ParamSpec{Name: "path", Type: "file", Description: "Filesystem path (supports ~)"}
	attRef := ParamSpec{Name: "id", Type: "ref", TargetKind: "attachment", Required: true, Description: "Attachment record ID"}
	attRefOpt := ParamSpec{Name: "id", Type: "ref", TargetKind: "attachment", AllowNew: true, Description: "Attachment record ID"}

	return []ActionSpec{
		// --- Image minor mode (minor.image) ---
		{
			ID: "image.copy", Noun: "image", Verb: "copy", Tier: "atomic", Mode: "minor.image",
			DefaultKey: "C", ShortLabel: "copy image",
			Title: "Copy image to clipboard", Description: "Copy the image file's binary image data to the OS clipboard so it can be pasted directly into apps.",
			Params: []ParamSpec{recKindOpt, recIDOpt, pathOpt},
		},
		{
			ID: "image.inspect", Noun: "image", Verb: "inspect", Tier: "atomic", Mode: "minor.image",
			DefaultKey: "N", ShortLabel: "inspect image",
			Title: "Inspect image metadata", Description: "Read image dimensions (width x height), format, MIME type, byte size, and SHA-256 from disk and sync onto the record.",
			Params: []ParamSpec{recKindOpt, recIDOpt, pathOpt},
		},
		{
			ID: "image.copy_markdown", Noun: "image", Verb: "copy_markdown", Tier: "atomic", Mode: "minor.image",
			DefaultKey: "P", ShortLabel: "copy md image",
			Title: "Copy Markdown image embed", Description: "Copy a Markdown image embed (![title](path)) for this image to the system clipboard.",
			Params: []ParamSpec{recKindOpt, recIDOpt, pathOpt},
		},

		// --- Clipboard minor mode (minor.clipboard) ---
		{
			ID: "clipboard.copy_content", Noun: "clipboard", Verb: "copy_content", Tier: "atomic", Mode: "minor.clipboard",
			DefaultKey: "c", ShortLabel: "copy content",
			Title: "Copy content to clipboard", Description: "Copy the record's actual image data, text file contents, or text content property to the OS clipboard.",
			Params: []ParamSpec{recKindOpt, recIDOpt, pathOpt},
		},
		{
			ID: "clipboard.capture", Surface: WindowOnly, Noun: "clipboard", Verb: "capture", Tier: "atomic", Mode: "minor.clipboard",
			DefaultKey: "v", ShortLabel: "capture clipboard",
			Title: "Capture OS clipboard", Description: "Capture the current system clipboard (image, file, or text) into Bright as an attachment record.",
		},

		// --- Attachment minor mode (minor.attachment) ---
		{
			ID: "attachment.copy_mention", Noun: "attachment", Verb: "copy_mention", Tier: "atomic", Mode: "minor.attachment",
			DefaultKey: "a", ShortLabel: "copy @mention",
			Title: "Copy @path mention", Description: "Copy the @<path> attachment mention token to the OS clipboard and store it in the \"@ attachment register.",
			Params: []ParamSpec{attRefOpt, pathOpt},
		},
		{
			ID: "attachment.verify", Noun: "attachment", Verb: "verify", Tier: "atomic", Mode: "minor.attachment",
			DefaultKey: "S", ShortLabel: "verify file",
			Title: "Verify attachment on disk", Description: "Check that the attachment file exists on disk and sync its SHA-256 checksum, byte size, and MIME type.",
			Params: []ParamSpec{attRefOpt, pathOpt},
		},
		{
			ID: "attachment.link_task", Noun: "attachment", Verb: "link_task", Tier: "atomic", Mode: "minor.attachment",
			DefaultKey: "A", ShortLabel: "link task",
			Title: "Link attachment to task", Description: "Link this attachment to a task (updates taskId and adds a has_attachment relation).",
			Params: []ParamSpec{
				attRef,
				{Name: "taskId", Type: "ref", TargetKind: "task", Required: true, Description: "Task ID to link"},
			},
		},
		{
			ID: "attachment.link_pane", Noun: "attachment", Verb: "link_pane", Tier: "atomic", Mode: "minor.attachment",
			DefaultKey: "R", ShortLabel: "link pane",
			Title: "Link attachment to pane", Description: "Link this attachment to an agent pane (updates paneId and adds a has_attachment relation).",
			Params: []ParamSpec{
				attRef,
				{Name: "paneId", Type: "ref", TargetKind: "pane", Required: true, Description: "Pane ID to link"},
			},
		},
	}
}

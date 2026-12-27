package catalog

// audioActions expose the Audio/Media Control Center page, Now Playing media controls,
// output/input device & volume/mute management, and Phase-1 Dictation with routing & bank.
func audioActions() []ActionSpec {
	return []ActionSpec{
		{
			ID: "ui.page.audio", Surface: WindowOnly, Noun: "ui", Verb: "page_audio", Tier: "atomic", Mode: "normal", DefaultKey: "g &",
			Title: "Open Audio & Media Control Center", ShortLabel: "audio",
			Description: "Open the Audio & Media Control Center page: Now Playing apps, output/input devices, volume/mute controls, and the Dictation History Bank.",
			Params: []ParamSpec{
				{Name: "part", Type: "string", Enum: []string{"media", "output", "input", "bank"}, Description: "Optional section to focus on arrival"},
			},
		},
		{
			ID: "audio.status", Noun: "audio", Verb: "status", Tier: "atomic", Mode: "normal",
			Title: "Show audio, media and dictation status", ShortLabel: "audio status",
			Description: "Inspect Now Playing media apps, output/input audio devices, volume/mute levels, and local dictation backend readiness.",
		},
		{
			ID: "audio.devices", Noun: "audio", Verb: "devices", Tier: "atomic", Mode: "normal",
			Title: "List audio devices", ShortLabel: "audio devices",
			Description: "List system output and/or input audio devices with active default indicators.",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Enum: []string{"all", "output", "input"}, Default: "all", Description: "Filter by output, input, or all devices"},
			},
		},
		{
			ID: "audio.set_output", Noun: "audio", Verb: "set_output", Tier: "atomic", Mode: "normal",
			Title: "Switch active output audio device", ShortLabel: "set output",
			Description: "Switch the active system audio output device by name.",
			Params: []ParamSpec{
				{Name: "device", Type: "string", Required: true, Description: "Name of the output audio device"},
			},
		},
		{
			ID: "audio.set_input", Noun: "audio", Verb: "set_input", Tier: "atomic", Mode: "normal",
			Title: "Switch active input audio device", ShortLabel: "set input",
			Description: "Switch the active system microphone / input audio device by name.",
			Params: []ParamSpec{
				{Name: "device", Type: "string", Required: true, Description: "Name of the input audio device"},
			},
		},
		{
			ID: "audio.volume", Noun: "audio", Verb: "volume", Tier: "atomic", Mode: "normal",
			Title: "Set or adjust audio volume", ShortLabel: "volume",
			Description: "Set an explicit volume (0-100) or step relative volume (delta) for output or input audio.",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Enum: []string{"output", "input"}, Default: "output", Description: "Target output or input volume"},
				{Name: "level", Type: "int", Description: "Absolute volume percentage (0-100)"},
				{Name: "delta", Type: "int", Description: "Relative volume adjustment (e.g. 5 or -5)"},
			},
		},
		{
			ID: "audio.mute", Noun: "audio", Verb: "mute", Tier: "atomic", Mode: "normal",
			Title: "Toggle or set audio mute", ShortLabel: "mute",
			Description: "Toggle, mute, or unmute system output speakers or input microphone.",
			Params: []ParamSpec{
				{Name: "kind", Type: "string", Enum: []string{"output", "input"}, Default: "output", Description: "Target output or input"},
				{Name: "state", Type: "string", Enum: []string{"toggle", "on", "off"}, Default: "toggle", Description: "Mute operation: toggle, on, or off"},
			},
		},
		{
			ID: "media.list", Noun: "media", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List active media apps", ShortLabel: "media apps",
			Description: "Show what apps are currently playing or paused with track, artist, album, and playback state.",
		},
		{
			ID: "media.control", Noun: "media", Verb: "control", Tier: "atomic", Mode: "normal",
			Title: "Control media playback", ShortLabel: "media control",
			Description: "Send play/pause, play, pause, next, previous, or stop to the active or named media application.",
			Params: []ParamSpec{
				{Name: "action", Type: "string", Required: true, Enum: []string{"play_pause", "play", "pause", "next", "prev", "stop"}, Default: "play_pause", Description: "Playback command"},
				{Name: "app", Type: "string", Description: "Optional media app name (e.g. Music, Spotify, VLC, QuickTime Player)"},
			},
		},
		{
			ID: "dictation.open", Surface: WindowWithBackendFallback, Noun: "dictation", Verb: "open", Tier: "atomic", Mode: "normal", DefaultKey: "g '",
			Title: "Open dictation modal", ShortLabel: "dictate",
			Description: "Invoke Phase-1 built-in dictation from anywhere in Bright, with routing to the focused element, active/target agent pane, or the Dictation History Bank.",
			Params: []ParamSpec{
				{Name: "route", Type: "string", Enum: []string{"focused", "pane", "bank"}, Description: "Initial destination route"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Optional target agent pane when routing to a pane"},
				{Name: "device", Type: "string", Description: "Optional input device name"},
				{Name: "autostart", Type: "bool", Description: "Start recording immediately upon opening"},
			},
		},
		{
			ID: "dictation.status", Noun: "dictation", Verb: "status", Tier: "atomic", Mode: "normal",
			Title: "Show dictation backend readiness", ShortLabel: "dictation status",
			Description: "Detect local audio recording and speech-to-text backends and show setup guidance if anything is missing.",
		},
		{
			ID: "dictation.list", Noun: "dictation", Verb: "list", Tier: "atomic", Mode: "normal",
			Title: "List saved dictations", ShortLabel: "dictation bank",
			Description: "List saved dictation transcripts from the Dictation History Bank.",
			Params: []ParamSpec{
				{Name: "search", Type: "string", Description: "Filter dictations by transcript, title, or device"},
				{Name: "limit", Type: "int", Default: 30, Description: "Maximum number of dictations to return"},
			},
		},
		{
			ID: "dictation.save", Noun: "dictation", Verb: "save", Tier: "atomic", Mode: "normal",
			Title: "Save dictation to bank", ShortLabel: "save dictation",
			Description: "Persist a dictation transcript as a first-class dictation record in the Dictation History Bank.",
			Params: []ParamSpec{
				{Name: "transcript", Type: "string", Required: true, Description: "Transcribed dictation text"},
				{Name: "title", Type: "string", Description: "Optional short title (auto-derived from transcript if omitted)"},
				{Name: "route", Type: "string", Enum: []string{"bank", "focused", "pane"}, Default: "bank", Description: "Destination route"},
				{Name: "targetLabel", Type: "string", Description: "Human-readable routing target label"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Target agent pane, if routed to a pane"},
				{Name: "taskId", Type: "ref", TargetKind: "task", Description: "Optional linked task"},
				{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Optional linked project"},
				{Name: "device", Type: "string", Description: "Input device used"},
				{Name: "backend", Type: "string", Description: "STT backend used"},
				{Name: "durationSec", Type: "int", Description: "Recording duration in seconds"},
				{Name: "audioPath", Type: "file", Description: "Optional saved audio clip path"},
			},
		},
		{
			ID: "dictation.route", Noun: "dictation", Verb: "route", Tier: "atomic", Mode: "normal",
			Title: "Route dictation to target", ShortLabel: "route dictation",
			Description: "Route a saved dictation record or transcript to the focused element, an agent pane, the clipboard, or the Dictation Bank.",
			Params: []ParamSpec{
				{Name: "id", Type: "ref", TargetKind: "dictation", Description: "Saved dictation record to route"},
				{Name: "transcript", Type: "string", Description: "Direct transcript text (used if id is omitted)"},
				{Name: "route", Type: "string", Enum: []string{"focused", "pane", "bank", "clipboard"}, Default: "bank", Description: "Target destination"},
				{Name: "paneId", Type: "ref", TargetKind: "pane", Description: "Target agent pane when route is pane"},
			},
		},
		{
			ID: "dictation.transcribe", Noun: "dictation", Verb: "transcribe", Tier: "atomic", Mode: "normal",
			Title: "Transcribe audio file", ShortLabel: "transcribe audio",
			Description: "Transcribe an audio file using the configured local or API speech-to-text backend and optionally save it to the Dictation Bank.",
			Params: []ParamSpec{
				{Name: "path", Type: "file", Required: true, Description: "Path to the audio file to transcribe"},
				{Name: "backend", Type: "string", Enum: []string{"auto", "mlx_whisper", "whisper-cli", "whisper", "elevenlabs", "openai"}, Description: "Optional STT backend override"},
				{Name: "model", Type: "string", Description: "Optional model name or ggml path override"},
				{Name: "save", Type: "bool", Default: true, Description: "Save the resulting transcript to the Dictation History Bank"},
			},
		},
	}
}

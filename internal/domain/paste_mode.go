package domain

// PasteModeSetting enables first-class visible Vim-style mode:paste (status/modal
// badge, Facts/MinorModes visibility, Esc exit, and manual toggle via ui.paste_mode.toggle).
// Turning it off falls back to legacy invisible bracketed-paste buffering.
const PasteModeSetting = "ui.paste_mode"

// PasteTimeoutSetting is the safety expiry in milliseconds for bracketed paste
// (default 2000; 0 disables). Applies only to bracketed paste, never manual paste mode.
const PasteTimeoutSetting = "ui.paste_timeout_ms"

// PasteModeID is the first-class mode record ID for Vim-style paste mode.
const PasteModeID = "paste"

// DefaultPasteTimeoutMS is the fallback safety timeout for bracketed paste.
const DefaultPasteTimeoutMS = 2000

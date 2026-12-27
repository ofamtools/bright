package domain

// MuxLeaderSetting is the setting ID for the live PTY passthrough leader key
// (default "ctrl+a"; options: ctrl+a, ctrl+b, ctrl+g, ctrl+space).
const (
	MuxLeaderSetting = "mux.leader"
	DefaultMuxLeader = "ctrl+a"
)

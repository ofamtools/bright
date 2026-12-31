package domain

const (
	// HooksSessionStartAutoPrimeSetting enables automatic mabu prime + project context
	// injection from SessionStart agent hooks inside Mabuchii panes.
	HooksSessionStartAutoPrimeSetting = "hooks.session_start_auto_prime"

	// HooksSessionStartPrimeMaxBytesSetting bounds the byte size of SessionStart
	// auto-injected prime context so startup stays fast and bounded.
	HooksSessionStartPrimeMaxBytesSetting = "hooks.session_start_prime_max_bytes"

	// DefaultSessionStartPrimeMaxBytes is the fallback byte cap for SessionStart prime injection.
	DefaultSessionStartPrimeMaxBytes = 8192
)

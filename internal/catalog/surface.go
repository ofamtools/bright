package catalog

import "fmt"

// Surface says where an action runs. It is one closed choice, so there is no way to write down
// that an action falls back to the backend without also asking the window first.
type Surface uint8

const (
	// BackendOnly runs in the daemon or the CLI, and in a window without asking it.
	BackendOnly Surface = iota
	// WindowOnly belongs to an open window. Without one it only says what a window would do.
	WindowOnly
	// WindowWithBackendFallback asks the window if there is one, and else runs in the backend.
	WindowWithBackendFallback
)

var surfaceNames = [...]string{BackendOnly: "backend", WindowOnly: "window", WindowWithBackendFallback: "window_or_backend"}

func (s Surface) valid() bool { return int(s) < len(surfaceNames) }

func (s Surface) String() string {
	if !s.valid() {
		return fmt.Sprintf("surface(%d)", uint8(s))
	}
	return surfaceNames[s]
}

// MarshalText refuses a value outside of the three.
func (s Surface) MarshalText() ([]byte, error) {
	if !s.valid() {
		return nil, fmt.Errorf("unknown surface %d", uint8(s))
	}
	return []byte(surfaceNames[s]), nil
}

// UnmarshalText takes the names that MarshalText writes, and nothing else.
func (s *Surface) UnmarshalText(text []byte) error {
	for i, name := range surfaceNames {
		if name == string(text) {
			*s = Surface(i)
			return nil
		}
	}
	return fmt.Errorf("unknown surface %q", text)
}

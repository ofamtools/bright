package page

import "ofam.dev/mabuchii/internal/domain"

// ShowSystem hands over what uses the computer now, or why it could not be read.
type ShowSystem struct {
	View domain.SystemView
	Err  error
}

// ShowSystemPart opens one part of the System page: cpu, memory or disk.
type ShowSystemPart struct{ Part string }

func (ShowSystem) intent()     {}
func (ShowSystemPart) intent() {}

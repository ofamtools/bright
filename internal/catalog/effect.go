package catalog

import "fmt"

// ActionEffect declares the capability boundary of an ActionSpec as data so
// security policies (such as HTTP action gating) derive directly from the
// catalog instead of hardcoded per-action name lists in Go.
type ActionEffect string

const (
	// EffectRead inspects state without mutating records or running external processes.
	EffectRead ActionEffect = "read"
	// EffectWrite mutates store records or internal state without host/process execution.
	EffectWrite ActionEffect = "write"
	// EffectExec spawns processes/panes, runs commands/scripts/pipelines/tools,
	// writes or opens host files/OS apps, sends agent/external messages, or mutates
	// git, service, release, queue, or system state.
	EffectExec ActionEffect = "exec"
	// EffectUI affects only local window/UI presentation state.
	EffectUI ActionEffect = "ui"
)

// Valid reports whether e is omitted (empty) or one of the closed ActionEffect values.
func (e ActionEffect) Valid() bool {
	switch e {
	case "", EffectRead, EffectWrite, EffectExec, EffectUI:
		return true
	default:
		return false
	}
}

// UnmarshalText rejects unknown effect tags during strict JSON decoding.
func (e *ActionEffect) UnmarshalText(text []byte) error {
	v := ActionEffect(text)
	if !v.Valid() {
		return fmt.Errorf("unknown action effect %q", text)
	}
	*e = v
	return nil
}

// EffectiveEffect returns the action's declared Effect, or a safe inferred default
// when omitted: Launch and Sends actions default to EffectExec, WindowOnly actions
// default to EffectUI, and all other backend actions default to EffectWrite.
func (a ActionSpec) EffectiveEffect() ActionEffect {
	if a.Effect != "" {
		return a.Effect
	}
	if a.Launch != "" || a.Sends {
		return EffectExec
	}
	if a.Surface == WindowOnly {
		return EffectUI
	}
	return EffectWrite
}

// IsExec reports whether the action requires exec capability under security policy.
func (a ActionSpec) IsExec() bool {
	return a.EffectiveEffect() == EffectExec
}

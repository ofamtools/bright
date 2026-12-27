package fieldval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Surface names the closed execution surface of an action.
type Surface uint8

const (
	BackendOnly Surface = iota
	WindowOnly
	WindowWithBackendFallback
)

var surfaceNames = [...]string{BackendOnly: "backend", WindowOnly: "window", WindowWithBackendFallback: "window_or_backend"}

func (s Surface) Valid() bool { return int(s) < len(surfaceNames) }
func (s Surface) String() string {
	if !s.Valid() {
		return fmt.Sprintf("surface(%d)", uint8(s))
	}
	return surfaceNames[s]
}
func (s Surface) MarshalText() ([]byte, error) {
	if !s.Valid() {
		return nil, fmt.Errorf("unknown surface %d", uint8(s))
	}
	return []byte(surfaceNames[s]), nil
}
func (s *Surface) UnmarshalText(text []byte) error {
	for i, name := range surfaceNames {
		if name == string(text) {
			*s = Surface(i)
			return nil
		}
	}
	return fmt.Errorf("unknown surface %q", text)
}

// Problem reports a decode or cross-reference issue found during Load.
type Problem struct {
	File    string `json:"file,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	Line    int    `json:"line,omitempty"`
	Refused bool   `json:"refused"`
}

// DecodeStrict strictly decodes JSON into T, rejecting unknown fields and trailing data.
func DecodeStrict[T any](file string, raw []byte) (T, []Problem) {
	var out T
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, []Problem{decodeProblem(file, raw, err)}
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return out, []Problem{{File: file, Line: lineAtOffset(raw, dec.InputOffset()), Message: "unexpected trailing JSON data", Refused: true}}
	}
	return out, nil
}

func decodeProblem(file string, raw []byte, err error) Problem {
	line := 0
	var syn *json.SyntaxError
	var ut *json.UnmarshalTypeError
	if errors.As(err, &syn) {
		line = lineAtOffset(raw, syn.Offset)
	} else if errors.As(err, &ut) {
		line = lineAtOffset(raw, ut.Offset)
	}
	return Problem{File: file, Line: line, Message: err.Error(), Refused: true}
}

func lineAtOffset(raw []byte, offset int64) int {
	if offset <= 0 {
		return 1
	}
	return 1 + bytes.Count(raw[:min(int(offset), len(raw))], []byte("\n"))
}

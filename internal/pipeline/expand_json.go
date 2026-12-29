package pipeline

import (
	"encoding/json"
	"strings"
)

// parseJSONOutput decodes a JSON object or array from step output, tolerating leading
// diagnostic or stderr lines before a trailing JSON block (e.g. scripts combining stderr
// warnings ahead of a final `{"commit": "..."}` payload).
func parseJSONOutput(trimmed string) (any, bool) {
	if trimmed == "" {
		return nil, false
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var decoded any
		if err := json.Unmarshal([]byte(trimmed), &decoded); err == nil {
			return decoded, true
		}
	}
	for i := len(trimmed) - 1; i >= 0; i-- {
		if trimmed[i] != '\n' || i+1 >= len(trimmed) {
			continue
		}
		c := trimmed[i+1]
		if c != '{' && c != '[' {
			continue
		}
		var decoded any
		if err := json.Unmarshal([]byte(trimmed[i+1:]), &decoded); err == nil {
			return decoded, true
		}
	}
	return nil, false
}

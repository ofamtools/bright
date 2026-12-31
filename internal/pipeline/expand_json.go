package pipeline

import (
	"encoding/json"
	"strings"
)

// parseJSONOutput decodes a JSON object or array from step output, tolerating leading
// diagnostic or stderr lines before a trailing JSON block (e.g. scripts combining stderr
// warnings ahead of a final `{"commit": "..."}` payload).
func parseJSONOutput(trimmed string) (any, bool) {
	var decoded any
	ok := DecodeOutput(trimmed, &decoded)
	return decoded, ok
}

// DecodeOutput reads the final JSON result, ignoring any diagnostics before it.
func DecodeOutput(output string, into any) bool {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), into); err == nil {
			return true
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
		if err := json.Unmarshal([]byte(trimmed[i+1:]), into); err == nil {
			return true
		}
	}
	return false
}

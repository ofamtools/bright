package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
)

// ParseTypedCLIArgs separates ergonomic `key=value` (string) and `key:=<json>`
// (typed JSON) arguments from plain positional arguments.
//
// Rules:
//   - `key=value` stores the raw string value (splitting only on the first `=`).
//   - `key:=<json>` parses `<json>` with encoding/json (arrays, numbers, bools,
//     objects, strings, and `null` -> nil), returning an error naming the key
//     when `<json>` is empty or malformed.
//   - Tokens after `--` are always preserved verbatim as positional arguments.
//   - Tokens whose prefix before `=` / `:=` is not a valid property key (such as
//     `--flag=val`, URLs, paths, or free-text sentences containing spaces) are
//     preserved as positional arguments.
func ParseTypedCLIArgs(args []string) (props map[string]any, positional []string, err error) {
	props = map[string]any{}
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		key, val, ok, parseErr := parseTypedArgToken(tok)
		if parseErr != nil {
			return nil, nil, parseErr
		}
		if ok {
			props[key] = val
		} else {
			positional = append(positional, tok)
		}
	}
	return props, positional, nil
}

func parseTypedArgToken(tok string) (key string, val any, ok bool, err error) {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return "", nil, false, nil
	}
	isJSON := tok[eq-1] == ':'
	if isJSON {
		key = tok[:eq-1]
	} else {
		key = tok[:eq]
	}
	if !isValidTypedArgKey(key) {
		return "", nil, false, nil
	}
	raw := tok[eq+1:]
	if !isJSON {
		return key, raw, true, nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, false, fmt.Errorf("invalid JSON for key %q: empty value", key)
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return "", nil, false, fmt.Errorf("invalid JSON for key %q: %w", key, err)
	}
	return key, parsed, true, nil
}

func isValidTypedArgKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if i == 0 {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_') {
				return false
			}
			continue
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func parsePropsObject(raw any) (map[string]any, error) {
	if raw == nil {
		return map[string]any{}, nil
	}
	switch v := raw.(type) {
	case map[string]any:
		return maps.Clone(v), nil
	case string:
		props := map[string]any{}
		if err := json.Unmarshal([]byte(v), &props); err != nil || props == nil {
			return nil, fmt.Errorf("--props requires an object")
		}
		return props, nil
	default:
		props := map[string]any{}
		if err := json.Unmarshal([]byte(fmt.Sprint(v)), &props); err != nil || props == nil {
			return nil, fmt.Errorf("--props requires an object")
		}
		return props, nil
	}
}

func mergeMCPArgs(dst, src map[string]any) {
	for k, v := range src {
		if k == "props" {
			if dstProps, ok := dst["props"].(map[string]any); ok {
				if srcProps, ok := v.(map[string]any); ok {
					merged := maps.Clone(dstProps)
					maps.Copy(merged, srcProps)
					dst["props"] = merged
					continue
				}
			}
		}
		dst[k] = v
	}
}

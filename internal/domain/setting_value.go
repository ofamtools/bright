package domain

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// SettingBool reads the "value" property of a setting record as a bool,
// returning fallback when missing, nil, empty, or unparseable.
func SettingBool(rec Record, fallback bool) bool {
	v, ok := rec.Prop("value")
	if !ok || v == nil {
		return fallback
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "1", "yes", "on":
			return true
		case "false", "0", "no", "off":
			return false
		default:
			return fallback
		}
	case int:
		return t != 0
	case int8:
		return t != 0
	case int16:
		return t != 0
	case int32:
		return t != 0
	case int64:
		return t != 0
	case uint:
		return t != 0
	case uint8:
		return t != 0
	case uint16:
		return t != 0
	case uint32:
		return t != 0
	case uint64:
		return t != 0
	case float32:
		f := float64(t)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fallback
		}
		return t != 0
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fallback
		}
		return t != 0
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n != 0
		}
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f != 0
		}
		return fallback
	default:
		return fallback
	}
}

// SettingInt reads the "value" property of a setting record as an int,
// returning fallback when missing, nil, empty, or unparseable.
func SettingInt(rec Record, fallback int) int {
	v, ok := rec.Prop("value")
	if !ok || v == nil {
		return fallback
	}
	switch t := v.(type) {
	case int:
		return t
	case int8:
		return int(t)
	case int16:
		return int(t)
	case int32:
		return int(t)
	case int64:
		return int(t)
	case uint:
		return int(t)
	case uint8:
		return int(t)
	case uint16:
		return int(t)
	case uint32:
		return int(t)
	case uint64:
		return int(t)
	case float32:
		f := float64(t)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fallback
		}
		return int(t)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fallback
		}
		return int(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return int(n)
		}
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return int(f)
		}
		return fallback
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return fallback
		}
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
		return fallback
	default:
		return fallback
	}
}

// SettingIntClamped reads an integer setting value and clamps it to [minVal, maxVal].
// When maxVal < minVal, only the lower bound minVal is enforced.
func SettingIntClamped(rec Record, fallback, minVal, maxVal int) int {
	v := SettingInt(rec, fallback)
	if v < minVal {
		v = minVal
	}
	if maxVal >= minVal && v > maxVal {
		v = maxVal
	}
	return v
}

// SettingFloat reads the "value" property of a setting record as a float64,
// returning fallback when missing, nil, empty, NaN/Inf, or unparseable.
func SettingFloat(rec Record, fallback float64) float64 {
	v, ok := rec.Prop("value")
	if !ok || v == nil {
		return fallback
	}
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fallback
		}
		return t
	case float32:
		f := float64(t)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fallback
		}
		return f
	case int:
		return float64(t)
	case int8:
		return float64(t)
	case int16:
		return float64(t)
	case int32:
		return float64(t)
	case int64:
		return float64(t)
	case uint:
		return float64(t)
	case uint8:
		return float64(t)
	case uint16:
		return float64(t)
	case uint32:
		return float64(t)
	case uint64:
		return float64(t)
	case json.Number:
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
		return fallback
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return fallback
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f
		}
		return fallback
	default:
		return fallback
	}
}

// SettingString reads the "value" property of a setting record as a trimmed string,
// returning fallback when missing, nil, or whitespace-only.
func SettingString(rec Record, fallback string) string {
	v, ok := rec.Prop("value")
	if !ok || v == nil {
		return fallback
	}
	s := strings.TrimSpace(FormatValue(v))
	if s == "" {
		return fallback
	}
	return s
}

// SettingDurationSec reads a second-valued setting as a non-negative time.Duration,
// falling back to fallbackSec when missing/invalid and clamping negative values to 0.
func SettingDurationSec(rec Record, fallbackSec int) time.Duration {
	sec := SettingInt(rec, fallbackSec)
	if sec < 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

package domain

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func settingRec(val any) Record {
	return Record{Kind: "setting", ID: "test.setting", Props: map[string]any{"value": val}}
}

func TestSettingBool(t *testing.T) {
	tests := []struct {
		name     string
		rec      Record
		fallback bool
		want     bool
	}{
		{"empty record fallback true", Record{}, true, true},
		{"empty record fallback false", Record{}, false, false},
		{"missing value prop", Record{Props: map[string]any{"other": true}}, true, true},
		{"nil value", settingRec(nil), true, true},
		{"bool true", settingRec(true), false, true},
		{"bool false", settingRec(false), true, false},
		{"string true", settingRec("true"), false, true},
		{"string TRUE spaced", settingRec("  TRUE "), false, true},
		{"string 1", settingRec("1"), false, true},
		{"string yes", settingRec("yes"), false, true},
		{"string on", settingRec("ON"), false, true},
		{"string false", settingRec("false"), true, false},
		{"string 0", settingRec("0"), true, false},
		{"string no", settingRec("No"), true, false},
		{"string off", settingRec(" off "), true, false},
		{"string empty falls back", settingRec("   "), true, true},
		{"string garbage falls back", settingRec("maybe"), false, false},
		{"string garbage falls back true", settingRec("maybe"), true, true},
		{"int non-zero", settingRec(3), false, true},
		{"int zero", settingRec(0), true, false},
		{"int64 non-zero", settingRec(int64(-1)), false, true},
		{"int64 zero", settingRec(int64(0)), true, false},
		{"float64 non-zero", settingRec(1.5), false, true},
		{"float64 zero", settingRec(0.0), true, false},
		{"float64 NaN falls back", settingRec(math.NaN()), true, true},
		{"float64 Inf falls back", settingRec(math.Inf(1)), false, false},
		{"json.Number 1", settingRec(json.Number("1")), false, true},
		{"json.Number 0", settingRec(json.Number("0")), true, false},
		{"json.Number 0.5", settingRec(json.Number("0.5")), false, true},
		{"json.Number bad falls back", settingRec(json.Number("bad")), true, true},
		{"unsupported type falls back", settingRec([]string{"true"}), true, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SettingBool(tc.rec, tc.fallback); got != tc.want {
				t.Fatalf("SettingBool(%#v, %v) = %v, want %v", tc.rec.Props, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestSettingInt(t *testing.T) {
	tests := []struct {
		name     string
		rec      Record
		fallback int
		want     int
	}{
		{"empty record", Record{}, 42, 42},
		{"nil value", settingRec(nil), 42, 42},
		{"int positive", settingRec(7), 42, 7},
		{"int zero does not fallback", settingRec(0), 42, 0},
		{"int negative", settingRec(-3), 42, -3},
		{"int64", settingRec(int64(99)), 42, 99},
		{"float64", settingRec(float64(15)), 42, 15},
		{"float64 zero", settingRec(float64(0)), 42, 0},
		{"float64 NaN", settingRec(math.NaN()), 42, 42},
		{"float64 Inf", settingRec(math.Inf(-1)), 42, 42},
		{"json.Number int", settingRec(json.Number("120")), 42, 120},
		{"json.Number zero", settingRec(json.Number("0")), 42, 0},
		{"json.Number float", settingRec(json.Number("12.9")), 42, 12},
		{"json.Number invalid", settingRec(json.Number("nope")), 42, 42},
		{"string int", settingRec(" 25 "), 42, 25},
		{"string zero", settingRec("0"), 42, 0},
		{"string negative", settingRec("-5"), 42, -5},
		{"string empty", settingRec("  "), 42, 42},
		{"string invalid", settingRec("abc"), 42, 42},
		{"bool unsupported", settingRec(true), 42, 42},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SettingInt(tc.rec, tc.fallback); got != tc.want {
				t.Fatalf("SettingInt(%#v, %d) = %d, want %d", tc.rec.Props, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestSettingIntClamped(t *testing.T) {
	if got := SettingIntClamped(settingRec(-5), 10, 0, 100); got != 0 {
		t.Fatalf("below min: got %d, want 0", got)
	}
	if got := SettingIntClamped(settingRec(250), 10, 0, 100); got != 100 {
		t.Fatalf("above max: got %d, want 100", got)
	}
	if got := SettingIntClamped(settingRec(50), 10, 0, 100); got != 50 {
		t.Fatalf("in range: got %d, want 50", got)
	}
	if got := SettingIntClamped(Record{}, 10, 20, 100); got != 20 {
		t.Fatalf("fallback clamped to min: got %d, want 20", got)
	}
	if got := SettingIntClamped(settingRec(500), 10, 1, 0); got != 500 {
		t.Fatalf("unbounded upper (max < min): got %d, want 500", got)
	}
}

func TestSettingFloat(t *testing.T) {
	tests := []struct {
		name     string
		rec      Record
		fallback float64
		want     float64
	}{
		{"empty record", Record{}, 1.5, 1.5},
		{"nil value", settingRec(nil), 1.5, 1.5},
		{"float64", settingRec(2.75), 1.5, 2.75},
		{"float64 zero", settingRec(0.0), 1.5, 0.0},
		{"float64 NaN", settingRec(math.NaN()), 1.5, 1.5},
		{"float64 Inf", settingRec(math.Inf(1)), 1.5, 1.5},
		{"float32", settingRec(float32(0.5)), 1.5, 0.5},
		{"int", settingRec(4), 1.5, 4.0},
		{"int64", settingRec(int64(-2)), 1.5, -2.0},
		{"json.Number", settingRec(json.Number("3.25")), 1.5, 3.25},
		{"json.Number invalid", settingRec(json.Number("x")), 1.5, 1.5},
		{"string float", settingRec(" 0.125 "), 1.5, 0.125},
		{"string zero", settingRec("0"), 1.5, 0.0},
		{"string empty", settingRec(""), 1.5, 1.5},
		{"string invalid", settingRec("nan"), 1.5, 1.5},
		{"string inf", settingRec("Inf"), 1.5, 1.5},
		{"bool unsupported", settingRec(true), 1.5, 1.5},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SettingFloat(tc.rec, tc.fallback); got != tc.want {
				t.Fatalf("SettingFloat(%#v, %v) = %v, want %v", tc.rec.Props, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestSettingString(t *testing.T) {
	tests := []struct {
		name     string
		rec      Record
		fallback string
		want     string
	}{
		{"empty record", Record{}, "auto", "auto"},
		{"nil value", settingRec(nil), "auto", "auto"},
		{"empty string falls back", settingRec(""), "auto", "auto"},
		{"whitespace string falls back", settingRec("  \t\n "), "auto", "auto"},
		{"trimmed string", settingRec("  claude  "), "auto", "claude"},
		{"int formatted", settingRec(42), "auto", "42"},
		{"bool formatted", settingRec(true), "auto", "true"},
		{"json.Number formatted", settingRec(json.Number("90")), "auto", "90"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SettingString(tc.rec, tc.fallback); got != tc.want {
				t.Fatalf("SettingString(%#v, %q) = %q, want %q", tc.rec.Props, tc.fallback, got, tc.want)
			}
		})
	}
}

func TestSettingDurationSec(t *testing.T) {
	if got := SettingDurationSec(Record{}, 30); got != 30*time.Second {
		t.Fatalf("missing: got %v, want 30s", got)
	}
	if got := SettingDurationSec(settingRec("0"), 30); got != 0 {
		t.Fatalf("zero: got %v, want 0", got)
	}
	if got := SettingDurationSec(settingRec(-10), 30); got != 0 {
		t.Fatalf("negative: got %v, want 0", got)
	}
	if got := SettingDurationSec(settingRec(float64(45)), 30); got != 45*time.Second {
		t.Fatalf("float64: got %v, want 45s", got)
	}
	if got := SettingDurationSec(settingRec("bad"), 30); got != 30*time.Second {
		t.Fatalf("invalid: got %v, want 30s", got)
	}
}

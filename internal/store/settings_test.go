package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestStoreSettingGettersNilSafe(t *testing.T) {
	ctx := context.Background()
	var s *Store

	if !s.SettingBool(ctx, "any.bool", true) {
		t.Fatal("nil store SettingBool(true) should return true")
	}
	if s.SettingBool(ctx, "any.bool", false) {
		t.Fatal("nil store SettingBool(false) should return false")
	}
	if !s.SettingOn(ctx, "any.on") {
		t.Fatal("nil store SettingOn should return true")
	}
	if got := s.SettingInt(ctx, "any.int", 42); got != 42 {
		t.Fatalf("nil store SettingInt = %d, want 42", got)
	}
	if got := s.SettingFloat(ctx, "any.float", 2.5); got != 2.5 {
		t.Fatalf("nil store SettingFloat = %v, want 2.5", got)
	}
	if got := s.SettingString(ctx, "any.str", "def"); got != "def" {
		t.Fatalf("nil store SettingString = %q, want %q", got, "def")
	}
	if got := s.SettingDurationSec(ctx, "any.dur", 15); got != 15*time.Second {
		t.Fatalf("nil store SettingDurationSec = %v, want 15s", got)
	}
}

func TestStoreSettingGetters(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	save := func(id string, val any) {
		t.Helper()
		if _, err := s.Upsert(ctx, "setting", id, map[string]any{"value": val}); err != nil {
			t.Fatalf("upsert %s: %v", id, err)
		}
	}

	// Missing keys fall back.
	if !s.SettingBool(ctx, "missing.b", true) || s.SettingBool(ctx, "missing.b", false) {
		t.Fatal("missing bool should use fallback")
	}
	if got := s.SettingInt(ctx, "missing.i", 7); got != 7 {
		t.Fatalf("missing int = %d, want 7", got)
	}
	if got := s.SettingFloat(ctx, "missing.f", 1.25); got != 1.25 {
		t.Fatalf("missing float = %v, want 1.25", got)
	}
	if got := s.SettingString(ctx, "missing.s", "fallback"); got != "fallback" {
		t.Fatalf("missing string = %q, want fallback", got)
	}
	if got := s.SettingDurationSec(ctx, "missing.d", 30); got != 30*time.Second {
		t.Fatalf("missing duration = %v, want 30s", got)
	}

	// Bool values across types.
	save("b.true", true)
	save("b.false", false)
	save("b.str_yes", "yes")
	save("b.str_no", "no")
	save("b.str_empty", "")
	save("b.num_one", 1)
	save("b.num_zero", 0)
	if !s.SettingBool(ctx, "b.true", false) || s.SettingBool(ctx, "b.false", true) {
		t.Fatal("bool native values failed")
	}
	if !s.SettingBool(ctx, "b.str_yes", false) || s.SettingBool(ctx, "b.str_no", true) {
		t.Fatal("bool string values failed")
	}
	if !s.SettingBool(ctx, "b.str_empty", true) {
		t.Fatal("empty bool string should use fallback")
	}
	if !s.SettingBool(ctx, "b.num_one", false) || s.SettingBool(ctx, "b.num_zero", true) {
		t.Fatal("bool numeric values failed")
	}
	if s.SettingOn(ctx, "b.false") || !s.SettingOn(ctx, "b.true") {
		t.Fatal("SettingOn mismatch")
	}

	// Int values across types including 0 and json.Number.
	save("i.num", 12)
	save("i.zero", 0)
	save("i.str", " 99 ")
	save("i.str_zero", "0")
	save("i.jnum", json.Number("77"))
	save("i.bad", "notanint")
	if got := s.SettingInt(ctx, "i.num", 5); got != 12 {
		t.Fatalf("i.num = %d, want 12", got)
	}
	if got := s.SettingInt(ctx, "i.zero", 5); got != 0 {
		t.Fatalf("i.zero = %d, want 0", got)
	}
	if got := s.SettingInt(ctx, "i.str", 5); got != 99 {
		t.Fatalf("i.str = %d, want 99", got)
	}
	if got := s.SettingInt(ctx, "i.str_zero", 5); got != 0 {
		t.Fatalf("i.str_zero = %d, want 0", got)
	}
	if got := s.SettingInt(ctx, "i.jnum", 5); got != 77 {
		t.Fatalf("i.jnum = %d, want 77", got)
	}
	if got := s.SettingInt(ctx, "i.bad", 5); got != 5 {
		t.Fatalf("i.bad = %d, want 5", got)
	}

	// Float values.
	save("f.num", 3.5)
	save("f.zero", 0.0)
	save("f.str", "0.75")
	save("f.bad", "xyz")
	if got := s.SettingFloat(ctx, "f.num", 1.0); got != 3.5 {
		t.Fatalf("f.num = %v, want 3.5", got)
	}
	if got := s.SettingFloat(ctx, "f.zero", 1.0); got != 0.0 {
		t.Fatalf("f.zero = %v, want 0", got)
	}
	if got := s.SettingFloat(ctx, "f.str", 1.0); got != 0.75 {
		t.Fatalf("f.str = %v, want 0.75", got)
	}
	if got := s.SettingFloat(ctx, "f.bad", 1.0); got != 1.0 {
		t.Fatalf("f.bad = %v, want 1.0", got)
	}

	// String values.
	save("s.val", "  claude  ")
	save("s.empty", "   ")
	if got := s.SettingString(ctx, "s.val", "auto"); got != "claude" {
		t.Fatalf("s.val = %q, want claude", got)
	}
	if got := s.SettingString(ctx, "s.empty", "auto"); got != "auto" {
		t.Fatalf("s.empty = %q, want auto", got)
	}

	// Duration values.
	save("d.pos", 45)
	save("d.zero", "0")
	save("d.neg", -3)
	if got := s.SettingDurationSec(ctx, "d.pos", 10); got != 45*time.Second {
		t.Fatalf("d.pos = %v, want 45s", got)
	}
	if got := s.SettingDurationSec(ctx, "d.zero", 10); got != 0 {
		t.Fatalf("d.zero = %v, want 0", got)
	}
	if got := s.SettingDurationSec(ctx, "d.neg", 10); got != 0 {
		t.Fatalf("d.neg = %v, want 0", got)
	}
}

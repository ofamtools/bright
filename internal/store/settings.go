package store

import (
	"context"
	"errors"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// SettingBool reads boolean setting id from the store, returning fallback when
// the store is nil, the setting is missing, or its value is unset/unparseable.
func (s *Store) SettingBool(ctx context.Context, id string, fallback bool) bool {
	if s == nil {
		return fallback
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	return domain.SettingBool(rec, fallback)
}

// SettingOn is true for a boolean setting that is enabled or was never saved.
func (s *Store) SettingOn(ctx context.Context, id string) bool {
	return s.SettingBool(ctx, id, true)
}

// SettingInt reads integer setting id from the store, returning fallback when
// the store is nil, the setting is missing, or its value is unset/unparseable.
func (s *Store) SettingInt(ctx context.Context, id string, fallback int) int {
	if s == nil {
		return fallback
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	return domain.SettingInt(rec, fallback)
}

// SettingFloat reads float setting id from the store, returning fallback when
// the store is nil, the setting is missing, or its value is unset/unparseable.
func (s *Store) SettingFloat(ctx context.Context, id string, fallback float64) float64 {
	if s == nil {
		return fallback
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	return domain.SettingFloat(rec, fallback)
}

// SettingString reads trimmed string setting id from the store, returning
// fallback when the store is nil, the setting is missing, or its value is empty.
func (s *Store) SettingString(ctx context.Context, id string, fallback string) string {
	if s == nil {
		return fallback
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return fallback
	}
	return domain.SettingString(rec, fallback)
}

// SettingDurationSec reads a non-negative second-valued setting from the store.
func (s *Store) SettingDurationSec(ctx context.Context, id string, fallbackSec int) time.Duration {
	if s == nil {
		return time.Duration(max(0, fallbackSec)) * time.Second
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return time.Duration(max(0, fallbackSec)) * time.Second
	}
	return domain.SettingDurationSec(rec, fallbackSec)
}

func (s *Store) settingBoolOrErr(ctx context.Context, id string, fallback bool) (bool, error) {
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if errors.Is(err, ErrNotFound) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return domain.SettingBool(rec, fallback), nil
}

func (s *Store) settingIntOrErr(ctx context.Context, id string, fallback int) (int, error) {
	rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if errors.Is(err, ErrNotFound) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return domain.SettingInt(rec, fallback), nil
}

package actionhistory

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	TrackSetting                = "history.track_actions"
	IncludeNavigationSetting    = "history.include_navigation"
	CaptureUITransitionsSetting = "history.capture_ui_transitions"
	MaxEntriesSetting           = "history.max_entries"
	TuiMinEntriesSetting        = "history.tui_min_entries"
	DefaultMaxEntries           = 1000
	DefaultTuiMinEntries        = 500
	DefaultListLimit            = 50
)

type Getter interface {
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
}

type Store interface {
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
	Upsert(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error)
	RecordActionHistory(ctx context.Context, entry domain.ActionHistoryEntry) error
	ListActionHistory(ctx context.Context, query string, limit int) ([]domain.ActionHistoryEntry, error)
	ListActionHistoryFiltered(ctx context.Context, filter domain.ActionHistoryFilter) ([]domain.ActionHistoryEntry, error)
	GetActionHistory(ctx context.Context, id string) (domain.ActionHistoryEntry, bool, error)
	ClearActionHistory(ctx context.Context) (int, error)
}

func NewID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "ahist-" + hex.EncodeToString(b[:])
}

func settingBool(ctx context.Context, g Getter, id string, def bool) bool {
	if g == nil {
		return false
	}
	if rec, err := g.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
		return domain.SettingBool(rec, def)
	}
	return def
}

func TrackEnabled(ctx context.Context, g Getter) bool { return settingBool(ctx, g, TrackSetting, true) }
func IncludeNavigation(ctx context.Context, g Getter) bool {
	return settingBool(ctx, g, IncludeNavigationSetting, false)
}
func CaptureUITransitions(ctx context.Context, g Getter) bool {
	return settingBool(ctx, g, CaptureUITransitionsSetting, true)
}

func MaxEntries(ctx context.Context, g Getter) int {
	if g != nil {
		if rec, err := g.Get(ctx, domain.Ref{Kind: "setting", ID: MaxEntriesSetting}); err == nil {
			if n := domain.SettingInt(rec, 0); n > 0 {
				return n
			}
		}
	}
	return DefaultMaxEntries
}

func TuiMinEntries(ctx context.Context, g Getter) int {
	if g != nil {
		if rec, err := g.Get(ctx, domain.Ref{Kind: "setting", ID: TuiMinEntriesSetting}); err == nil {
			if n := domain.SettingInt(rec, -1); n >= 0 {
				return n
			}
		}
	}
	return DefaultTuiMinEntries
}

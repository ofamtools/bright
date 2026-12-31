package actionhistory

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	TrackSetting             = "history.track_actions"
	IncludeNavigationSetting = "history.include_navigation"
	MaxEntriesSetting        = "history.max_entries"
	DefaultMaxEntries        = 1000
	DefaultListLimit         = 50
)

type Getter interface {
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
}

type Store interface {
	Get(ctx context.Context, ref domain.Ref) (domain.Record, error)
	Upsert(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error)
	RecordActionHistory(ctx context.Context, entry domain.ActionHistoryEntry) error
	ListActionHistory(ctx context.Context, query string, limit int) ([]domain.ActionHistoryEntry, error)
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
		if raw, ok := rec.Props["value"]; ok && raw != nil {
			return rec.BoolProp("value")
		}
	}
	return def
}

func TrackEnabled(ctx context.Context, g Getter) bool { return settingBool(ctx, g, TrackSetting, true) }
func IncludeNavigation(ctx context.Context, g Getter) bool {
	return settingBool(ctx, g, IncludeNavigationSetting, false)
}

func MaxEntries(ctx context.Context, g Getter) int {
	if g != nil {
		if rec, err := g.Get(ctx, domain.Ref{Kind: "setting", ID: MaxEntriesSetting}); err == nil && rec.IntProp("value") > 0 {
			return rec.IntProp("value")
		}
	}
	return DefaultMaxEntries
}

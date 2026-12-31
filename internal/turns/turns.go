package turns

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// ErrNoStore is returned when a Turns owner has no backing store.
var ErrNoStore = errors.New("turns: store is nil")

// BeginInput describes a new turn to create under its pane's write lock.
// Extra holds optional caller-specific properties (e.g. hook/batch metadata)
// merged before typed fields so typed fields remain authoritative.
type BeginInput struct {
	PaneID      string
	TaskID      string
	LaneID      string
	Harness     string
	Role        string
	Status      string
	Title       string
	Prompt      string
	InitiatedBy string
	Unread      bool
	Extra       map[string]any
}

// Turns is the single per-pane serialized owner for turn lifecycle mutations
// across hooks, daemon screen settling, and dispatch actions.
// Strictly encapsulated: zero exported fields.
type Turns struct {
	store *store.Store
	mu    sync.Mutex
	panes map[string]*sync.Mutex
}

var (
	ownersMu sync.Mutex
	owners   = map[*store.Store]*Turns{}
)

// New constructs an isolated Turns owner bound to st.
func New(st *store.Store) *Turns {
	return &Turns{store: st, panes: map[string]*sync.Mutex{}}
}

// For returns the canonical process-wide Turns owner for st so signals hooks,
// daemon screen capture, and dispatch callers serialize on the same per-pane locks.
func For(st *store.Store) *Turns {
	if st == nil {
		return New(nil)
	}
	ownersMu.Lock()
	defer ownersMu.Unlock()
	if owner, ok := owners[st]; ok {
		return owner
	}
	owner := New(st)
	owners[st] = owner
	return owner
}

// LockPane acquires the write lock for paneID and returns its unlock function.
// An empty paneID returns a no-op unlock function.
func (t *Turns) LockPane(paneID string) (unlock func()) {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return func() {}
	}
	t.mu.Lock()
	if t.panes == nil {
		t.panes = map[string]*sync.Mutex{}
	}
	lock := t.panes[paneID]
	if lock == nil {
		lock = &sync.Mutex{}
		t.panes[paneID] = lock
	}
	t.mu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// Begin creates a new turn record serialized under its pane's write lock.
func (t *Turns) Begin(ctx context.Context, in BeginInput) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	props := make(map[string]any, len(in.Extra)+9)
	maps.Copy(props, in.Extra)
	props["role"] = in.Role
	props["status"] = in.Status
	props["harness"] = in.Harness
	props["prompt"] = in.Prompt
	props["unread"] = in.Unread
	if in.PaneID != "" {
		props["paneId"] = in.PaneID
	}
	if in.TaskID != "" {
		props["taskId"] = in.TaskID
	}
	if in.LaneID != "" {
		props["laneId"] = in.LaneID
	}
	if in.Title != "" {
		props["title"] = in.Title
	}
	if in.InitiatedBy != "" {
		props["initiatedBy"] = in.InitiatedBy
	}
	defer t.LockPane(in.PaneID)()
	return t.store.Create(ctx, "turn", "", props)
}

// BeginProps creates a new turn from a raw property map serialized under its paneId lock.
func (t *Turns) BeginProps(ctx context.Context, props map[string]any) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	paneID, _ := props["paneId"].(string)
	defer t.LockPane(paneID)()
	return t.store.Create(ctx, "turn", "", props)
}

// Patch updates turn under its pane's write lock.
func (t *Turns) Patch(ctx context.Context, turn domain.Record, patch map[string]any) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	defer t.LockPane(turn.StringProp("paneId"))()
	return t.store.Patch(ctx, turn.Ref(), patch)
}

// PatchByID updates turnID under paneID's write lock (resolving paneId from the store if empty).
func (t *Turns) PatchByID(ctx context.Context, turnID, paneID string, patch map[string]any) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	ref := domain.Ref{Kind: "turn", ID: turnID}
	if strings.TrimSpace(paneID) == "" && turnID != "" {
		if rec, err := t.store.Get(ctx, ref); err == nil {
			paneID = rec.StringProp("paneId")
		}
	}
	defer t.LockPane(paneID)()
	return t.store.Patch(ctx, ref, patch)
}

// SetProperty updates a single property on turn under its pane's write lock.
func (t *Turns) SetProperty(ctx context.Context, turn domain.Record, key string, value any) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	defer t.LockPane(turn.StringProp("paneId"))()
	return t.store.SetProperty(ctx, turn.Ref(), key, value)
}

// SetPropertyByID updates a single property on turnID under paneID's write lock.
func (t *Turns) SetPropertyByID(ctx context.Context, turnID, paneID, key string, value any) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	ref := domain.Ref{Kind: "turn", ID: turnID}
	if strings.TrimSpace(paneID) == "" && turnID != "" {
		if rec, err := t.store.Get(ctx, ref); err == nil {
			paneID = rec.StringProp("paneId")
		}
	}
	defer t.LockPane(paneID)()
	return t.store.SetProperty(ctx, ref, key, value)
}

// Settle locks paneID, settles superseded unfinished turns via the store, optionally invokes
// update with the newest turn map while still holding the pane lock, and applies any returned patch.
func (t *Turns) Settle(
	ctx context.Context,
	paneID string,
	update func(newest map[string]domain.Record) (target domain.Record, patch map[string]any, apply bool),
) (domain.Record, error) {
	if t.store == nil {
		return domain.Record{}, ErrNoStore
	}
	defer t.LockPane(paneID)()
	newest, err := t.store.SettleTurns(ctx, paneID)
	if err != nil {
		return domain.Record{}, err
	}
	if update == nil {
		return newest[paneID], nil
	}
	target, patch, apply := update(newest)
	if !apply || target.ID == "" || len(patch) == 0 {
		return target, nil
	}
	return t.store.Patch(ctx, target.Ref(), patch)
}

// PruneUnchanged removes keys from patch whose formatted value already equals the stored property on turn.
func PruneUnchanged(turn domain.Record, patch map[string]any) {
	for key, value := range patch {
		if domain.FormatValue(turn.Props[key]) == domain.FormatValue(value) {
			delete(patch, key)
		}
	}
}

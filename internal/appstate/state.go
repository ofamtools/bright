package appstate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"

	"bright/internal/tui/value"
)

// State is the one AppState of a window. The session may be read and changed from any goroutine; the ports
// are asked without the lock.
type State struct {
	records Records
	frame   func() Frame

	mu       sync.Mutex
	focus    FocusPath
	scope    value.ScopeRef
	regions  map[value.RegionID]value.RegionState
	overlays []OverlayEntry
	versions map[Scope]int64
	watchers map[*watcher]struct{}
}

var _ AppState = (*State)(nil)

func New(records Records, frame func() Frame) *State {
	s := &State{
		records: records, frame: frame,
		regions: map[value.RegionID]value.RegionState{}, versions: map[Scope]int64{}, watchers: map[*watcher]struct{}{},
	}
	records.Subscribe(s.recordChanged)
	return s
}

func (s *State) Read(ref value.Ref) value.Loaded[value.Record] { return s.records.Read(ref) }
func (s *State) Query(q Query) value.Loaded[RecordList]        { return s.records.Query(q) }

func (s *State) Mutate(ctx context.Context, cmd Command) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	switch cmd := cmd.(type) {
	case CommitCommand:
		if len(cmd.Ops) == 0 {
			return Receipt{}, errors.New("a commit without a change")
		}
		return s.records.Commit(ctx, cmd)
	case RegionCommand:
		return Receipt{}, s.setRegion(cmd.Region, cmd.Next)
	case OverlayCommand:
		return Receipt{}, s.setOverlay(cmd.Push)
	}
	return Receipt{}, fmt.Errorf("unknown command %T", cmd)
}

func (s *State) Focus() FocusPath {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.focus)
}

func (s *State) SetFocus(path FocusPath) error {
	if slices.Contains(path, "") {
		return fmt.Errorf("the focus %q has a node without a name", path)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.focus, path) {
		s.focus = slices.Clone(path)
		s.regionChanged(FocusRegion)
	}
	return nil
}

func (s *State) Scope() value.ScopeRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scope
}

func (s *State) SetScope(scope value.ScopeRef) error {
	if err := checkScope(scope); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scope != scope {
		s.scope = scope
		s.regionChanged(ScopeRegion)
	}
	return nil
}

func checkScope(scope value.ScopeRef) error {
	if (scope.Ref.Kind == "") != (scope.Ref.ID == "") {
		return fmt.Errorf("the scope %q:%q names half a record", scope.Ref.Kind, scope.Ref.ID)
	}
	return nil
}

func (s *State) RegionState(id value.RegionID) value.RegionState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.regions[id].Clone()
}

func (s *State) setRegion(id value.RegionID, next value.RegionState) error {
	if id == "" {
		return errors.New("a region without a name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !reflect.DeepEqual(s.regions[id], next) {
		s.regions[id] = next.Clone()
		s.regionChanged(id)
	}
	return nil
}

func (s *State) setOverlay(push *OverlayEntry) error {
	if push != nil {
		if push.View == "" {
			return errors.New("an overlay without a view")
		}
		if err := checkScope(push.Scope); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case push != nil:
		s.overlays = append(s.overlays, *push)
	case len(s.overlays) == 0:
		return nil
	default:
		s.overlays = s.overlays[:len(s.overlays)-1]
	}
	s.regionChanged(OverlaysRegion)
	return nil
}

func (s *State) Snapshot() Snapshot {
	frame := s.frame()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{
		View: value.StateSnapshot{
			Now: frame.Now, Viewport: frame.Viewport, Page: frame.Page, Focus: slices.Clone(s.focus), Scope: s.scope,
		},
		Overlays: slices.Clone(s.overlays),
		Versions: make([]Epoch, 0, len(s.versions)),
	}
	for scope, number := range s.versions {
		out.Versions = append(out.Versions, Epoch{scope, number})
	}
	slices.SortFunc(out.Versions, func(a, b Epoch) int { return cmp.Compare(a.Scope, b.Scope) })
	return out
}

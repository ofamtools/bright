package app

import (
	"context"
	"slices"

	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/domain"
)

// cachedList is one of the lists of the cache, which filters it follows, and how it is sorted.
// A page that needs another noun needs a row in cachedLists and no code.
type cachedList struct {
	kind                 string
	sortBy               string
	searched, tagged     bool
	projected            bool   // with a project chosen it shows only what belongs to it
	onDemand             bool   // read when a page first asks for it: there are many, and the store leaves them out too
	parentKind, parentID string // it also shows what is in a list of this noun, by this property
	order                func([]domain.Record) []domain.Record
}

var cachedLists = []cachedList{
	{kind: "task", searched: true, tagged: true, projected: true},
	{kind: "pipeline", searched: true},
	{kind: "step"},
	{kind: "run", projected: true},
	{kind: "pr", tagged: true, projected: true},
	{kind: "slack_message", tagged: true, projected: true},
	{kind: "video", tagged: true, projected: true},
	{kind: "link", tagged: true, projected: true},
	{kind: "document", tagged: true, projected: true, onDemand: true},
	{kind: domain.CodeFileKind, tagged: true, onDemand: true},
	{kind: "context", tagged: true, projected: true},
	{kind: "dir", tagged: true, projected: true},
	{kind: "file", tagged: true, projected: true},
	{kind: "snippet", tagged: true, projected: true},
	{kind: "agent_task", tagged: true, projected: true},
	{kind: "question", tagged: true, projected: true},
	{kind: "decision", tagged: true, projected: true},
	{kind: "profile", sortBy: "id"},
	{kind: "schedule", sortBy: "id"},
	{kind: "pomodoro", sortBy: "id"},
	{kind: "service", projected: true},
	{kind: "summary_report", projected: true, onDemand: true},
	{kind: "mode", sortBy: "id"},
	{kind: "binding", sortBy: "id", order: inKeyOrder},
	{kind: "theme", sortBy: "id"},
	{kind: "harness", sortBy: "id"},
	{kind: "tag", sortBy: "id"},
	{kind: "view", sortBy: "id"},
	{kind: "prompt", tagged: true},
	{kind: "scope"},
	{kind: "checklist", tagged: true, projected: true},
	{kind: "checklist_item", tagged: true, projected: true, parentKind: "checklist", parentID: "checklistId"},
	{kind: "lane", projected: true},
	{kind: "worktree", projected: true},
	{kind: "pane", projected: true},
}

// turnQuery is for both lists of turns.
var turnQuery = cachedList{kind: "turn", searched: true, tagged: true}

// Lists that follow rules of their own. A turn is there as it is stored, and as a copy for the
// pages that show a conversation; the tree has every task, whatever the filters.
const (
	settingsKey    cache.CacheKey = "setting"
	projectsKey    cache.CacheKey = "project"
	turnsKey       cache.CacheKey = "turn"
	storedTurnsKey cache.CacheKey = "turn/stored"
	taskTreeKey    cache.CacheKey = "task/tree"
)

// unfilteredKinds are nouns that pages get as they are stored, whatever the filters.
var unfilteredKinds = []string{"release", "release_part", "queue", "queue_entry", "repo", "dictation", "query", "ignore_rule", "page", "provider_usage"}

// listKeys are all lists that a window holds from its start.
func listKeys() []cache.CacheKey {
	out := []cache.CacheKey{settingsKey, projectsKey, turnsKey, storedTurnsKey, taskTreeKey}
	for _, l := range cachedLists {
		if !l.waits() {
			out = append(out, l.key())
		}
	}
	return out
}

var windowKeys = listKeys()

// newWindowLists pins every list of listKeys: a page draws from memory, and a list that was
// dropped would look like an empty one.
func newWindowLists() *cache.EpochCache {
	lists := cache.NewEpochCache(0)
	for _, key := range windowKeys {
		lists.Pin(key)
	}
	return lists
}

func (l cachedList) noun() string        { return l.kind }
func (l cachedList) key() cache.CacheKey { return cache.CacheKey(l.kind) }
func (l cachedList) waits() bool         { return l.onDemand }
func (l cachedList) matchesReuse(from listInputs, archived bool, wantSort string) bool {
	if from.withArchived() != archived || l.sortBy != wantSort {
		return false
	}
	return !(l.searched && from.searching()) && !(l.tagged && from.hasTag()) && !(l.projected && from.inProject())
}

func (l cachedList) query(search string, mode domain.FilterModeSpec, tag string, archived bool) domain.Query {
	q := domain.Query{Kind: l.kind, SortBy: l.sortBy, IncludeArchived: archived}
	if l.searched {
		q.Search, q.Mode = search, mode
	}
	if l.tagged {
		q.Tag = tag
	}
	return q
}

// arranged is what the list shows of the records: those that belong, in its own order. belongs is
// nil without a project, and parents are those that the list of parentKind shows.
func (l cachedList) arranged(records []domain.Record, belongs func(domain.Record) bool, parents func(kind string) []domain.Record) []domain.Record {
	if l.projected && belongs != nil {
		in := map[string]bool{}
		if l.parentKind != "" {
			for _, rec := range parents(l.parentKind) {
				in[rec.ID] = true
			}
		}
		records = keepRecords(records, func(rec domain.Record) bool {
			return l.parentKind != "" && in[rec.StringProp(l.parentID)] || belongs(rec)
		})
	}
	if l.order != nil {
		records = l.order(records)
	}
	return records
}

func keepRecords(records []domain.Record, keep func(domain.Record) bool) []domain.Record {
	if keep == nil {
		return records
	}
	out := make([]domain.Record, 0, len(records))
	for _, rec := range records {
		if keep(rec) {
			out = append(out, rec)
		}
	}
	return out
}

func inKeyOrder(rows []domain.Record) []domain.Record {
	sortBindings(rows)
	return rows
}

// list is a loaded list. Nobody changes it: pages and the cache share the records.
func (c *dataCache) list(key cache.CacheKey) []domain.Record {
	got, _ := c.lists.Get(key, nil)
	return got.Records
}

// expire has the lists of these nouns be made again when they are loaded next.
func (c *dataCache) expire(kinds ...string) {
	c.artifacts = nil
	for _, kind := range kinds {
		c.lists.Invalidate(cache.Scope(kind))
		if kind == "checklist" {
			c.lists.Invalidate(cache.Scope("task"))
		}
	}
}

func (c *dataCache) cachedArtifacts(key string, showCodeFiles bool) ([]domain.Record, bool) {
	if c.artifacts == nil || c.artifactsEpoch != c.epoch || c.artifactsCodeFiles != showCodeFiles {
		return nil, false
	}
	recs, ok := c.artifacts[key]
	return recs, ok
}

func (c *dataCache) setCachedArtifacts(key string, showCodeFiles bool, recs []domain.Record) {
	if c.artifacts == nil || c.artifactsEpoch != c.epoch || c.artifactsCodeFiles != showCodeFiles {
		c.artifacts = map[string][]domain.Record{}
		c.artifactsEpoch = c.epoch
		c.artifactsCodeFiles = showCodeFiles
	}
	c.artifacts[key] = recs
}

// load is the list that is there, or the one that read makes when the noun has expired.
func (c *dataCache) load(key cache.CacheKey, kind string, read func() []domain.Record) []domain.Record {
	if c.lists == nil {
		return read()
	}
	scope := cache.Scope(kind)
	got := c.lists.GetOrLoad(context.Background(), key, []cache.Scope{scope}, func(context.Context) (cache.RecordList, error) {
		return cache.RecordList{Records: read(), Epoch: cache.Epoch{Scope: scope, Number: c.epoch}}, nil
	})
	return got.Value.Records
}

// loadLists makes the lists again that are stale. shown makes the copies of turns for reading.
func (c *dataCache) loadLists(stale staleLists, belongs func(domain.Record) bool, shown func([]domain.Record) []domain.Record) {
	for _, l := range cachedLists {
		if stale.of(l.noun()) {
			c.expire(l.noun())
		}
	}
	for kind := range c.lazyKinds {
		if stale.of(kind) {
			c.expire(kind)
		}
	}
	if stale.turnCopies() {
		c.expire("turn")
	}
	c.belongs = belongs
	taskRanks := func() map[string]int {
		return domain.TaskOrderRanks(c.stored.List(domain.Query{Kind: "checklist"}))
	}
	for _, l := range cachedLists {
		if l.waits() {
			continue
		}
		c.load(l.key(), l.noun(), func() []domain.Record {
			recs := l.arranged(c.stored.List(c.from.query(l)), belongs, func(kind string) []domain.Record { return c.list(cache.CacheKey(kind)) })
			if l.noun() == "task" {
				return orderTaskTreeWith(recs, taskRanks())
			}
			return recs
		})
	}
	c.load(taskTreeKey, "task", func() []domain.Record {
		if c.from.filtered() {
			return orderTaskTreeWith(c.stored.List(domain.Query{Kind: "task"}), taskRanks())
		}
		return c.list("task")
	})
	if stale.turnCopies() {
		turns := keepRecords(c.stored.List(c.from.query(turnQuery)), belongs)
		c.load(storedTurnsKey, "turn", func() []domain.Record { return turns })
		c.load(turnsKey, "turn", func() []domain.Record { return shown(turns) })
	}
	c.tasks, c.pipelines = c.list("task"), c.list("pipeline")
}

// pageList is the list of a noun for a page. Standard nouns come from the eager window lists;
// any other noun (one that is onDemand, unfilteredKinds, comment, or user-defined/extension nouns)
// is lazily cached on demand only when a page actually requests it, and automatically invalidated
// on writes.
func (c *dataCache) pageList(kind string, storedTurns bool) ([]domain.Record, bool) {
	if kind == "" {
		return nil, true
	}
	key := cache.CacheKey(kind)
	switch {
	case key == turnsKey && storedTurns:
		key = storedTurnsKey
	case slices.Contains(windowKeys, key):
		return c.list(key), true
	default:
		c.keepOnDemand(kind)
		return c.load(key, kind, func() []domain.Record { return c.readOnDemand(kind) }), true
	}
	return c.list(key), true
}

// keepOnDemand pins the list of a noun that a page asked for: the cache keeps no other.
func (c *dataCache) keepOnDemand(kind string) {
	if c.lazyKinds[kind] {
		return
	}
	if c.lazyKinds == nil {
		c.lazyKinds = map[string]bool{}
	}
	c.lazyKinds[kind] = true
	if c.lists != nil {
		c.lists.Pin(cache.CacheKey(kind))
	}
}

// readOnDemand follows the filters of the window when the noun has a row in cachedLists.
func (c *dataCache) readOnDemand(kind string) []domain.Record {
	i := slices.IndexFunc(cachedLists, func(l cachedList) bool { return l.noun() == kind })
	if i < 0 || c.stored == nil {
		return c.storedList(kind)
	}
	l := cachedLists[i]
	return l.arranged(c.stored.List(c.from.query(l)), c.belongs, func(kind string) []domain.Record { return c.list(cache.CacheKey(kind)) })
}

// reusableList returns an already-cached unfiltered list when its sort order, archived
// inclusion, and freshness match an unfiltered recordFinder query for kind, avoiding a
// duplicate slice allocation in recordFinder.
func (c *dataCache) reusableList(kind string, archived bool) ([]domain.Record, bool) {
	if c.lists == nil || c.stored == nil || c.epoch < 0 || !c.stored.UpToDate() || kind == "" {
		return nil, false
	}
	wantSort := findSortBy(kind)
	switch kind {
	case "setting":
		if archived {
			return nil, false
		}
		if got, ok := c.lists.Get(settingsKey, nil); ok {
			return got.Records, true
		}
		return nil, false
	case "project", "task", "noun":
		return nil, false
	case "turn":
		if c.from.searching() || c.from.hasTag() || c.from.inProject() || c.from.withArchived() != archived {
			return nil, false
		}
		if got, ok := c.lists.Get(storedTurnsKey, nil); ok {
			return got.Records, true
		}
		return nil, false
	}
	if i := slices.IndexFunc(cachedLists, func(l cachedList) bool { return l.noun() == kind }); i >= 0 {
		l := cachedLists[i]
		if !l.matchesReuse(c.from, archived, wantSort) {
			return nil, false
		}
		if got, ok := c.lists.Get(l.key(), nil); ok {
			return got.Records, true
		}
		return nil, false
	}
	if archived || wantSort != "" {
		return nil, false
	}
	if got, ok := c.lists.Get(cache.CacheKey(kind), nil); ok {
		return got.Records, true
	}
	return nil, false
}

func (u *uiState) pageList(kind string, storedTurns bool) ([]domain.Record, bool) {
	return u.cache.pageList(kind, storedTurns)
}

func (u *uiState) reusableList(kind string, archived bool) ([]domain.Record, bool) {
	return u.cache.reusableList(kind, archived)
}

// listOf is the loaded list of a noun, with the filters that it follows.
func (u *uiState) listOf(key cache.CacheKey) []domain.Record { return u.cache.list(key) }

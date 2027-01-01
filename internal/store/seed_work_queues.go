package store

import (
	"context"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// seedWorkQueues seeds the starter `#idle` and `#ready` tag work queues + matching starter
// tags once per DB. Their properties and schedules stand in builtin_records.
func seedWorkQueues(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(Automatic(ctx), s, "tag-work-queues-v1", "Starter Tag Work Queues (#idle & #ready)", "1", func() (int, error) {
		autoCtx := Automatic(ctx)
		n := 0
		queues := []struct {
			id    string
			props map[string]any
		}{
			{
				id: "queue-idle",
				props: map[string]any{
					"title":           "Idle Work Queue",
					"description":     "Pulls open checklists and checklist items tagged #idle or #queue:idle once keyboard and mouse have been idle for 30 minutes, checking every minute until work finishes.",
					"queueKind":       "tag_work",
					"matchTags":       []string{"idle", "queue:idle"},
					"sourceKinds":     []string{"checklist", "checklist_item"},
					"requireIdle":     true,
					"idleAfterSec":    1800,
					"checkEverySec":   60,
					"maxActiveAgents": 0,
					"maxCPUPct":       0,
					"maxMemPct":       0,
					"minFreeDiskGB":   0,
					"pullBatchSize":   1,
					"includeSubitems": true,
					"planningFirst":   true,
					"held":            false,
					"starts":          "at_once",
					"page": map[string]any{
						"entry": "Item",
						"groups": map[string]any{
							"taken":         "Working on",
							"next":          "Queued (#idle)",
							"waits_for_you": "Needs you",
							"given_back":    "Returned",
						},
					},
				},
			},
			{
				id: "queue-ready",
				props: map[string]any{
					"title":           "Ready Work Queue",
					"description":     "Continuously pulls open checklists and checklist items tagged #ready or #queue:ready whenever agent slots are open and host resources are healthy.",
					"queueKind":       "tag_work",
					"matchTags":       []string{"ready", "queue:ready"},
					"sourceKinds":     []string{"checklist", "checklist_item"},
					"requireIdle":     false,
					"idleAfterSec":    0,
					"checkEverySec":   60,
					"maxActiveAgents": 0,
					"maxCPUPct":       0,
					"maxMemPct":       0,
					"minFreeDiskGB":   0,
					"pullBatchSize":   1,
					"includeSubitems": true,
					"planningFirst":   true,
					"held":            false,
					"starts":          "at_once",
					"page": map[string]any{
						"entry": "Item",
						"groups": map[string]any{
							"taken":         "Working on",
							"next":          "Queued (#ready)",
							"waits_for_you": "Needs you",
							"given_back":    "Returned",
						},
					},
				},
			},
		}
		for _, q := range queues {
			created, err := ensureCounted(autoCtx, s, "queue", q.id, q.props)
			if err != nil {
				return n, err
			}
			if created {
				n++
			}
		}

		starterTags := []struct {
			id    string
			props map[string]any
		}{
			{"tag-idle", map[string]any{"name": "idle", "title": "idle", "color": "violet", "description": "Route open work into the Idle Work Queue (runs after 30m idle)"}},
			{"tag-queue-idle", map[string]any{"name": "queue:idle", "title": "queue:idle", "color": "violet", "description": "Route open work into the Idle Work Queue (runs after 30m idle)"}},
			{"tag-ready", map[string]any{"name": "ready", "title": "ready", "color": "emerald", "description": "Route open work into the Ready Work Queue (pulls whenever slots and host load allow)"}},
			{"tag-queue-ready", map[string]any{"name": "queue:ready", "title": "queue:ready", "color": "emerald", "description": "Route open work into the Ready Work Queue (pulls whenever slots and host load allow)"}},
		}
		for _, tg := range starterTags {
			created, err := ensureCounted(autoCtx, s, "tag", tg.id, tg.props)
			if err != nil {
				return n, err
			}
			if created {
				n++
			}
		}
		return n, nil
	})
	if err != nil {
		return err
	}
	_, err = ApplySeedBatchOnce(Automatic(ctx), s, "tag-work-queues-checklists-v2", "Tag Work Queues Scan Checklists Instead of Tasks", "1", func() (int, error) {
		autoCtx := Automatic(ctx)
		n := 0
		for _, qid := range []string{"queue-idle", "queue-ready"} {
			rec, gerr := s.Get(autoCtx, domain.Ref{Kind: "queue", ID: qid})
			if gerr != nil {
				continue
			}
			cur := domain.Strings(rec.Props["sourceKinds"])
			if !slices.Equal(cur, []string{"task", "checklist"}) && !slices.Equal(cur, []string{"checklist", "task"}) {
				continue
			}
			if _, perr := s.SetProperty(autoCtx, rec.Ref(), "sourceKinds", []string{"checklist", "checklist_item"}); perr != nil {
				return n, perr
			}
			n++
		}
		return n, nil
	})
	return err
}

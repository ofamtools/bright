package store

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// seedWorkQueues ensures existing databases get the new tag-work & stall-drain
// schema fields on `noun:queue` and `noun:queue_entry`, and seeds the starter
// `#idle` and `#ready` tag work queues + matching starter tags once per DB.
func seedWorkQueues(ctx context.Context, s *Store) error {
	if err := ensureQueueWorkProps(ctx, s); err != nil {
		return err
	}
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
					"description":     "Pulls open tasks, checklist items, and checklists tagged #idle or #queue:idle once keyboard and mouse have been idle for 30 minutes, checking every minute until work finishes.",
					"queueKind":       "tag_work",
					"matchTags":       []string{"idle", "queue:idle"},
					"sourceKinds":     []string{"task", "checklist"},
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
					"description":     "Continuously pulls open tasks, checklist items, and checklists tagged #ready or #queue:ready whenever agent slots are open and host resources are healthy.",
					"queueKind":       "tag_work",
					"matchTags":       []string{"ready", "queue:ready"},
					"sourceKinds":     []string{"task", "checklist"},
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

		now := time.Now().UTC()
		starterSchedules := []struct {
			id    string
			props map[string]any
		}{
			{
				id: "sched-work-queues",
				props: map[string]any{
					"title":        "Tag Work Queues (#idle & #ready)",
					"description":  "Checks tag-based work queues (#idle, #queue:idle, #ready, #queue:ready, and custom queues) every minute for idle threshold, open agent slots, and host resources.",
					"kind":         "loop",
					"everySeconds": 60,
					"action":       "queue.tick_work",
					"enabled":      true,
					"lastStatus":   "ready",
					"maxRuns":      0,
					"runCount":     0,
					"nextRunAt":    now.Add(time.Minute).Format(time.RFC3339),
				},
			},
			{
				id: "sched-release-queue-watchdog",
				props: map[string]any{
					"title":        "Release Queue Stall Watchdog",
					"description":  "Periodically checks release queues; if the exact same waiting items remain from the previous check, spins up an agent to drain the queue.",
					"kind":         "loop",
					"everySeconds": 300,
					"action":       "queue.check_stalled",
					"enabled":      true,
					"lastStatus":   "ready",
					"maxRuns":      0,
					"runCount":     0,
					"nextRunAt":    now.Add(5 * time.Minute).Format(time.RFC3339),
				},
			},
		}
		for _, sc := range starterSchedules {
			created, err := ensureCounted(autoCtx, s, "schedule", sc.id, sc.props)
			if err != nil {
				return n, err
			}
			if created {
				n++
			}
		}
		return n, nil
	})
	return err
}

func ensureQueueWorkProps(ctx context.Context, s *Store) error {
	queueProps := []map[string]any{
		{"name": "queueKind", "label": "Queue Kind", "type": string(domain.PropEnum), "options": []string{"pipeline", "tag_work"}, "default": "pipeline"},
		{"name": "matchTags", "label": "Match Tags", "type": string(domain.PropJSON)},
		{"name": "sourceKinds", "label": "Source Kinds", "type": string(domain.PropJSON), "default": []string{"task", "checklist"}},
		{"name": "requireIdle", "label": "Require Host Idle", "type": string(domain.PropBool), "default": false},
		{"name": "idleAfterSec", "label": "Idle Threshold", "type": string(domain.PropInt), "default": 1800, "unit": "seconds"},
		{"name": "checkEverySec", "label": "Check Interval", "type": string(domain.PropInt), "default": 60, "unit": "seconds"},
		{"name": "maxActiveAgents", "label": "Max Active Agents", "type": string(domain.PropInt), "default": 0},
		{"name": "maxCPUPct", "label": "Max CPU %", "type": string(domain.PropInt), "default": 0},
		{"name": "maxMemPct", "label": "Max Memory %", "type": string(domain.PropInt), "default": 0},
		{"name": "minFreeDiskGB", "label": "Min Free Disk (GB)", "type": string(domain.PropInt), "default": 0},
		{"name": "pullBatchSize", "label": "Pull Batch Size", "type": string(domain.PropInt), "default": 1},
		{"name": "includeSubitems", "label": "Include Sub-items", "type": string(domain.PropBool), "default": true},
		{"name": "planningFirst", "label": "Plan Before Processing", "type": string(domain.PropBool), "default": true},
		{"name": "profileId", "label": "Agent Profile", "type": string(domain.PropRef), "targetKind": "profile"},
		{"name": "harness", "label": "Agent Harness", "type": string(domain.PropRef), "targetKind": "harness"},
		{"name": "lastCheckedAt", "label": "Last Checked At", "type": string(domain.PropDateTime)},
		{"name": "lastStatus", "label": "Last Status", "type": string(domain.PropString)},
		{"name": "autoDrainStalled", "label": "Auto-Drain If Stalled", "type": string(domain.PropBool), "default": true},
		{"name": "stallCheckSec", "label": "Stall Check Interval", "type": string(domain.PropInt), "default": 0, "unit": "seconds"},
		{"name": "lastStallSignature", "label": "Last Stall Snapshot", "type": string(domain.PropString)},
		{"name": "lastStallCheckedAt", "label": "Last Stall Check", "type": string(domain.PropDateTime)},
		{"name": "drainPaneId", "label": "Drain Agent Pane", "type": string(domain.PropRef), "targetKind": "pane"},
	}
	entryProps := []map[string]any{
		{"name": "sourceRef", "label": "Source Item", "type": string(domain.PropString)},
		{"name": "checklistId", "label": "Checklist", "type": string(domain.PropRef), "targetKind": "checklist"},
	}
	for _, target := range []struct {
		nounID string
		specs  []map[string]any
	}{
		{"queue", queueProps},
		{"queue_entry", entryProps},
	} {
		nRec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: target.nounID})
		if err != nil {
			continue
		}
		rawProps, ok := nRec.Props["properties"].([]any)
		if !ok {
			continue
		}
		schema := nRec.NounSchema()
		added := false
		for _, spec := range target.specs {
			name, _ := spec["name"].(string)
			if _, has := schema.PropertySpec(name); has {
				continue
			}
			rawProps = append(rawProps, spec)
			added = true
		}
		if added {
			if _, err := s.Patch(ctx, nRec.Ref(), map[string]any{"properties": rawProps}); lockedOut(err) != nil {
				return err
			}
		}
	}
	return nil
}

package store

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"sync"

	"ofam.dev/mabuchii/internal/defs"
	"ofam.dev/mabuchii/internal/domain"
)

//go:embed work_queues_starter.json
var workQueuesStarterJSON []byte

type workQueuesStarterFile struct {
	Records []demoRecordSpec `json:"records"`
}

var parsedWorkQueuesStarter = sync.OnceValue(func() workQueuesStarterFile {
	out, probs := defs.DecodeStrict[workQueuesStarterFile]("work_queues_starter.json", workQueuesStarterJSON)
	if len(probs) > 0 {
		panic(fmt.Sprintf("work_queues_starter.json: %s", probs[0].Message))
	}
	return out
})

// seedWorkQueues seeds the starter `#idle` and `#ready` tag work queues + matching starter
// tags once per DB. Their properties and starter records stand in JSON data files.
func seedWorkQueues(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(Automatic(ctx), s, "tag-work-queues-v1", "Starter Tag Work Queues (#idle & #ready)", "1", func() (int, error) {
		autoCtx := Automatic(ctx)
		n := 0
		for _, rec := range parsedWorkQueuesStarter().Records {
			created, err := ensureCounted(autoCtx, s, rec.Kind, rec.ID, cloneAnyMap(rec.Props))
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

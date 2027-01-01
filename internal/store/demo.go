package store

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"sync"

	"ofam.dev/mabuchii/internal/defs"
	"ofam.dev/mabuchii/internal/domain"
)

//go:embed demo_records.json
var demoRecordsJSON []byte

type demoRecordSpec struct {
	Kind  string         `json:"kind"`
	ID    string         `json:"id"`
	Props map[string]any `json:"props"`
}

type demoRelationSpec struct {
	FromKind string `json:"fromKind"`
	FromID   string `json:"fromId"`
	Edge     string `json:"edge"`
	ToKind   string `json:"toKind"`
	ToID     string `json:"toId"`
}

type demoFixture struct {
	BeforePipelines []demoRecordSpec   `json:"beforePipelines"`
	AfterPipelines  []demoRecordSpec   `json:"afterPipelines"`
	Relations       []demoRelationSpec `json:"relations"`
}

var parsedDemoFixture = sync.OnceValue(func() demoFixture {
	fix, probs := defs.DecodeStrict[demoFixture]("demo_records.json", demoRecordsJSON)
	if len(probs) > 0 {
		panic(fmt.Sprintf("demo_records.json: %s", probs[0].Message))
	}
	return fix
})

// SeedDemo populates a rich, realistic workspace showcasing multi-agent sessions,
// hierarchical tasks (with stable outliner ordering), pipelines with 5 tasks
// at different stages, and custom minor-mode nouns
// (PRs, Slack messages, videos, links).
func SeedDemo(ctx context.Context, s *Store) error {
	cwd, _ := os.Getwd()
	if cwd == "" {
		cwd = "."
	}
	fix := parsedDemoFixture()
	seedSlice := func(items []demoRecordSpec) error {
		for _, item := range items {
			props := cloneAnyMap(item.Props)
			if v, ok := props["cwd"].(string); ok && v == "{{cwd}}" {
				props["cwd"] = cwd
			}
			if err := ensure(ctx, s, item.Kind, item.ID, props); err != nil {
				return err
			}
		}
		return nil
	}
	if err := seedSlice(fix.BeforePipelines); err != nil {
		return err
	}
	if err := seedDemoPipelines(ctx, s, cwd); err != nil {
		return err
	}
	if err := seedSlice(fix.AfterPipelines); err != nil {
		return err
	}
	for _, rel := range fix.Relations {
		_, _ = s.Relate(ctx, domain.Ref{Kind: rel.FromKind, ID: rel.FromID}, rel.Edge, domain.Ref{Kind: rel.ToKind, ID: rel.ToID}, nil)
	}
	return nil
}

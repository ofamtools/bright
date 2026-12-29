package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// pipelinesOfBright are the pipelines, steps and tags that come with Bright. They are only a
// start: each is added once, and after that the one in the database counts.
//
//go:embed pipelines.json
var pipelinesOfBright []byte

//go:embed demo_pipelines.json
var demoPipelines []byte

//go:embed demo_runs.json
var demoRuns []byte

// seedPipelines adds each pipeline with its steps, each step without a pipeline, each queue and
// each noun of the file once for a database, and remembers it in a seed record. What the owner
// takes out, changes or deletes later stays so.
func seedPipelines(ctx context.Context, s *Store) error {
	f, err := ParsePipelineFile(pipelinesOfBright)
	if err != nil {
		return fmt.Errorf("pipelines.json: %w", err)
	}
	ctx = Automatic(ctx)
	for _, rec := range slices.Concat(f.Nouns, f.Pipelines, f.Loose, f.Queues) {
		marker := domain.Ref{Kind: "seed", ID: "came-with-bright." + rec.Ref.Kind + "." + rec.Ref.ID}
		_, err := ApplySeedBatchOnce(ctx, s, marker.ID, titleInFile(rec)+" (came with Bright)", "1", func() (int, error) {
			// A version before these seed records can have added it, and the owner can have deleted it since.
			if known, err := s.everThere(ctx, rec.Ref); err != nil || known {
				return 0, err
			}
			added, err := s.addFileRecord(ctx, f, rec, func(step domain.Ref) (bool, error) { return s.everThere(ctx, step) })
			return len(added), err
		})
		if err != nil {
			if has, herr := s.has(ctx, marker); herr != nil || !has { // else another process did it a moment ago
				return err
			}
		}
	}
	return nil
}

// seedPipelineTags adds the tags of the file that are not there, and counts them.
func seedPipelineTags(ctx context.Context, s *Store) (int, error) {
	f, err := ParsePipelineFile(pipelinesOfBright)
	if err != nil {
		return 0, err
	}
	created := 0
	for _, tag := range f.Tags {
		added, err := ensureCounted(ctx, s, "tag", tag.Ref.ID, tag.Props)
		if err != nil {
			return created, err
		}
		if added {
			created++
		}
	}
	return created, nil
}

// everThere reports whether a record is there or was, as far as the history goes back.
func (s *Store) everThere(ctx context.Context, ref domain.Ref) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return false, err
	}
	var there bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM records WHERE kind=? AND id=?)
		OR EXISTS(SELECT 1 FROM events WHERE ref_kind=? AND ref_id=? AND kind IN ('record.created', 'record.deleted'))`,
		ref.Kind, ref.ID, ref.Kind, ref.ID).Scan(&there)
	return there, err
}

// seedDemoPipelines adds a pipeline that can run anywhere, and runs in different stages.
func seedDemoPipelines(ctx context.Context, s *Store, cwd string) error {
	f, err := ParsePipelineFile(demoPipelines)
	if err != nil {
		return fmt.Errorf("demo_pipelines.json: %w", err)
	}
	for _, pipe := range f.Pipelines {
		pipe.Props["cwd"] = cwd
	}
	if _, _, err := s.AddPipelineFile(ctx, f); err != nil {
		return err
	}
	var demo struct {
		TaskID     string           `json:"taskId"`
		PipelineID string           `json:"pipelineId"`
		Runs       []map[string]any `json:"runs"`
	}
	if err := json.Unmarshal(demoRuns, &demo); err != nil {
		return fmt.Errorf("demo_runs.json: %w", err)
	}
	pipe := domain.Ref{Kind: "pipeline", ID: demo.PipelineID}
	for _, props := range demo.Runs {
		id, _ := props["id"].(string)
		delete(props, "id")
		props["pipelineId"] = pipe.ID
		if err := ensure(ctx, s, "run", id, props); err != nil {
			return err
		}
		run := domain.Ref{Kind: "run", ID: id}
		_, _ = s.Relate(ctx, run, "executes", pipe, nil)
		if task, _ := props["taskId"].(string); task != "" {
			_, _ = s.Relate(ctx, run, "tracks", domain.Ref{Kind: "task", ID: task}, nil)
		}
	}
	_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: demo.TaskID}, "automates", pipe, nil)
	for _, pipe := range f.Pipelines {
		if task, _ := pipe.Props["taskId"].(string); task != "" {
			_, _ = s.Relate(ctx, domain.Ref{Kind: "task", ID: task}, "automates", pipe.Ref, nil)
		}
	}
	return nil
}

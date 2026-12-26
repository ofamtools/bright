package store

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"bright/internal/domain"
)

// PipelineFile is pipelines with their steps, queues, nouns and tags, as they stand in a file.
// Each field has the name that it has on the record.
type PipelineFile struct {
	Nouns, Loose, Pipelines, Queues, Tags []FileRecord
	Described                             map[string]FileRecord // every step that the file describes
}

// FileRecord is a record as the file has it. Steps are the IDs of those of a pipeline, in order.
type FileRecord struct {
	Ref   domain.Ref
	Props map[string]any
	Steps []string
}

func titleInFile(r FileRecord) string {
	title, _ := r.Props["title"].(string)
	name, _ := r.Props["name"].(string)
	return cmp.Or(title, name, r.Ref.ID)
}

// ParsePipelineFile reads such a file, and says what is wrong with it.
func ParsePipelineFile(raw []byte) (PipelineFile, error) {
	var in struct {
		Pipelines []map[string]any `json:"pipelines"`
		Steps     []map[string]any `json:"steps"`
		Queues    []map[string]any `json:"queues"`
		Nouns     []map[string]any `json:"nouns"`
		Tags      []map[string]any `json:"tags"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields() // only a part of the file with a wrong name, a record can have any field
	if err := dec.Decode(&in); err != nil {
		return PipelineFile{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return PipelineFile{}, errors.New("there is something after the end of the data")
	}
	f := PipelineFile{Described: map[string]FileRecord{}}
	for _, part := range []struct {
		kind string
		from []map[string]any
		into *[]FileRecord
	}{
		{"noun", in.Nouns, &f.Nouns}, {"step", in.Steps, &f.Loose}, {"pipeline", in.Pipelines, &f.Pipelines},
		{"queue", in.Queues, &f.Queues}, {"tag", in.Tags, &f.Tags},
	} {
		seen := map[string]bool{}
		for _, props := range part.from {
			rec, err := readFileRecord(f, part.kind, props)
			if err != nil {
				return PipelineFile{}, err
			}
			if seen[rec.Ref.ID] {
				return PipelineFile{}, fmt.Errorf("%s %q is there twice", part.kind, rec.Ref.ID)
			}
			seen[rec.Ref.ID] = true
			*part.into = append(*part.into, rec)
		}
	}
	return f, nil
}

// StepsInFile are all steps that the file describes, by ID.
func StepsInFile(f PipelineFile) []domain.Record {
	var out []domain.Record
	for _, id := range slices.Sorted(maps.Keys(f.Described)) {
		out = append(out, domain.Record{Kind: "step", ID: id, Props: maps.Clone(f.Described[id].Props)})
	}
	return out
}

func readFileRecord(f PipelineFile, kind string, props map[string]any) (FileRecord, error) {
	id, _ := props["id"].(string)
	if kind == "noun" && id == "" {
		id, _ = props["kind"].(string)
	}
	rec := FileRecord{Ref: domain.Ref{Kind: kind, ID: strings.TrimSpace(id)}, Props: maps.Clone(props)}
	if rec.Ref.ID == "" {
		return rec, fmt.Errorf("%s %q has no id", kind, titleInFile(rec))
	}
	delete(rec.Props, "id")
	switch kind {
	case "noun":
		delete(rec.Props, "kind")
		schema := domain.Record{Kind: kind, ID: rec.Ref.ID, Props: rec.Props}.NounSchema()
		for name, value := range map[string]any{"title": schema.Plural, "plural": schema.Plural, "labelProp": schema.EffectiveLabelProp()} {
			if _, has := rec.Props[name]; !has {
				rec.Props[name] = value
			}
		}
	case "step":
		return rec, describeStep(f, rec)
	case "pipeline":
		list, isList := rec.Props["steps"].([]any)
		if rec.Props["steps"] != nil && !isList {
			return rec, fmt.Errorf("the steps of %q are not a list", titleInFile(rec))
		}
		delete(rec.Props, "steps")
		for _, one := range list {
			fields, ok := one.(map[string]any)
			if !ok {
				return rec, fmt.Errorf("a step of %q is not an object with an id", titleInFile(rec))
			}
			step, err := readFileRecord(f, "step", fields)
			if err != nil {
				return rec, fmt.Errorf("%q: %w", titleInFile(rec), err)
			}
			if slices.Contains(rec.Steps, step.Ref.ID) {
				return rec, fmt.Errorf("the step %q is in %q twice", step.Ref.ID, titleInFile(rec))
			}
			rec.Steps = append(rec.Steps, step.Ref.ID)
		}
	}
	return rec, nil
}

// describeStep keeps what the file says about a step. One with only an ID is described elsewhere.
func describeStep(f PipelineFile, step FileRecord) error {
	if len(step.Props) == 0 {
		return nil
	}
	if _, has := step.Props["title"]; !has && step.Props["name"] != nil {
		step.Props["title"] = step.Props["name"]
	}
	if have, ok := f.Described[step.Ref.ID]; ok && !reflect.DeepEqual(have.Props, step.Props) {
		return fmt.Errorf("the step %q is described twice, and not the same", step.Ref.ID)
	}
	f.Described[step.Ref.ID] = step
	return nil
}

// AddPipelineFile adds what is in the file and not in Bright. What is there stays as it is: a
// pipeline that exists gets no step from the file.
func (s *Store) AddPipelineFile(ctx context.Context, f PipelineFile) (added, kept []domain.Ref, err error) {
	if err := s.checkSteps(ctx, f); err != nil {
		return nil, nil, err
	}
	for _, rec := range slices.Concat(f.Nouns, f.Pipelines, f.Loose, f.Queues, f.Tags) {
		if slices.Contains(added, rec.Ref) { // a pipeline brought this step
			continue
		}
		has, err := s.has(ctx, rec.Ref)
		if err != nil {
			return added, kept, err
		}
		if has {
			kept = append(kept, rec.Ref)
			continue
		}
		more, err := s.addFileRecord(ctx, f, rec, nil)
		added = append(added, more...)
		if err != nil {
			return added, kept, err
		}
	}
	return added, kept, nil
}

// checkSteps looks if every step is described in the file or there already, before anything is added.
func (s *Store) checkSteps(ctx context.Context, f PipelineFile) error {
	for _, rec := range slices.Concat(f.Loose, f.Pipelines) {
		ids := rec.Steps
		if rec.Ref.Kind == "step" {
			ids = []string{rec.Ref.ID}
		}
		for _, id := range ids {
			if _, ok := f.Described[id]; ok {
				continue
			}
			has, err := s.has(ctx, domain.Ref{Kind: "step", ID: id})
			if err != nil {
				return err
			}
			if !has {
				return fmt.Errorf("the step %q is not described in the file, and there is none with this ID", id)
			}
		}
	}
	return nil
}

// addFileRecord adds one record, and a pipeline with its steps. The pipeline itself comes last: if
// something stops this in between, the next try does the rest. leaveOut can pass over a step.
func (s *Store) addFileRecord(ctx context.Context, f PipelineFile, rec FileRecord, leaveOut func(domain.Ref) (bool, error)) (added []domain.Ref, err error) {
	if rec.Ref.Kind == "step" {
		rec = f.Described[rec.Ref.ID]
	}
	for i, id := range rec.Steps {
		step := domain.Ref{Kind: "step", ID: id}
		has, err := s.has(ctx, step)
		if err != nil {
			return added, err
		}
		if !has {
			if leaveOut != nil {
				if out, err := leaveOut(step); err != nil {
					return added, err
				} else if out {
					continue
				}
			}
			if err := s.createOnce(ctx, step, f.Described[id].Props); err != nil {
				return added, err
			}
			added = append(added, step)
		}
		if _, err := s.Relate(ctx, rec.Ref, "has_step", step, map[string]any{"order": (i + 1) * 10}); err != nil {
			return added, err
		}
	}
	if err := s.createOnce(ctx, rec.Ref, rec.Props); err != nil {
		return added, err
	}
	return append(added, rec.Ref), nil
}

// createOnce makes a record. That another process made it a moment ago is no failure.
func (s *Store) createOnce(ctx context.Context, ref domain.Ref, props map[string]any) error {
	_, err := s.Create(ctx, ref.Kind, ref.ID, props)
	if err != nil {
		if has, herr := s.has(ctx, ref); herr == nil && has {
			return nil
		}
	}
	return err
}

func (s *Store) has(ctx context.Context, ref domain.Ref) (bool, error) {
	_, err := s.Get(ctx, ref)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

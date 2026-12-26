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
	nouns, loose, pipelines, queues, tags []fileRecord
	steps                                 map[string]fileRecord // every step that the file describes
}

// fileRecord is a record as the file has it. steps are the IDs of those of a pipeline, in order.
type fileRecord struct {
	ref   domain.Ref
	props map[string]any
	steps []string
}

func (r fileRecord) title() string {
	title, _ := r.props["title"].(string)
	name, _ := r.props["name"].(string)
	return cmp.Or(title, name, r.ref.ID)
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
	f := PipelineFile{steps: map[string]fileRecord{}}
	for _, part := range []struct {
		kind string
		from []map[string]any
		into *[]fileRecord
	}{
		{"noun", in.Nouns, &f.nouns}, {"step", in.Steps, &f.loose}, {"pipeline", in.Pipelines, &f.pipelines},
		{"queue", in.Queues, &f.queues}, {"tag", in.Tags, &f.tags},
	} {
		seen := map[string]bool{}
		for _, props := range part.from {
			rec, err := f.read(part.kind, props)
			if err != nil {
				return PipelineFile{}, err
			}
			if seen[rec.ref.ID] {
				return PipelineFile{}, fmt.Errorf("%s %q is there twice", part.kind, rec.ref.ID)
			}
			seen[rec.ref.ID] = true
			*part.into = append(*part.into, rec)
		}
	}
	return f, nil
}

func (f PipelineFile) read(kind string, props map[string]any) (fileRecord, error) {
	id, _ := props["id"].(string)
	if kind == "noun" && id == "" {
		id, _ = props["kind"].(string)
	}
	rec := fileRecord{ref: domain.Ref{Kind: kind, ID: strings.TrimSpace(id)}, props: maps.Clone(props)}
	if rec.ref.ID == "" {
		return rec, fmt.Errorf("%s %q has no id", kind, rec.title())
	}
	delete(rec.props, "id")
	switch kind {
	case "noun":
		delete(rec.props, "kind")
		schema := domain.Record{Kind: kind, ID: rec.ref.ID, Props: rec.props}.NounSchema()
		for name, value := range map[string]any{"title": schema.Plural, "plural": schema.Plural, "labelProp": schema.EffectiveLabelProp()} {
			if _, has := rec.props[name]; !has {
				rec.props[name] = value
			}
		}
	case "step":
		return rec, f.describe(rec)
	case "pipeline":
		list, isList := rec.props["steps"].([]any)
		if rec.props["steps"] != nil && !isList {
			return rec, fmt.Errorf("the steps of %q are not a list", rec.title())
		}
		delete(rec.props, "steps")
		for _, one := range list {
			fields, ok := one.(map[string]any)
			if !ok {
				return rec, fmt.Errorf("a step of %q is not an object with an id", rec.title())
			}
			step, err := f.read("step", fields)
			if err != nil {
				return rec, fmt.Errorf("%q: %w", rec.title(), err)
			}
			if slices.Contains(rec.steps, step.ref.ID) {
				return rec, fmt.Errorf("the step %q is in %q twice", step.ref.ID, rec.title())
			}
			rec.steps = append(rec.steps, step.ref.ID)
		}
	}
	return rec, nil
}

// describe keeps what the file says about a step. One with only an ID is described elsewhere.
func (f PipelineFile) describe(step fileRecord) error {
	if len(step.props) == 0 {
		return nil
	}
	if _, has := step.props["title"]; !has && step.props["name"] != nil {
		step.props["title"] = step.props["name"]
	}
	if have, ok := f.steps[step.ref.ID]; ok && !reflect.DeepEqual(have.props, step.props) {
		return fmt.Errorf("the step %q is described twice, and not the same", step.ref.ID)
	}
	f.steps[step.ref.ID] = step
	return nil
}

// AddPipelineFile adds what is in the file and not in Bright. What is there stays as it is: a
// pipeline that exists gets no step from the file.
func (s *Store) AddPipelineFile(ctx context.Context, f PipelineFile) (added, kept []domain.Ref, err error) {
	if err := s.checkSteps(ctx, f); err != nil {
		return nil, nil, err
	}
	for _, rec := range slices.Concat(f.nouns, f.loose, f.pipelines, f.queues, f.tags) {
		has, err := s.has(ctx, rec.ref)
		if err != nil {
			return added, kept, err
		}
		if has {
			kept = append(kept, rec.ref)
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
	for _, rec := range slices.Concat(f.loose, f.pipelines) {
		ids := rec.steps
		if rec.ref.Kind == "step" {
			ids = []string{rec.ref.ID}
		}
		for _, id := range ids {
			if _, ok := f.steps[id]; ok {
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
func (s *Store) addFileRecord(ctx context.Context, f PipelineFile, rec fileRecord, leaveOut func(domain.Ref) (bool, error)) (added []domain.Ref, err error) {
	if rec.ref.Kind == "step" {
		rec = f.steps[rec.ref.ID]
	}
	for i, id := range rec.steps {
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
			if err := s.createOnce(ctx, step, f.steps[id].props); err != nil {
				return added, err
			}
			added = append(added, step)
		}
		if _, err := s.Relate(ctx, rec.ref, "has_step", step, map[string]any{"order": (i + 1) * 10}); err != nil {
			return added, err
		}
	}
	if err := s.createOnce(ctx, rec.ref, rec.props); err != nil {
		return added, err
	}
	return append(added, rec.ref), nil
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

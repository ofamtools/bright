package pipesync

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// SourceHashKey stores the canonical SHA-256 hash of the imported definition
// on synced records so unmodified records can safely update while hand-edited
// records stay untouched.
const SourceHashKey = "sourceHash"

// File holds records parsed from a declarative pipeline definition file.
type File struct {
	Nouns, Loose, Pipelines, Queues, Tags []Record
	Described                             map[string]Record
}

// Record is one record as declared in a definition file.
type Record struct {
	Ref   domain.Ref
	Props map[string]any
	Steps []string
}

// Report summarizes what Sync did for each record in a file.
type Report struct {
	Added      []domain.Ref
	Updated    []domain.Ref
	Unchanged  []domain.Ref
	KeptEdited []domain.Ref
	Kept       []domain.Ref
}

// StoreOps supplies the store primitives needed to sync records without cyclic imports.
type StoreOps struct {
	Get        func(ctx context.Context, ref domain.Ref) (domain.Record, error)
	IsNotFound func(error) bool
	Create     func(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error)
	Patch      func(ctx context.Context, ref domain.Ref, patch map[string]any) (domain.Record, error)
	Related    func(ctx context.Context, ref domain.Ref, edge string) ([]domain.Relation, error)
	Relate     func(ctx context.Context, from domain.Ref, edge string, to domain.Ref, meta map[string]any) (domain.Relation, error)
	Unrelate   func(ctx context.Context, from domain.Ref, edge string, to domain.Ref) error
}

// Title returns the display title of a file record.
func Title(r Record) string {
	title, _ := r.Props["title"].(string)
	name, _ := r.Props["name"].(string)
	return cmp.Or(title, name, r.Ref.ID)
}

// Parse decodes a pipeline definition JSON document and validates its structure.
func Parse(raw []byte) (File, error) {
	var in struct {
		Pipelines []map[string]any `json:"pipelines"`
		Steps     []map[string]any `json:"steps"`
		Queues    []map[string]any `json:"queues"`
		Nouns     []map[string]any `json:"nouns"`
		Tags      []map[string]any `json:"tags"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return File{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return File{}, errors.New("there is something after the end of the data")
	}
	f := File{Described: map[string]Record{}}
	for _, part := range []struct {
		kind string
		from []map[string]any
		into *[]Record
	}{
		{"noun", in.Nouns, &f.Nouns}, {"step", in.Steps, &f.Loose}, {"pipeline", in.Pipelines, &f.Pipelines},
		{"queue", in.Queues, &f.Queues}, {"tag", in.Tags, &f.Tags},
	} {
		seen := map[string]bool{}
		for _, props := range part.from {
			rec, err := readRecord(f, part.kind, props)
			if err != nil {
				return File{}, err
			}
			if seen[rec.Ref.ID] {
				return File{}, fmt.Errorf("%s %q is there twice", part.kind, rec.Ref.ID)
			}
			seen[rec.Ref.ID] = true
			*part.into = append(*part.into, rec)
		}
	}
	return f, nil
}

// Steps returns all step records described anywhere in f, sorted by ID.
func Steps(f File) []domain.Record {
	var out []domain.Record
	for _, id := range slices.Sorted(maps.Keys(f.Described)) {
		out = append(out, domain.Record{Kind: "step", ID: id, Props: maps.Clone(f.Described[id].Props)})
	}
	return out
}

func readRecord(f File, kind string, props map[string]any) (Record, error) {
	id, _ := props["id"].(string)
	if kind == "noun" && id == "" {
		id, _ = props["kind"].(string)
	}
	rec := Record{Ref: domain.Ref{Kind: kind, ID: strings.TrimSpace(id)}, Props: maps.Clone(props)}
	if rec.Ref.ID == "" {
		return rec, fmt.Errorf("%s %q has no id", kind, Title(rec))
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
			return rec, fmt.Errorf("the steps of %q are not a list", Title(rec))
		}
		delete(rec.Props, "steps")
		for _, one := range list {
			fields, ok := one.(map[string]any)
			if !ok {
				return rec, fmt.Errorf("a step of %q is not an object with an id", Title(rec))
			}
			step, err := readRecord(f, "step", fields)
			if err != nil {
				return rec, fmt.Errorf("%q: %w", Title(rec), err)
			}
			if slices.Contains(rec.Steps, step.Ref.ID) {
				return rec, fmt.Errorf("the step %q is in %q twice", step.Ref.ID, Title(rec))
			}
			rec.Steps = append(rec.Steps, step.Ref.ID)
		}
	}
	return rec, nil
}

func describeStep(f File, step Record) error {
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

// isVolatileKey reports properties managed at runtime or per-machine rather than by the file.
func isVolatileKey(kind, key string) bool {
	if key == SourceHashKey {
		return true
	}
	switch kind {
	case "pipeline":
		return key == "status" || key == "lastRunId" || key == "cwd"
	case "queue":
		return key == "repoId" || key == "held" || key == "startNow" || key == "startNowAt"
	}
	return false
}

// Hash computes a canonical SHA-256 digest of a record's definition properties and step order.
func Hash(ref domain.Ref, props map[string]any, steps []string) string {
	norm := map[string]any{}
	for k, v := range props {
		if !isVolatileKey(ref.Kind, k) {
			norm[k] = v
		}
	}
	if _, has := norm["tags"]; !has {
		if auto := domain.AutoTagsForKind(ref.Kind); len(auto) > 0 {
			norm["tags"] = auto
		}
	}
	if _, has := norm["title"]; !has {
		norm["title"] = domain.Record{Kind: ref.Kind, ID: ref.ID, Props: norm}.DerivedLabel()
	}
	// Round-trip through JSON so int vs float64 and []string vs []any hash identically.
	rawProps, _ := json.Marshal(norm)
	var canonical map[string]any
	_ = json.Unmarshal(rawProps, &canonical)
	payload, _ := json.Marshal(struct {
		Props map[string]any `json:"props"`
		Steps []string       `json:"steps,omitempty"`
	}{Props: canonical, Steps: steps})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// WithHash returns a cloned prop map stamped with its canonical SourceHashKey.
func WithHash(ref domain.Ref, props map[string]any, steps []string) map[string]any {
	out := maps.Clone(props)
	if out == nil {
		out = map[string]any{}
	}
	out[SourceHashKey] = Hash(ref, out, steps)
	return out
}

// BuildPatch produces a Store.Patch map that updates definition keys to fileProps while
// preserving runtime/local keys absent from fileProps and deleting dropped definition keys.
func BuildPatch(ref domain.Ref, existingProps, fileProps map[string]any, fileHash string) map[string]any {
	patch := make(map[string]any, len(fileProps)+2)
	for k, v := range fileProps {
		patch[k] = v
	}
	for k := range existingProps {
		if _, inFile := fileProps[k]; inFile || isVolatileKey(ref.Kind, k) {
			continue
		}
		if k == "tags" {
			if auto := domain.AutoTagsForKind(ref.Kind); len(auto) > 0 {
				continue
			}
		}
		if k == "title" {
			continue
		}
		patch[k] = nil
	}
	patch[SourceHashKey] = fileHash
	return patch
}

// Sync imports missing records and updates unmodified records whose definition changed.
// When syncExisting is true, pre-existing records without a sourceHash are also updated
// if their definition differs; hand-edited records (currentHash != sourceHash) are always kept.
func Sync(ctx context.Context, ops StoreOps, f File, syncExisting bool) (Report, error) {
	var rep Report
	if err := checkSteps(ctx, ops, f); err != nil {
		return rep, err
	}
	if syncExisting {
		return syncAll(ctx, ops, f)
	}
	for _, rec := range slices.Concat(f.Nouns, f.Pipelines, f.Loose, f.Queues, f.Tags) {
		if slices.Contains(rep.Added, rec.Ref) {
			continue
		}
		existing, ok, err := getRecord(ctx, ops, rec.Ref)
		if err != nil {
			return rep, err
		}
		if !ok {
			more, err := AddRecord(ctx, ops, f, rec, nil)
			rep.Added = append(rep.Added, more...)
			if err != nil {
				return rep, err
			}
			continue
		}
		if rec.Ref.Kind == "pipeline" {
			for _, id := range rec.Steps {
				stepRec, described := f.Described[id]
				if !described {
					continue
				}
				if stepExisting, stepOK, serr := getRecord(ctx, ops, stepRec.Ref); serr != nil {
					return rep, serr
				} else if stepOK {
					updated, _, uerr := syncOneExisting(ctx, ops, stepRec, stepExisting, false)
					if uerr != nil {
						return rep, uerr
					}
					if updated {
						rep.Updated = append(rep.Updated, stepRec.Ref)
					}
				}
			}
		}
		updated, edited, err := syncOneExisting(ctx, ops, resolveRec(f, rec), existing, false)
		if err != nil {
			return rep, err
		}
		recordExisting(&rep, rec.Ref, updated, edited)
	}
	return rep, nil
}

func syncAll(ctx context.Context, ops StoreOps, f File) (Report, error) {
	var rep Report
	orderedSteps := collectDescribedSteps(f)
	for _, rec := range slices.Concat(f.Nouns, orderedSteps, f.Pipelines, f.Queues, f.Tags) {
		existing, ok, err := getRecord(ctx, ops, rec.Ref)
		if err != nil {
			return rep, err
		}
		if !ok {
			more, err := AddRecord(ctx, ops, f, rec, nil)
			rep.Added = append(rep.Added, more...)
			if err != nil {
				return rep, err
			}
			continue
		}
		updated, edited, err := syncOneExisting(ctx, ops, resolveRec(f, rec), existing, true)
		if err != nil {
			return rep, err
		}
		recordExisting(&rep, rec.Ref, updated, edited)
	}
	return rep, nil
}

func recordExisting(rep *Report, ref domain.Ref, updated, edited bool) {
	switch {
	case updated:
		rep.Updated = append(rep.Updated, ref)
	case edited:
		rep.KeptEdited = append(rep.KeptEdited, ref)
		rep.Kept = append(rep.Kept, ref)
	default:
		rep.Unchanged = append(rep.Unchanged, ref)
		rep.Kept = append(rep.Kept, ref)
	}
}

func resolveRec(f File, rec Record) Record {
	if rec.Ref.Kind == "step" {
		if d, ok := f.Described[rec.Ref.ID]; ok {
			return d
		}
	}
	return rec
}

func collectDescribedSteps(f File) []Record {
	var out []Record
	seen := map[string]bool{}
	add := func(id string) {
		if seen[id] {
			return
		}
		if d, ok := f.Described[id]; ok {
			seen[id] = true
			out = append(out, d)
		}
	}
	for _, p := range f.Pipelines {
		for _, id := range p.Steps {
			add(id)
		}
	}
	for _, s := range f.Loose {
		add(s.Ref.ID)
	}
	for _, id := range slices.Sorted(maps.Keys(f.Described)) {
		add(id)
	}
	return out
}

func syncOneExisting(ctx context.Context, ops StoreOps, rec Record, existing domain.Record, allowUnhashed bool) (updated, edited bool, err error) {
	var existingSteps []string
	if rec.Ref.Kind == "pipeline" {
		existingSteps, err = linkedStepIDs(ctx, ops, rec.Ref)
		if err != nil {
			return false, false, err
		}
	}
	fileHash := Hash(rec.Ref, rec.Props, rec.Steps)
	currentHash := Hash(rec.Ref, existing.Props, existingSteps)
	storedHash := existing.StringProp(SourceHashKey)

	if currentHash == fileHash {
		if storedHash != fileHash && allowUnhashed {
			if _, err := ops.Patch(ctx, rec.Ref, map[string]any{SourceHashKey: fileHash}); err != nil {
				return false, false, err
			}
		}
		return false, false, nil
	}
	if storedHash != "" && currentHash != storedHash {
		return false, true, nil
	}
	if storedHash == "" && !allowUnhashed {
		return false, false, nil
	}
	patch := BuildPatch(rec.Ref, existing.Props, rec.Props, fileHash)
	if _, err := ops.Patch(ctx, rec.Ref, patch); err != nil {
		return false, false, err
	}
	if rec.Ref.Kind == "pipeline" && !slices.Equal(existingSteps, rec.Steps) {
		if err := syncStepLinks(ctx, ops, rec.Ref, existingSteps, rec.Steps); err != nil {
			return false, false, err
		}
	}
	return true, false, nil
}

func syncStepLinks(ctx context.Context, ops StoreOps, pipe domain.Ref, existingSteps, desiredSteps []string) error {
	for _, id := range existingSteps {
		if err := ops.Unrelate(ctx, pipe, "has_step", domain.Ref{Kind: "step", ID: id}); err != nil {
			return err
		}
	}
	for i, id := range desiredSteps {
		if _, err := ops.Relate(ctx, pipe, "has_step", domain.Ref{Kind: "step", ID: id}, map[string]any{"order": (i + 1) * 10}); err != nil {
			return err
		}
	}
	return nil
}

func linkedStepIDs(ctx context.Context, ops StoreOps, pipe domain.Ref) ([]string, error) {
	rels, err := ops.Related(ctx, pipe, "has_step")
	if err != nil {
		return nil, err
	}
	type item struct {
		id    string
		order int
	}
	var items []item
	seen := map[string]bool{}
	for _, r := range rels {
		if r.From != pipe || r.To.Kind != "step" || seen[r.To.ID] {
			continue
		}
		seen[r.To.ID] = true
		items = append(items, item{id: r.To.ID, order: relOrder(r.Meta)})
	}
	slices.SortStableFunc(items, func(a, b item) int {
		return cmp.Or(cmp.Compare(a.order, b.order), cmp.Compare(a.id, b.id))
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.id
	}
	return out, nil
}

func relOrder(meta map[string]any) int {
	if meta == nil {
		return 0
	}
	switch v := meta["order"].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func checkSteps(ctx context.Context, ops StoreOps, f File) error {
	for _, rec := range slices.Concat(f.Loose, f.Pipelines) {
		ids := rec.Steps
		if rec.Ref.Kind == "step" {
			ids = []string{rec.Ref.ID}
		}
		for _, id := range ids {
			if _, ok := f.Described[id]; ok {
				continue
			}
			_, has, err := getRecord(ctx, ops, domain.Ref{Kind: "step", ID: id})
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

// AddRecord creates one record (and any missing steps of a pipeline), stamping sourceHash.
func AddRecord(ctx context.Context, ops StoreOps, f File, rec Record, leaveOut func(domain.Ref) (bool, error)) (added []domain.Ref, err error) {
	if rec.Ref.Kind == "step" {
		rec = f.Described[rec.Ref.ID]
	}
	for i, id := range rec.Steps {
		step := domain.Ref{Kind: "step", ID: id}
		_, has, err := getRecord(ctx, ops, step)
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
			if err := createOnce(ctx, ops, step, WithHash(step, f.Described[id].Props, nil)); err != nil {
				return added, err
			}
			added = append(added, step)
		}
		if _, err := ops.Relate(ctx, rec.Ref, "has_step", step, map[string]any{"order": (i + 1) * 10}); err != nil {
			return added, err
		}
	}
	if err := createOnce(ctx, ops, rec.Ref, WithHash(rec.Ref, rec.Props, rec.Steps)); err != nil {
		return added, err
	}
	return append(added, rec.Ref), nil
}

func createOnce(ctx context.Context, ops StoreOps, ref domain.Ref, props map[string]any) error {
	_, err := ops.Create(ctx, ref.Kind, ref.ID, props)
	if err != nil {
		if _, has, herr := getRecord(ctx, ops, ref); herr == nil && has {
			return nil
		}
	}
	return err
}

func getRecord(ctx context.Context, ops StoreOps, ref domain.Ref) (domain.Record, bool, error) {
	rec, err := ops.Get(ctx, ref)
	if ops.IsNotFound(err) {
		return domain.Record{}, false, nil
	}
	return rec, err == nil, err
}

// FormatSummary renders a concise human-readable sync report.
func FormatSummary(rep Report, titles func([]domain.Ref) string) string {
	parts := []string{"Added " + titles(rep.Added)}
	if len(rep.Updated) > 0 {
		parts = append(parts, "Updated: "+titles(rep.Updated))
	}
	if len(rep.Unchanged) > 0 {
		parts = append(parts, "Unchanged: "+titles(rep.Unchanged))
	}
	if len(rep.KeptEdited) > 0 {
		parts = append(parts, "Kept (edited): "+titles(rep.KeptEdited))
	}
	if len(rep.Updated) == 0 && len(rep.Unchanged) == 0 && len(rep.KeptEdited) == 0 {
		parts = append(parts, "Kept as they are: "+titles(rep.Kept))
	}
	return strings.Join(parts, ". ")
}

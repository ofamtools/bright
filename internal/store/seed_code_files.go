package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// seedCodeFileDefaults ensures the code_file noun exists and migrates legacy captured
// code-file document records into code_file when signals.separate_code_files is enabled.
func seedCodeFileDefaults(ctx context.Context, s *Store) error {
	n := nounInFiles(domain.CodeFileKind)
	if err := ensure(ctx, s, "noun", n.Kind, map[string]any{
		"title":       n.Plural,
		"labelProp":   n.EffectiveLabelProp(),
		"plural":      n.Plural,
		"icon":        n.Icon,
		"color":       n.Color,
		"description": n.Description,
		"columns":     n.Columns,
		"properties":  n.Properties,
	}); err != nil {
		return err
	}
	if setRec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: domain.CodeFileSeparateNounSetting}); err == nil {
		if val, ok := setRec.Prop("value"); ok && val != nil && !domain.Truthy(val) {
			return nil
		}
	}
	return fileCodeFiles(ctx, s)
}

// fileCodeFiles moves legacy captured code-file records from document to code_file.
// IDs, timestamps, stars, pins, tags, and relations stay intact. Collisions with an
// existing code_file record (active or archived) are merged or relocated cleanly so
// SeedDefaults remains idempotent and never fails on duplicates.
func fileCodeFiles(ctx context.Context, s *Store) error {
	docs, err := s.List(ctx, domain.Query{Kind: "document", IncludeArchived: true})
	if err != nil {
		return err
	}
	autoCtx := Automatic(ctx)
	var failed error
	for _, doc := range docs {
		if !domain.ShouldFileAsCodeFile(doc) {
			continue
		}
		if err := fileOneCodeFile(autoCtx, s, doc); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

func fileOneCodeFile(ctx context.Context, s *Store, doc domain.Record) error {
	target := domain.Ref{Kind: domain.CodeFileKind, ID: doc.ID}
	existing, err := s.Get(ctx, target)
	if errors.Is(err, ErrNotFound) {
		patch := map[string]any{
			"kind":      domain.CodeFileKind,
			"updatedAt": doc.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
		if doc.StringProp("language") == "" {
			if lang := domain.CodeLanguage(doc.StringProp("path"), doc.StringProp("format")); lang != "" {
				patch["language"] = lang
			}
		}
		_, perr := s.Patch(ctx, doc.Ref(), patch)
		if perr == nil || errors.Is(perr, ErrNotFound) {
			return nil
		}
		if !errors.Is(perr, ErrAlreadyExists) {
			return fmt.Errorf("move %s to %s: %w", doc.Ref(), domain.CodeFileKind, perr)
		}
		existing, err = s.Get(ctx, target)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("check %s: %w", target, err)
	}

	docPath := normalizeCodeFilePath(doc.StringProp("path"))
	existingPath := normalizeCodeFilePath(existing.StringProp("path"))
	differentPath := docPath != "" && existingPath != "" && docPath != existingPath
	if differentPath {
		return relocateCollidingCodeFile(ctx, s, doc)
	}
	return mergeDuplicateCodeFile(ctx, s, doc, existing)
}

func normalizeCodeFilePath(raw string) string {
	p := strings.TrimSpace(domain.ResolveCwd(raw))
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func mergeDuplicateCodeFile(ctx context.Context, s *Store, doc, existing domain.Record) error {
	merge := map[string]any{}
	for _, flag := range []string{"starred", "pinned", "fromUserPrompt"} {
		if doc.BoolProp(flag) && !existing.BoolProp(flag) {
			merge[flag] = true
		}
	}
	if strings.TrimSpace(existing.StringProp("language")) == "" {
		lang := strings.TrimSpace(doc.StringProp("language"))
		if lang == "" {
			lang = domain.CodeLanguage(doc.StringProp("path"), doc.StringProp("format"))
		}
		if lang == "" {
			lang = domain.CodeLanguage(existing.StringProp("path"), existing.StringProp("format"))
		}
		if lang != "" {
			merge["language"] = lang
		}
	}
	if strings.TrimSpace(existing.StringProp("path")) == "" && strings.TrimSpace(doc.StringProp("path")) != "" {
		merge["path"] = doc.StringProp("path")
	}
	for _, key := range []string{"taskId", "paneId", "projectId"} {
		if strings.TrimSpace(existing.StringProp(key)) == "" {
			if val := strings.TrimSpace(doc.StringProp(key)); val != "" {
				merge[key] = val
			}
		}
	}
	var extraTags []string
	for _, tag := range doc.Tags() {
		if !strings.EqualFold(tag, "document") {
			extraTags = append(extraTags, tag)
		}
	}
	if len(extraTags) > 0 {
		if mergedTags, changed := domain.MergeRecordTags(existing.Tags(), extraTags); changed {
			merge["tags"] = mergedTags
		}
	}
	if len(merge) > 0 {
		merge["updatedAt"] = existing.UpdatedAt.UTC().Format(time.RFC3339Nano)
		if _, err := s.Patch(ctx, existing.Ref(), merge); err != nil {
			return fmt.Errorf("merge %s into %s: %w", doc.Ref(), existing.Ref(), err)
		}
	}

	target := existing.Ref()
	docRels, err := s.Related(ctx, doc.Ref(), "")
	if err != nil {
		return fmt.Errorf("read relations of %s: %w", doc.Ref(), err)
	}
	existingRels, err := s.Related(ctx, target, "")
	if err != nil {
		return fmt.Errorf("read relations of %s: %w", target, err)
	}
	type relKey struct {
		from domain.Ref
		edge string
		to   domain.Ref
	}
	haveRel := make(map[relKey]bool, len(existingRels))
	for _, r := range existingRels {
		haveRel[relKey{from: r.From, edge: r.Edge, to: r.To}] = true
	}
	for _, r := range docRels {
		if r.From == doc.Ref() && domain.Truthy(r.Meta["auto"]) {
			continue
		}
		from, to := r.From, r.To
		if from == doc.Ref() {
			from = target
		}
		if to == doc.Ref() {
			to = target
		}
		if from == to {
			continue
		}
		k := relKey{from: from, edge: r.Edge, to: to}
		if haveRel[k] {
			continue
		}
		if _, err := s.Relate(ctx, from, r.Edge, to, r.Meta); err != nil {
			return fmt.Errorf("migrate relation %s -[%s]-> %s: %w", from, r.Edge, to, err)
		}
		haveRel[k] = true
	}

	if err := s.Delete(ctx, doc.Ref()); err != nil && !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("delete duplicate %s: %w", doc.Ref(), err)
	}
	return nil
}

func relocateCollidingCodeFile(ctx context.Context, s *Store, doc domain.Record) error {
	for range 5 {
		newID, err := nextCodeFileID(ctx, s, doc.ID)
		if err != nil {
			return fmt.Errorf("allocate id for %s: %w", doc.Ref(), err)
		}
		patch := map[string]any{
			"kind":      domain.CodeFileKind,
			"id":        newID,
			"updatedAt": doc.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}
		if doc.StringProp("language") == "" {
			if lang := domain.CodeLanguage(doc.StringProp("path"), doc.StringProp("format")); lang != "" {
				patch["language"] = lang
			}
		}
		_, err = s.Patch(ctx, doc.Ref(), patch)
		if err == nil || errors.Is(err, ErrNotFound) {
			return nil
		}
		if !errors.Is(err, ErrAlreadyExists) {
			return fmt.Errorf("relocate %s to %s:%s: %w", doc.Ref(), domain.CodeFileKind, newID, err)
		}
	}
	return fmt.Errorf("relocate %s: %w", doc.Ref(), ErrAlreadyExists)
}

func nextCodeFileID(ctx context.Context, s *Store, baseID string) (string, error) {
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", baseID, i)
		if _, err := s.Get(ctx, domain.Ref{Kind: domain.CodeFileKind, ID: cand}); errors.Is(err, ErrNotFound) {
			return cand, nil
		} else if err != nil {
			return "", err
		}
	}
	return domain.NewID(domain.CodeFileKind), nil
}

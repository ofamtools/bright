package dispatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// customizeTag fills in one part of a tag, by the fields of the noun that the part is about.
func (d *Dispatcher) customizeTag(ctx context.Context, args map[string]any) (Result, error) {
	name, part, noun := domain.NormalizeTagName(strArg(args, "tag")), strArg(args, "part"), strArg(args, "noun")
	if name == "" {
		return Result{}, errors.New("tag is required")
	}
	if !slices.Contains(domain.TagParts(), part) {
		return Result{}, fmt.Errorf("a tag has no part %q. There is: %s", part, strings.Join(domain.TagParts(), ", "))
	}
	schemas, err := d.store.NounSchemas(ctx)
	if err != nil {
		return Result{}, err
	}
	tag, stored, err := d.resolveTagRecord(ctx, name)
	if err != nil {
		return Result{}, err
	}
	if stored != "" {
		name = stored
	}
	if part == domain.TagMade {
		if noun = tag.StringProp(domain.TagMakes); noun == "" {
			return Result{}, fmt.Errorf("#%s makes no record yet. Say first of which noun: --prop %s --value question", name, domain.TagMakes)
		}
	}
	schema, ok := domain.TagPartSchema(schemas, part, noun)
	if !ok {
		return Result{}, fmt.Errorf("there is no noun %q", noun)
	}
	values := maps.Clone(jsonMapArg(args, "values"))
	if prop := strArg(args, "prop"); prop != "" {
		text, given := args["value"]
		switch {
		case boolArg(args, "clear", false):
			values[prop] = nil
		case !given:
			return Result{}, fmt.Errorf("give a value for %s, or clear", prop)
		default:
			values[prop] = text
		}
	}
	if len(values) == 0 {
		return Result{}, errors.New("nothing to fill in: give prop and value, or values")
	}
	for key, value := range values {
		spec, has := schema.PropertySpec(key)
		if !has && part == domain.TagFills && noun == domain.TagEveryNoun {
			has = slices.ContainsFunc(schemas, func(sc domain.NounSchema) bool { _, own := sc.PropertySpec(key); return own })
		}
		if !has {
			return Result{}, fmt.Errorf("%s has no property %q", schema.Kind, key)
		}
		if text, typed := value.(string); typed {
			values[key] = spec.ReadValue(text)
		}
	}
	if tag.ID == "" {
		if tag, err = d.ensureTagRecord(ctx, name, nil); err != nil {
			return Result{}, err
		}
	}
	tag, err = d.patchWithRules(ctx, tag.Ref(), tag.TagPartPatch(part, noun, values))
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: "tag.customize", Message: "Changed what #" + name + " does", Done: tag}, nil
}

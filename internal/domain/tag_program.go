package domain

import (
	"maps"
	"slices"
	"strings"
)

const (
	// TagProgramsSetting turns off all that a tag does beyond being attached.
	TagProgramsSetting = "ui.tag_programs"
	// TagsPageSetting shows the Tags page in the page picker and the page pins.
	TagsPageSetting = "ui.tags_page"
	// AutoAnswerSpawnedQuestionsSetting toggles automatically populating my_question.answer
	// when an agent pane spawned for an #ask tag finishes a turn with a response.
	AutoAnswerSpawnedQuestionsSetting = "signals.auto_answer_spawned_questions"
	// AutoUpdateSpawnedAgentTasksSetting toggles deterministically syncing status and progress
	// updates on linked agent_task records when their pane finishes a turn, needs input, fails,
	// or receives a follow-up prompt.
	AutoUpdateSpawnedAgentTasksSetting = "signals.auto_update_spawned_agent_tasks"

	// Properties of a tag record that say what the tag does.
	TagStrip      = "strip"
	TagProfile    = "profileId"
	TagWorksOn    = "worksOn"
	TagFillsIn    = "fillsIn"
	TagMakes      = "makes"
	TagMakesWith  = "makesWith"
	TagSpawnsPane = "spawnsPane"
	// MentionedTags are the tags that a record has only because a text quotes them, as an
	// example does. They are there to be found and do nothing.
	MentionedTags = "mentionedTags"
	TagEveryNoun  = "*"    // the part of fillsIn for each noun that has the property
	MadeByTagEdge = "made" // from the tagged record to what its tag made
)

// machineTexts are long texts that a program writes. A `#` in them is no tag, unless the schema
// says so.
var machineTexts = []string{
	"output", "response", "transcript", "error", "lastError", "code", "steps", "summary", "outline", "content",
	"files", "handoff", "told", "words",
}

// InlineTagFields are the written properties whose text is read for tags, the usual ones first.
func InlineTagFields(schema NounSchema, props map[string]any) []string {
	keys := slices.Clone(InlineAutoTagFields)
	for _, key := range slices.Sorted(maps.Keys(props)) {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	var out []string
	for _, key := range keys {
		if _, text := props[key].(string); text && readsInlineTags(schema, key) {
			out = append(out, key)
		}
	}
	return out
}

func readsInlineTags(schema NounSchema, key string) bool {
	spec, declared := schema.PropertySpec(key)
	switch {
	case spec.InlineTags != nil:
		return *spec.InlineTags
	case slices.Contains(InlineAutoTagFields, key):
		return true
	case !declared:
		return false
	}
	return key == schema.EffectiveLabelProp() || spec.Type.IsLongText() && !slices.Contains(machineTexts, key)
}

// keepsWords is true for records of what was said or sent. Their text is never changed.
func keepsWords(kind string) bool {
	return slices.Contains([]string{"turn", "message", "answer"}, kind)
}

// TagProgram is what a tag does beyond being attached, as its record says it.
type TagProgram struct {
	name, profile, makes string
	strip                bool
	spawnsPane           bool
	hasSpawnsPane        bool
	worksOn              []string
	fillsIn              map[string]map[string]any
	makesWith            map[string]any
}

func (p *TagProgram) loadRecord(r Record) {
	p.name = strings.ToLower(NormalizeTagName(r.StringProp("name")))
	p.profile = strings.TrimSpace(r.StringProp(TagProfile))
	p.makes = strings.TrimSpace(r.StringProp(TagMakes))
	p.strip = r.BoolProp(TagStrip)
	if raw, has := r.Props[TagSpawnsPane]; has && raw != nil {
		p.spawnsPane = Truthy(raw)
		p.hasSpawnsPane = true
	}
	p.fillsIn = map[string]map[string]any{}
	p.makesWith = maps.Clone(asObject(r.Props[TagMakesWith]))
	for _, kind := range strings.Split(r.StringProp(TagWorksOn), ",") {
		if kind = strings.TrimSpace(kind); kind != "" {
			p.worksOn = append(p.worksOn, kind)
		}
	}
	for kind, values := range asObject(r.Props[TagFillsIn]) {
		p.fillsIn[kind] = maps.Clone(asObject(values))
	}
}

// TagProgram reads what a tag record does.
func (r Record) TagProgram() TagProgram {
	var p TagProgram
	p.loadRecord(r)
	return p
}

func asObject(v any) map[string]any {
	obj, _ := v.(map[string]any)
	return obj
}

func (p TagProgram) Name() string        { return p.name }
func (p TagProgram) Strips() bool        { return p.strip }
func (p TagProgram) Profile() string     { return p.profile }
func (p TagProgram) Makes() string       { return p.makes }
func (p TagProgram) SpawnsPane() bool    { return p.spawnsPane }
func (p TagProgram) HasSpawnsPane() bool { return p.hasSpawnsPane }

// MakesWith are the values of the record that the tag makes.
func (p TagProgram) MakesWith() map[string]any { return maps.Clone(p.makesWith) }

// WorksOn is true for each noun when the tag names none.
func (p TagProgram) WorksOn(kind string) bool {
	return len(p.worksOn) == 0 || slices.Contains(p.worksOn, kind)
}

// FillsIn are the values that the tag gives a record of a noun. Those for every noun count only
// where the schema has the property; those for this noun win.
func (p TagProgram) FillsIn(schema NounSchema) map[string]any {
	out := map[string]any{}
	for key, value := range p.fillsIn[TagEveryNoun] {
		if _, has := schema.PropertySpec(key); has || IsCoreProperty(key) {
			out[key] = value
		}
	}
	maps.Copy(out, p.fillsIn[schema.Kind])
	return out
}

// MentionedTags are the tags that are only quoted in the texts of the record.
func (r Record) MentionedTags() []string {
	return Record{Props: map[string]any{"tags": r.Props[MentionedTags]}}.Tags()
}

// ActingTags are the tags of the record that say what to do: all but the mentioned ones.
func (r Record) ActingTags() []string {
	mentioned := r.MentionedTags()
	return slices.DeleteFunc(slices.Clone(r.Tags()), func(tag string) bool { return HasTagName(mentioned, tag) })
}

// HasTagName looks for a tag in a list of names, in capitals or not.
func HasTagName(names []string, tag string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, tag) })
}

// TagBook has the programs of all tags by name.
type TagBook struct{ byName map[string]TagProgram }

func NewTagBook(tags []Record) TagBook {
	b := TagBook{byName: map[string]TagProgram{}}
	for _, rec := range tags {
		if p := rec.TagProgram(); p.Name() != "" && !rec.BoolProp("archived") {
			b.byName[p.Name()] = p
		}
	}
	return b
}

// For is the program of a tag, if it has one that works on this noun.
func (b TagBook) For(tag, kind string) (TagProgram, bool) {
	p, ok := b.byName[strings.ToLower(NormalizeTagName(tag))]
	return p, ok && p.WorksOn(kind)
}

// Profile is the model profile that the first of these tags brings along.
func (b TagBook) Profile(kind string, tags []string) string {
	for _, tag := range tags {
		if p, ok := b.For(tag, kind); ok && p.Profile() != "" {
			return p.Profile()
		}
	}
	return ""
}

// Fill gives props the values of the tags. What was written along stays, unless it is empty or
// only the usual value. The first tag that has a value for a property wins.
func (b TagBook) Fill(schema NounSchema, tags []string, written, props map[string]any) {
	filled := map[string]bool{}
	for _, tag := range tags {
		p, ok := b.For(tag, schema.Kind)
		if !ok {
			continue
		}
		for key, value := range p.FillsIn(schema) {
			if key == "tags" {
				continue // they are added, see MoreTags
			}
			said, usual := FormatValue(written[key]), ""
			if spec, has := schema.PropertySpec(key); has {
				usual = FormatValue(spec.Default)
			}
			if filled[key] || said != "" && said != usual {
				continue
			}
			props[key], filled[key] = value, true
		}
	}
}

// MoreTags are the tags that these tags bring along. Those only come with them and do nothing.
func (b TagBook) MoreTags(schema NounSchema, tags []string) []string {
	var out []string
	for _, tag := range tags {
		if p, ok := b.For(tag, schema.Kind); ok {
			out = append(out, Record{Props: p.FillsIn(schema)}.Tags()...)
		}
	}
	return out
}

// TagReading is what the texts of a write say about tags.
type TagReading struct {
	props  map[string]any
	names  []string
	acting []string
}

// Props is the write with the texts as they are saved.
func (r TagReading) Props() map[string]any { return r.props }

// Names are all tags of the texts. Acting are those that are not only mentioned in a quote.
func (r TagReading) Names() []string  { return r.names }
func (r TagReading) Acting() []string { return r.acting }

func (r *TagReading) recordTag(tag InlineTag) {
	if !slices.Contains(r.names, tag.Name) {
		r.names = append(r.names, tag.Name)
	}
	if !tag.Quoted && !slices.Contains(r.acting, tag.Name) {
		r.acting = append(r.acting, tag.Name)
	}
}

func (r *TagReading) setProp(key string, val any) { r.props[key] = val }

// ReadTags finds the tags in the texts of a write, and takes out those that are not to stay.
func (b TagBook) ReadTags(schema NounSchema, props map[string]any, strips bool) TagReading {
	r := TagReading{props: maps.Clone(props)}
	body, _ := props["body"].(string)
	for _, key := range InlineTagFields(schema, props) {
		text := props[key].(string)
		if key == "title" && schema.Kind == "task" && strings.TrimSpace(body) != "" && text == CompactTaskTitle(body) {
			continue // the body says it all, and the short form can cut a quote in two
		}
		for _, tag := range InlineTags(text) {
			r.recordTag(tag)
		}
		if strips && !keepsWords(schema.Kind) {
			r.setProp(key, StripInlineTags(text, func(tag InlineTag) bool {
				p, ok := b.For(tag.Name, schema.Kind)
				return !tag.Quoted && (tag.Drop || ok && p.Strips())
			}))
		}
	}
	r.keepTaskTitle(schema.Kind, props)
	return r
}

// keepTaskTitle shortens the title of a task anew when it was the short form of its full text.
func (r TagReading) keepTaskTitle(kind string, was map[string]any) {
	body, hasBody := was["body"].(string)
	title, hasTitle := was["title"].(string)
	text, _ := r.props["body"].(string)
	if kind != "task" || !hasBody || !hasTitle || text == body || strings.TrimSpace(body) == "" || title != CompactTaskTitle(body) {
		return
	}
	r.props["title"] = CompactTaskTitle(text)
	if !IsLongTaskTitle(text) {
		r.props["body"] = ""
	}
}

// MadeByTag are the properties of the record that a tag makes from another one: its text without
// the tag as the label, the links that both nouns have, and what the tag says.
func (p TagProgram) MadeByTag(from Record, fromSchema, schema NounSchema) (map[string]any, bool) {
	text := from.StringProp(fromSchema.EffectiveLabelProp())
	if from.Kind == "task" {
		text = from.TaskBody()
	}
	text = strings.TrimSpace(StripInlineTags(text, func(tag InlineTag) bool { return tag.Name == p.name }))
	if text == "" || len(InlineTags(text)) == 1 && strings.TrimLeft(text, "#") == p.name {
		return nil, false
	}
	props := map[string]any{"tags": MergeAutoTags(schema.Kind, []string{p.name})}
	props[schema.EffectiveLabelProp()] = CompactTaskTitle(text)
	if IsLongTaskTitle(text) {
		for _, long := range []string{"details", "body", "description"} {
			if _, has := schema.PropertySpec(long); has {
				props[long] = text
				break
			}
		}
	}
	for _, spec := range schema.Properties {
		if spec.Type != PropRef {
			continue
		}
		if spec.Name == from.Kind+"Id" && spec.TargetKind == from.Kind {
			props[spec.Name] = from.ID
		} else if theirs, has := fromSchema.PropertySpec(spec.Name); has && spec.Name != "parentId" && theirs.TargetKind == spec.TargetKind && from.StringProp(spec.Name) != "" {
			props[spec.Name] = from.StringProp(spec.Name)
		}
	}
	maps.Copy(props, p.makesWith)
	return props, true
}

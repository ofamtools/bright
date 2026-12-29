package defs

import (
	"context"
	"io/fs"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/defs/fieldval"
)

type (
	Ref        = fieldval.Ref
	Origin     = fieldval.Origin
	ValueKind  = fieldval.ValueKind
	FieldValue = fieldval.FieldValue
	Field      = fieldval.Field
	Problem    = fieldval.Problem
	Surface    = fieldval.Surface
)

const (
	OriginBuiltin             = fieldval.OriginBuiltin
	OriginOwner               = fieldval.OriginOwner
	OriginExtension           = fieldval.OriginExtension
	OriginInherited           = fieldval.OriginInherited
	BackendOnly               = fieldval.BackendOnly
	WindowOnly                = fieldval.WindowOnly
	WindowWithBackendFallback = fieldval.WindowWithBackendFallback

	Absent = fieldval.Absent
	Null   = fieldval.Null
	Empty  = fieldval.Empty
	Bool   = fieldval.Bool
	Int    = fieldval.Int
	Float  = fieldval.Float
	Text   = fieldval.Text
	Time   = fieldval.Time
	RefTo  = fieldval.RefTo
	List   = fieldval.List
	Object = fieldval.Object
)

var (
	AbsentValue = fieldval.AbsentValue
	NullValue   = fieldval.NullValue
	EmptyValue  = fieldval.EmptyValue
	BoolValue   = fieldval.BoolValue
	IntValue    = fieldval.IntValue
	FloatValue  = fieldval.FloatValue
	TextValue   = fieldval.TextValue
	TimeValue   = fieldval.TimeValue
	RefValue    = fieldval.RefValue
	ListValue   = fieldval.ListValue
	ObjectValue = fieldval.ObjectValue
)

// Definitions is the 8-method subsystem facade for validated layered definitions.
type Definitions interface {
	Load(ctx context.Context, layers ...Layer) (Version, []Problem)
	Noun(kind string) (NounDef, bool)
	Property(kind, name string) (Property, bool)
	Action(id ActionID) (ActionSpec, bool)
	View(id string) (ViewRecord, bool)
	Bindings(chain ContextChain) []Binding
	Problems() []Problem
	Watch(ctx context.Context) <-chan Version
}

type (
	Version      uint64
	ActionID     string
	ContextChain []ScopeRef
)

type Option struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	Tone  string `json:"tone,omitempty"`
}

type Property struct {
	Name     string     `json:"name"`
	Title    string     `json:"title,omitempty"`
	Help     string     `json:"help,omitempty"`
	Type     string     `json:"type"`
	Many     bool       `json:"many,omitempty"`
	Required bool       `json:"required,omitempty"`
	Options  []Option   `json:"options,omitempty"`
	RefKinds []string   `json:"refKinds,omitempty"`
	Default  FieldValue `json:"default,omitzero"`
}

type EdgeDef struct {
	Relation string   `json:"relation"`
	Kinds    []string `json:"kinds,omitempty"`
	SyncedBy string   `json:"syncedBy,omitempty"`
}

type Retention struct {
	Keep     time.Duration `json:"keep,omitempty"`
	MaxCount int           `json:"maxCount,omitempty"`
}

type NounDef struct {
	Kind       string     `json:"kind"`
	Title      string     `json:"title,omitempty"`
	Icon       string     `json:"icon,omitempty"`
	Tone       string     `json:"tone,omitempty"`
	Properties []Property `json:"properties,omitempty"`
	Edges      []EdgeDef  `json:"edges,omitempty"`
	Retention  Retention  `json:"retention,omitempty"`
}

type ActionSpec struct {
	ID          ActionID   `json:"id"`
	Noun        string     `json:"noun,omitempty"`
	Verb        string     `json:"verb,omitempty"`
	Title       string     `json:"title,omitempty"`
	Description string     `json:"description,omitempty"`
	Mode        string     `json:"mode,omitempty"`
	DefaultKey  string     `json:"defaultKey,omitempty"`
	When        string     `json:"when,omitempty"`
	Params      []Property `json:"params,omitempty"`
	Result      []Property `json:"result,omitempty"`
	Surface     Surface    `json:"surface,omitempty"`
}

type ViewRecord struct {
	ID         string   `json:"id"`
	Title      string   `json:"title,omitempty"`
	Noun       string   `json:"noun,omitempty"`
	Shape      string   `json:"shape,omitempty"`
	Properties []string `json:"properties,omitempty"`
	Fields     []Field  `json:"fields,omitempty"`
}

type ScopeRef struct {
	Ref      Ref    `json:"ref,omitempty"`
	Property string `json:"property,omitempty"`
	Trait    string `json:"trait,omitempty"`
}

type Binding struct {
	ID       string   `json:"id"`
	Mode     string   `json:"mode,omitempty"`
	When     string   `json:"when,omitempty"`
	Scope    ScopeRef `json:"scope,omitempty"`
	Keys     []string `json:"keys"`
	Action   ActionID `json:"action"`
	Args     []Field  `json:"args,omitempty"`
	Priority int      `json:"priority,omitempty"`
	Origin   Origin   `json:"origin,omitempty"`
}

type Record struct {
	Ref    Ref     `json:"ref"`
	Fields []Field `json:"fields,omitempty"`
}

type Layer struct {
	Origin   Origin       `json:"origin,omitempty"`
	File     string       `json:"file,omitempty"`
	Nouns    []NounDef    `json:"nouns,omitempty"`
	Actions  []ActionSpec `json:"actions,omitempty"`
	Views    []ViewRecord `json:"views,omitempty"`
	Bindings []Binding    `json:"bindings,omitempty"`
	Records  []Record     `json:"records,omitempty"`
	Removed  []Ref        `json:"removed,omitempty"`
}

// DecodeStrict strictly decodes JSON into T, rejecting unknown fields and trailing data.
func DecodeStrict[T any](file string, raw []byte) (T, []Problem) {
	return fieldval.DecodeStrict[T](file, raw)
}

// DecodeLayer strictly decodes a JSON Layer and stamps its origin and file name.
func DecodeLayer(file string, origin Origin, raw []byte) (Layer, []Problem) {
	layer, probs := DecodeStrict[Layer](file, raw)
	if len(probs) > 0 {
		return Layer{}, probs
	}
	if layer.Origin == "" {
		layer.Origin = origin
	}
	if layer.File == "" {
		layer.File = file
	}
	return layer, nil
}

// DecodeFS strictly decodes every file matching pattern in fsys in sorted order.
func DecodeFS(fsys fs.FS, pattern string, origin Origin) ([]Layer, []Problem) {
	matches, err := fs.Glob(fsys, pattern)
	if err != nil {
		return nil, []Problem{{File: pattern, Message: err.Error(), Refused: true}}
	}
	slices.Sort(matches)
	var layers []Layer
	var probs []Problem
	for _, name := range matches {
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			probs = append(probs, Problem{File: name, Message: err.Error(), Refused: true})
			continue
		}
		layer, lp := DecodeLayer(name, origin, raw)
		probs = append(probs, lp...)
		if len(lp) == 0 {
			layers = append(layers, layer)
		}
	}
	return layers, probs
}

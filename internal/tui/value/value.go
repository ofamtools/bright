// Package value holds the closed types that the parts of the TUI engine hand to each other. A value is not
// changed after it was made, and none of them knows a noun, a page or a product.
package value

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Ref names one record.
type Ref struct{ Kind, ID string }

// ValueKind is what a FieldValue holds.
type ValueKind uint8

const (
	Absent ValueKind = iota // nobody said anything
	Null                    // cleared on purpose
	Empty                   // set, and empty
	Bool
	Int
	Float
	Text
	Time
	RefTo
	List
	Object // for properties that are JSON
)

// Origin says who made a value or a definition: builtin, owner, extension or inherited.
type Origin string

// FieldValue is closed: private state, one constructor for each kind, and typed readers that answer false
// when the value is of another kind. It is copied a lot, so what few values need is behind a pointer.
type FieldValue struct {
	kind   ValueKind
	number uint64 // a Bool, an Int, or the bits of a Float
	text   string // also that of a Toned
	tone   string
	more   *more // never changed
}

type more struct {
	at     time.Time
	ref    Ref
	list   []FieldValue
	fields []Field
	origin Origin
}

// Field is a value with its name.
type Field struct {
	Name  string
	Value FieldValue
}

func NullValue() FieldValue         { return FieldValue{kind: Null} }
func EmptyValue() FieldValue        { return FieldValue{kind: Empty} }
func BoolOf(v bool) FieldValue      { return FieldValue{kind: Bool, number: uint64(b2i(v))} }
func IntOf(v int) FieldValue        { return FieldValue{kind: Int, number: uint64(v)} }
func FloatOf(v float64) FieldValue  { return FieldValue{kind: Float, number: math.Float64bits(v)} }
func TextOf(v string) FieldValue    { return FieldValue{kind: Text, text: v} }
func TimeOf(v time.Time) FieldValue { return FieldValue{kind: Time, more: &more{at: v}} }
func RefOf(v Ref) FieldValue        { return FieldValue{kind: RefTo, more: &more{ref: v}} }
func ListOf(v ...FieldValue) FieldValue {
	return FieldValue{kind: List, more: &more{list: slices.Clone(v)}}
}
func ObjectOf(v ...Field) FieldValue {
	return FieldValue{kind: Object, more: &more{fields: slices.Clone(v)}}
}

// Toned is a text that a source has put into words already, with the name of its theme token. It reads as an
// Object with a text and a tone.
func Toned(text, tone string) FieldValue { return FieldValue{kind: Object, text: text, tone: tone} }

func (v FieldValue) rest() more {
	if v.more == nil {
		return more{}
	}
	return *v.more
}

// From is the value with where it comes from.
func (v FieldValue) From(origin Origin) FieldValue {
	rest := v.rest()
	rest.origin = origin
	if v.kind == Object && rest.fields == nil {
		rest.fields = v.fields()
	}
	v.more = &rest
	return v
}

func (v FieldValue) fields() []Field {
	if v.kind == Object && v.more == nil {
		return []Field{{"text", TextOf(v.text)}, {"tone", TextOf(v.tone)}}
	}
	return v.rest().fields
}

func (v FieldValue) Kind() ValueKind         { return v.kind }
func (v FieldValue) Origin() Origin          { return v.rest().origin }
func (v FieldValue) Bool() (bool, bool)      { return v.number != 0, v.kind == Bool }
func (v FieldValue) Int() (int64, bool)      { return int64(v.number), v.kind == Int }
func (v FieldValue) Float() (float64, bool)  { return math.Float64frombits(v.number), v.kind == Float }
func (v FieldValue) Text() (string, bool)    { return v.text, v.kind == Text }
func (v FieldValue) Time() (time.Time, bool) { return v.rest().at, v.kind == Time }
func (v FieldValue) Ref() (Ref, bool)        { return v.rest().ref, v.kind == RefTo }
func (v FieldValue) List() ([]FieldValue, bool) {
	return slices.Clone(v.rest().list), v.kind == List
}
func (v FieldValue) Fields() ([]Field, bool) {
	return slices.Clone(v.fields()), v.kind == Object
}

// Missing is true when there is nothing to show: absent, cleared or empty.
func (v FieldValue) Missing() bool { return v.kind <= Empty }

// Holds is how a guard reads a value: false for what is missing, no, zero or an empty text.
func (v FieldValue) Holds() bool {
	switch v.kind {
	case Bool, Int:
		return v.number != 0
	case Float:
		n, _ := v.Float()
		return n != 0
	case Text:
		return v.text != ""
	case Time:
		return !v.more.at.IsZero()
	case RefTo:
		return v.more.ref != Ref{}
	case List:
		return len(v.more.list) > 0
	case Object:
		if text, tone := v.AsToned(); tone != "" {
			return text != ""
		}
		return len(v.fields()) > 0
	}
	return false
}

// AsToned reads back what Toned made. The tone is empty for any other value.
func (v FieldValue) AsToned() (text, tone string) {
	if v.kind != Object {
		return "", ""
	}
	if v.more != nil {
		text, _ = Find(v.more.fields, "text").Text()
		tone, _ = Find(v.more.fields, "tone").Text()
		return text, tone
	}
	return v.text, v.tone
}

// String is the value as people read it. A list is joined with commas; a reference has no words of its own,
// since only a source knows its label.
func (v FieldValue) String() string {
	switch v.kind {
	case Bool:
		return strconv.FormatBool(v.number != 0)
	case Int:
		return strconv.FormatInt(int64(v.number), 10)
	case Float:
		return strconv.FormatFloat(math.Float64frombits(v.number), 'f', -1, 64)
	case Text:
		return v.text
	case Time:
		if v.more.at.IsZero() {
			return ""
		}
		return v.more.at.Local().Format("2 Jan 2006 15:04")
	case List:
		return joined(v.more.list, ", ", FieldValue.String)
	case Object:
		if v.more == nil {
			return v.text
		}
		all := v.more.fields
		if len(all) >= 2 && all[0].Name == "text" && all[1].Name == "tone" {
			return all[0].Value.String()
		}
		return joined(all, ", ", func(f Field) string { return f.Name + ": " + f.Value.String() })
	}
	return ""
}

func joined[T Field | FieldValue](all []T, sep string, word func(T) string) string {
	out := make([]string, len(all))
	for i, v := range all {
		out[i] = word(v)
	}
	return strings.Join(out, sep)
}

// Compare sorts values: numbers and times by size, texts without regard to case, and what is missing first.
func Compare(a, b FieldValue) int { return a.compare(b) }

func (v FieldValue) compare(b FieldValue) int {
	if x, ok := v.size(); ok {
		if y, ok := b.size(); ok {
			return cmp.Compare(x, y)
		}
	}
	switch {
	case v.Missing() || b.Missing():
		return cmp.Compare(b2i(!v.Missing()), b2i(!b.Missing()))
	case v.kind != b.kind:
		return cmp.Compare(v.kind, b.kind)
	case v.kind == Time:
		return v.more.at.Compare(b.more.at)
	}
	return cmp.Compare(strings.ToLower(v.String()), strings.ToLower(b.String()))
}

func (v FieldValue) size() (float64, bool) {
	switch v.kind {
	case Bool, Int:
		return float64(int64(v.number)), true
	case Float:
		return v.Float()
	}
	return 0, false
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Find is the value with a name, or one that is Absent.
func Find(fields []Field, name string) FieldValue {
	for i := range fields {
		if fields[i].Name == name {
			return fields[i].Value
		}
	}
	return FieldValue{}
}

// Property describes one value of a noun or one parameter.
type Property struct {
	Name, Title, Help string
	Type              string // the ID of a form field record, open to everyone
	Many, Required    bool
	Options           []Option
	RefKinds          []string // what a picker offers first, never a limit
	Default           FieldValue
}

// Option is one choice of a property.
type Option struct{ ID, Title, Tone string }

// NounDef describes the records of one kind.
type NounDef struct {
	Kind, Title, Icon, Tone string
	Properties              []Property
}

// Record is what a source reads. It ends there: no presenter answers with one.
type Record struct {
	Ref    Ref
	Fields []Field // every property, id and dates included
}

// Loaded says how fresh an answer is, so that no page guesses.
type Loaded[T any] struct {
	Value T
	State LoadState
	Err   error
}

// LoadState is how far a read is.
type LoadState uint8

const (
	Loading LoadState = iota
	Stale
	Ready
	Failed
)

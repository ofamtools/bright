package fieldval

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// Ref identifies any record or definition by its noun kind and ID.
type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Origin names where a definition or value came from.
type Origin string

const (
	OriginBuiltin   Origin = "builtin"
	OriginOwner     Origin = "owner"
	OriginExtension Origin = "extension"
	OriginInherited Origin = "inherited"
)

// ValueKind tags the closed union stored inside a FieldValue.
type ValueKind uint8

const (
	Absent ValueKind = iota
	Null
	Empty
	Bool
	Int
	Float
	Text
	Time
	RefTo
	List
	Object
)

// FieldValue is a closed, immutable typed value with no raw `any` exposure.
type FieldValue struct {
	kind   ValueKind
	bit    bool
	whole  int64
	real   float64
	text   string
	at     time.Time
	ref    Ref
	list   []FieldValue
	fields []Field
	origin Origin
}

// Field pairs a property name with its closed FieldValue.
type Field struct {
	Name  string     `json:"name"`
	Value FieldValue `json:"value"`
}

func AbsentValue() FieldValue          { return FieldValue{kind: Absent} }
func NullValue() FieldValue            { return FieldValue{kind: Null} }
func EmptyValue() FieldValue           { return FieldValue{kind: Empty} }
func BoolValue(b bool) FieldValue      { return FieldValue{kind: Bool, bit: b} }
func IntValue(n int64) FieldValue      { return FieldValue{kind: Int, whole: n} }
func FloatValue(f float64) FieldValue  { return FieldValue{kind: Float, real: f} }
func TextValue(s string) FieldValue    { return FieldValue{kind: Text, text: s} }
func TimeValue(t time.Time) FieldValue { return FieldValue{kind: Time, at: t} }
func RefValue(r Ref) FieldValue        { return FieldValue{kind: RefTo, ref: r} }
func ListValue(items []FieldValue) FieldValue {
	return FieldValue{kind: List, list: slices.Clone(items)}
}
func ObjectValue(fields []Field) FieldValue {
	return FieldValue{kind: Object, fields: slices.Clone(fields)}
}
func (v FieldValue) WithOrigin(o Origin) FieldValue { v.origin = o; return v }

func (v FieldValue) Kind() ValueKind            { return v.kind }
func (v FieldValue) Origin() Origin             { return v.origin }
func (v FieldValue) Bool() (bool, bool)         { return v.bit, v.kind == Bool }
func (v FieldValue) Int() (int64, bool)         { return v.whole, v.kind == Int }
func (v FieldValue) Float() (float64, bool)     { return v.real, v.kind == Float }
func (v FieldValue) Text() (string, bool)       { return v.text, v.kind == Text }
func (v FieldValue) Time() (time.Time, bool)    { return v.at, v.kind == Time }
func (v FieldValue) Ref() (Ref, bool)           { return v.ref, v.kind == RefTo }
func (v FieldValue) List() ([]FieldValue, bool) { return slices.Clone(v.list), v.kind == List }
func (v FieldValue) Fields() ([]Field, bool)    { return slices.Clone(v.fields), v.kind == Object }

// IsZero reports an Absent value, so `omitzero` fields leave it out of the JSON.
func (v FieldValue) IsZero() bool { return v.kind == Absent }

func (v FieldValue) MarshalJSON() ([]byte, error) {
	switch v.kind {
	case Absent, Null:
		return []byte("null"), nil
	case Empty:
		return []byte(`""`), nil
	case Bool:
		return json.Marshal(v.bit)
	case Int:
		return json.Marshal(v.whole)
	case Float:
		return json.Marshal(v.real)
	case Text:
		return json.Marshal(v.text)
	case Time:
		return json.Marshal(v.at.UTC().Format(time.RFC3339Nano))
	case RefTo:
		return json.Marshal(v.ref)
	case List:
		if len(v.list) == 0 {
			return []byte("[]"), nil
		}
		return json.Marshal(v.list)
	case Object:
		var buf bytes.Buffer
		buf.WriteByte('{')
		for i, f := range v.fields {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := json.Marshal(f.Name)
			if err != nil {
				return nil, err
			}
			vb, err := json.Marshal(f.Value)
			if err != nil {
				return nil, err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			buf.Write(vb)
		}
		buf.WriteByte('}')
		return buf.Bytes(), nil
	default:
		return nil, fmt.Errorf("unknown FieldValue kind %d", v.kind)
	}
}

func (v *FieldValue) UnmarshalJSON(data []byte) error {
	b := bytes.TrimSpace(data)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*v = NullValue()
		return nil
	}
	switch b[0] {
	case 't', 'f':
		var x bool
		err := json.Unmarshal(b, &x)
		*v = BoolValue(x)
		return err
	case '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*v = EmptyValue()
			return nil
		}
		*v = TextValue(s)
		return nil
	case '[':
		var items []FieldValue
		err := json.Unmarshal(b, &items)
		*v = ListValue(items)
		return err
	case '{':
		return v.unmarshalObject(b)
	default:
		var num json.Number
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if err := dec.Decode(&num); err != nil {
			return err
		}
		if n, err := num.Int64(); err == nil {
			*v = IntValue(n)
			return nil
		}
		f, err := num.Float64()
		*v = FloatValue(f)
		return err
	}
}

func (v *FieldValue) unmarshalObject(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if _, err := dec.Token(); err != nil {
		return err
	}
	var fields []Field
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		var fv FieldValue
		if err := dec.Decode(&fv); err != nil {
			return err
		}
		fields = append(fields, Field{Name: tok.(string), Value: fv})
	}
	_, err := dec.Token()
	*v = ObjectValue(fields)
	return err
}

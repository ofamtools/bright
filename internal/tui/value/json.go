package value

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// Fields are named values that JSON writes as one object. Their order is kept, since a view asks the guards
// of a choice from the first to the last.
type Fields []Field

func (f *Fields) UnmarshalJSON(raw []byte) error {
	var v FieldValue
	if err := v.UnmarshalJSON(raw); err != nil {
		return err
	}
	fields, ok := v.Fields()
	if !ok {
		return fmt.Errorf("want an object, got %.40s", raw)
	}
	*f = fields
	return nil
}

// UnmarshalJSON reads any JSON. A number without a fraction is an Int.
func (v *FieldValue) UnmarshalJSON(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	out, err := decode(dec)
	if err == nil {
		*v = out
	}
	return err
}

func decode(dec *json.Decoder) (FieldValue, error) {
	tok, err := dec.Token()
	if err != nil {
		return FieldValue{}, err
	}
	switch tok := tok.(type) {
	case bool:
		return BoolOf(tok), nil
	case string:
		return TextOf(tok), nil
	case json.Number:
		if n, err := tok.Int64(); err == nil {
			return IntOf(int(n)), nil
		}
		n, err := tok.Float64()
		return FloatOf(n), err
	case json.Delim:
		if tok == '[' {
			return decodeList(dec)
		}
		return decodeObject(dec)
	}
	return NullValue(), nil
}

func decodeList(dec *json.Decoder) (FieldValue, error) {
	list := []FieldValue{}
	for dec.More() {
		v, err := decode(dec)
		if err != nil {
			return FieldValue{}, err
		}
		list = append(list, v)
	}
	_, err := dec.Token()
	return ListOf(list...), err
}

func decodeObject(dec *json.Decoder) (FieldValue, error) {
	fields := []Field{}
	for dec.More() {
		name, err := decode(dec)
		if err != nil {
			return FieldValue{}, err
		}
		v, err := decode(dec)
		if err != nil {
			return FieldValue{}, err
		}
		fields = append(fields, Field{name.text, v})
	}
	_, err := dec.Token()
	return ObjectOf(fields...), err
}

func (v FieldValue) MarshalJSON() ([]byte, error) {
	switch v.kind {
	case Bool:
		return json.Marshal(v.number != 0)
	case Int:
		return json.Marshal(int64(v.number))
	case Float:
		return json.Marshal(math.Float64frombits(v.number))
	case Text, Empty:
		return json.Marshal(v.text)
	case Time:
		return json.Marshal(v.more.at.Format(time.RFC3339Nano))
	case RefTo:
		return json.Marshal(v.more.ref.Kind + ":" + v.more.ref.ID)
	case List:
		if v.more.list == nil {
			return []byte("[]"), nil
		}
		return json.Marshal(v.more.list)
	case Object:
		return Fields(v.fields()).MarshalJSON()
	}
	return []byte("null"), nil
}

func (f Fields) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, field := range f {
		if i > 0 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(field.Name)
		if err != nil {
			return nil, err
		}
		val, err := field.Value.MarshalJSON()
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(val)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

package taskmaster

import (
	"bytes"
	"encoding/json"
	"errors"
)

// object is a JSON object that keeps its keys in the order of the file, so
// that writing tasks.json back changes only the fields that were edited.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

var errNotObject = errors.New("not a JSON object")

func newObject() *object { return &object{vals: map[string]json.RawMessage{}} }

// parseObject reads one JSON object (a duplicated key keeps its first place, the last value).
func parseObject(raw []byte) (*object, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errNotObject
	}
	o := newObject()
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, ok := kt.(string)
		if !ok {
			return nil, errNotObject
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		o.set(k, v)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *object) has(k string) bool { _, ok := o.vals[k]; return ok }

func (o *object) get(k string) json.RawMessage { return o.vals[k] }

func (o *object) set(k string, v json.RawMessage) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

// setValue stores v encoded as JSON (no HTML escaping, as task-master writes it).
func (o *object) setValue(k string, v any) {
	o.set(k, encode(v))
}

// str is the field as a string ("" when missing or not a string).
func (o *object) str(k string) string {
	var s string
	if json.Unmarshal(o.vals[k], &s) != nil {
		return ""
	}
	return s
}

func encode(v any) json.RawMessage {
	if o, ok := v.(*object); ok {
		return o.marshal()
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}

// marshal writes the object compact, keys in order.
func (o *object) marshal() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(encode(k))
		b.WriteByte(':')
		v := o.vals[k]
		var c bytes.Buffer
		if json.Compact(&c, v) == nil {
			v = c.Bytes()
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// objects reads a JSON array of objects (an entry that is not an object fails).
func objects(raw json.RawMessage) ([]*object, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]*object, 0, len(items))
	for _, it := range items {
		o, err := parseObject(it)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

func marshalObjects(list []*object) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, o := range list {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(o.marshal())
	}
	b.WriteByte(']')
	return b.Bytes()
}

// pretty indents compact JSON with two spaces, like JSON.stringify(v, null, 2).
func pretty(raw []byte) []byte {
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return raw
	}
	return b.Bytes()
}

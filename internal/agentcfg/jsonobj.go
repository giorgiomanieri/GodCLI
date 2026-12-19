package agentcfg

import (
	"bytes"
	"encoding/json"
	"errors"
)

// object is a JSON object that keeps its keys in order and its values as
// written, so changing one key rewrites nothing else.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func newObject() *object { return &object{vals: map[string]json.RawMessage{}} }

// parseObject reads a JSON object; empty input is an empty object.
func parseObject(data []byte) (*object, error) {
	o := newObject()
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return o, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, ok := tok.(string)
		if !ok {
			return nil, errors.New("bad key")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		o.set(k, raw)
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

// setValue stores any Go value, marshalled.
func (o *object) setValue(k string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	o.set(k, raw)
	return nil
}

func (o *object) del(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			break
		}
	}
}

// child is the object under k (a new one when it is missing or not an object).
func (o *object) child(k string) *object {
	if raw := o.vals[k]; raw != nil {
		if c, err := parseObject(raw); err == nil {
			return c
		}
	}
	return newObject()
}

// setChild stores c under k.
func (o *object) setChild(k string, c *object) {
	raw, _ := c.marshal()
	o.set(k, raw)
}

func (o *object) marshal() (json.RawMessage, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		b.Write(o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// pretty is the object as a file: two-space indent and a final newline.
func (o *object) pretty() ([]byte, error) {
	raw, _ := o.marshal()
	var b bytes.Buffer
	if err := json.Indent(&b, raw, "", "  "); err != nil {
		return nil, err
	}
	b.WriteByte('\n')
	return b.Bytes(), nil
}

// readObjectFile reads a JSON object file; missing is empty, invalid is an error.
func readObjectFile(path string) (*object, error) {
	data, err := readFile(path)
	if err != nil {
		return nil, err
	}
	o, err := parseObject(data)
	if err != nil {
		return nil, errf(409, "CONFIG_INVALID", "%s is not valid JSON: GodCLI does not change it", path)
	}
	return o, nil
}

// updateObjectFile reads, changes and atomically writes a JSON object file.
func updateObjectFile(path string, change func(o *object) error) error {
	unlock := lockFile(path)
	defer unlock()
	o, err := readObjectFile(path)
	if err != nil {
		return err
	}
	if err := change(o); err != nil {
		return err
	}
	data, err := o.pretty()
	if err != nil {
		return err
	}
	return writeAtomic(path, data)
}

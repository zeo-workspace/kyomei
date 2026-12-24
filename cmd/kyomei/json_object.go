package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

// jsonObject is a JSON object that keeps its keys in the order they came in,
// for a file its owner also edits by hand. A map would sort them.
type jsonObject []jsonMember

type jsonMember struct {
	key   string
	value json.RawMessage
}

// parseJSONObject reads an object; an empty file is an empty one.
func parseJSONObject(raw []byte) (jsonObject, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return jsonObject{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	start, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if start != json.Delim('{') {
		return nil, errors.New("it is not a JSON object")
	}
	object := jsonObject{}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := name.(string)
		if !ok {
			return nil, errors.New("a key is not a string")
		}
		if _, twice := object.get(key); twice {
			return nil, fmt.Errorf("the key %q is there twice", key)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		object = append(object, jsonMember{key, value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("something follows the JSON object")
	}

	return object, nil
}

func (o jsonObject) get(key string) (json.RawMessage, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}

	return nil, false
}

// child is the object under key; absent, an empty one.
func (o jsonObject) child(key string) (jsonObject, error) {
	raw, ok := o.get(key)
	if !ok {
		return jsonObject{}, nil
	}
	child, err := parseJSONObject(raw)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", key, err)
	}

	return child, nil
}

// set replaces key's value where it stands, or adds it at the end.
func (o jsonObject) set(key string, value json.RawMessage) jsonObject {
	for i := range o {
		if o[i].key == key {
			o[i].value = value

			return o
		}
	}

	return append(o, jsonMember{key, value})
}

func (o jsonObject) without(key string) jsonObject {
	return slices.DeleteFunc(o, func(m jsonMember) bool { return m.key == key })
}

// encode writes the object compactly. Values go out as they came: Marshal
// would escape the <, > and & of a hook's command.
func (o jsonObject) encode() (json.RawMessage, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := writeJSONString(&out, m.key); err != nil {
			return nil, err
		}
		out.WriteByte(':')
		out.Write(m.value)
	}
	out.WriteByte('}')

	return out.Bytes(), nil
}

func writeJSONString(out *bytes.Buffer, s string) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return err
	}
	out.Truncate(out.Len() - 1) // the newline Encode adds

	return nil
}

// indented is the object as Claude Code writes its settings: two spaces.
func (o jsonObject) indented() ([]byte, error) {
	compact, err := o.encode()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, compact, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')

	return out.Bytes(), nil
}

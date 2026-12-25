package placement

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// object is a JSON object that keeps the order of its keys. The last value of
// a repeated key counts.
type object struct {
	keys   []string
	values map[string]any
}

func (o *object) set(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func newObject() *object { return &object{values: map[string]any{}} }

// MarshalJSON writes the members in the order in which they were set.
func (o *object) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(o.values[key])
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// decode parses a request body into *object, []any, string, json.Number, bool
// and nil.
func decode(data []byte) (any, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("Expecting value: line 1 column 1 (char 0)")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("Extra data")
	}
	return value, nil
}

func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		values := []any{}
		for decoder.More() {
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		_, err := decoder.Token()
		return values, err
	case json.Delim('{'):
		values := newObject()
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			values.set(key.(string), value)
		}
		_, err := decoder.Token()
		return values, err
	}
	return token, nil
}

// repr is the Python repr of a decoded value.
func repr(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case bool:
		if value {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(value)
	case json.Number:
		return pythontext.NumberRepr(value)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = repr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case *object:
		items := make([]string, len(value.keys))
		for i, key := range value.keys {
			items[i] = pythontext.Repr(key) + ": " + repr(value.values[key])
		}
		return "{" + strings.Join(items, ", ") + "}"
	}
	return ""
}

func isInteger(number json.Number) bool {
	if !strings.ContainsAny(number.String(), ".eE") {
		return true
	}
	value, err := number.Float64()
	return err == nil && value == math.Trunc(value)
}

// integer reads a value that the schema accepted, held to the range of int.
func integer(value any) int {
	number, ok := value.(json.Number)
	if !ok {
		return 0
	}
	parsed, err := number.Int64()
	if err == nil {
		return int(parsed)
	}
	float, _ := number.Float64()
	switch {
	case float >= math.MaxInt64:
		return math.MaxInt64
	case float <= math.MinInt64:
		return math.MinInt64
	}
	return int(float)
}

func (o *object) object(key string) *object {
	value, ok := o.values[key].(*object)
	if !ok {
		return newObject()
	}
	return value
}

func (o *object) has(key string) bool {
	_, ok := o.values[key]
	return ok
}

func (o *object) text(key string) string {
	value, _ := o.values[key].(string)
	return value
}

// optionalText is nil for a missing or null value.
func (o *object) optionalText(key string) *string {
	value, ok := o.values[key].(string)
	if !ok {
		return nil
	}
	return &value
}

func (o *object) optionalInteger(key string) *int {
	if _, ok := o.values[key].(json.Number); !ok {
		return nil
	}
	value := integer(o.values[key])
	return &value
}

func (o *object) texts(key string) []string { return texts(o.values[key]) }

func texts(value any) []string {
	items, _ := value.([]any)
	texts := make([]string, 0, len(items))
	for _, item := range items {
		text, _ := item.(string)
		texts = append(texts, text)
	}
	return texts
}

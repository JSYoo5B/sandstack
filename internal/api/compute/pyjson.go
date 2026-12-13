package compute

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

type pyKind int

const (
	pyNull pyKind = iota
	pyBool
	pyInt
	pyFloat
	pyString
	pyList
	pyDict
)

type pyValue struct {
	kind   pyKind
	text   string
	flag   bool
	number float64
	items  []pyValue
	keys   []string
	fields map[string]pyValue
}

var errMalformedBody = errors.New("Malformed request body")

func decodePython(data []byte) (pyValue, error) {
	if !utf8.Valid(data) {
		return pyValue{}, errMalformedBody
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodePythonValue(decoder)
	if err != nil {
		return pyValue{}, errMalformedBody
	}
	if _, err := decoder.Token(); err != io.EOF {
		return pyValue{}, errMalformedBody
	}
	return value, nil
}

func decodePythonValue(decoder *json.Decoder) (pyValue, error) {
	token, err := decoder.Token()
	if err != nil {
		return pyValue{}, err
	}
	switch token := token.(type) {
	case nil:
		return pyValue{kind: pyNull}, nil
	case bool:
		return pyValue{kind: pyBool, flag: token}, nil
	case string:
		return pyValue{kind: pyString, text: token}, nil
	case json.Number:
		return pythonNumber(string(token))
	case json.Delim:
		if token == '[' {
			list := pyValue{kind: pyList, items: []pyValue{}}
			for decoder.More() {
				item, err := decodePythonValue(decoder)
				if err != nil {
					return pyValue{}, err
				}
				list.items = append(list.items, item)
			}
			_, err := decoder.Token()
			return list, err
		}
		dict := pyValue{kind: pyDict, fields: map[string]pyValue{}}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return pyValue{}, err
			}
			name := key.(string)
			item, err := decodePythonValue(decoder)
			if err != nil {
				return pyValue{}, err
			}
			if _, seen := dict.fields[name]; !seen {
				dict.keys = append(dict.keys, name)
			}
			dict.fields[name] = item
		}
		_, err := decoder.Token()
		return dict, err
	}
	return pyValue{}, errMalformedBody
}

func pythonNumber(literal string) (pyValue, error) {
	if !strings.ContainsAny(literal, ".eE") {
		value, _ := strconv.ParseFloat(literal, 64)
		text := strings.TrimPrefix(literal, "-")
		if text != "0" && strings.HasPrefix(literal, "-") {
			text = literal
		}
		return pyValue{kind: pyInt, text: text, number: value}, nil
	}
	value, err := strconv.ParseFloat(literal, 64)
	if err != nil && !math.IsInf(value, 0) {
		return pyValue{}, err
	}
	return pyValue{kind: pyFloat, text: pythonFloatRepr(value), number: value}, nil
}

func (v pyValue) isNumber() bool {
	return v.kind == pyInt || v.kind == pyFloat
}

func (v pyValue) isInteger() bool {
	return v.kind == pyInt || (v.kind == pyFloat && v.number == math.Trunc(v.number) && !math.IsInf(v.number, 0))
}

func (v pyValue) field(name string) (pyValue, bool) {
	value, ok := v.fields[name]
	return value, ok
}

func (v pyValue) repr() string {
	switch v.kind {
	case pyNull:
		return "None"
	case pyBool:
		if v.flag {
			return "True"
		}
		return "False"
	case pyInt, pyFloat:
		return v.text
	case pyString:
		return pythonRepr(v.text)
	case pyList:
		items := make([]string, len(v.items))
		for i, item := range v.items {
			items[i] = item.repr()
		}
		return "[" + strings.Join(items, ", ") + "]"
	default:
		items := make([]string, len(v.keys))
		for i, key := range v.keys {
			items[i] = pythonRepr(key) + ": " + v.fields[key].repr()
		}
		return "{" + strings.Join(items, ", ") + "}"
	}
}

func (v pyValue) str() string {
	if v.kind == pyString {
		return v.text
	}
	return v.repr()
}

func (v pyValue) MarshalJSON() ([]byte, error) {
	switch v.kind {
	case pyNull:
		return []byte("null"), nil
	case pyBool:
		return json.Marshal(v.flag)
	case pyInt, pyFloat:
		if math.IsInf(v.number, 0) {
			if v.number > 0 {
				return []byte("Infinity"), nil
			}
			return []byte("-Infinity"), nil
		}
		return []byte(v.text), nil
	case pyString:
		return json.Marshal(v.text)
	case pyList:
		return json.Marshal(v.items)
	default:
		var out bytes.Buffer
		out.WriteByte('{')
		for i, key := range v.keys {
			if i > 0 {
				out.WriteByte(',')
			}
			name, _ := json.Marshal(key)
			value, err := v.fields[key].MarshalJSON()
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
}

func pythonFloatRepr(value float64) string {
	switch {
	case math.IsInf(value, 1):
		return "inf"
	case math.IsInf(value, -1):
		return "-inf"
	case math.IsNaN(value):
		return "nan"
	}
	scientific := strconv.FormatFloat(value, 'e', -1, 64)
	mantissa, exponentText, _ := strings.Cut(scientific, "e")
	exponent, _ := strconv.Atoi(exponentText)
	if exponent < -4 || exponent >= 16 {
		sign := "+"
		if exponent < 0 {
			sign = "-"
			exponent = -exponent
		}
		return mantissa + "e" + sign + fmt.Sprintf("%02d", exponent)
	}
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

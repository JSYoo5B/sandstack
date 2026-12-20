package identity

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type pyPair struct {
	key   string
	value any
}

type pyDict []pyPair

func (d pyDict) get(key string) (any, bool) {
	for _, pair := range d {
		if pair.key == key {
			return pair.value, true
		}
	}
	return nil, false
}

func pyRepr(value any) string {
	switch typed := value.(type) {
	case nil:
		return "None"
	case bool:
		if typed {
			return "True"
		}
		return "False"
	case string:
		return pythontext.Repr(typed)
	case json.Number:
		return pyNumberRepr(typed)
	case float64:
		return pyFloatRepr(typed)
	case int:
		return strconv.Itoa(typed)
	case []any:
		items := make([]string, len(typed))
		for i, item := range typed {
			items[i] = pyRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case []string:
		items := make([]string, len(typed))
		for i, item := range typed {
			items[i] = pythontext.Repr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case pyDict:
		items := make([]string, len(typed))
		for i, pair := range typed {
			items[i] = pythontext.Repr(pair.key) + ": " + pyRepr(pair.value)
		}
		return "{" + strings.Join(items, ", ") + "}"
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		items := make([]string, len(keys))
		for i, key := range keys {
			items[i] = pythontext.Repr(key) + ": " + pyRepr(typed[key])
		}
		return "{" + strings.Join(items, ", ") + "}"
	default:
		return ""
	}
}

func pyNumberRepr(number json.Number) string {
	text := number.String()
	if !strings.ContainsAny(text, ".eE") {
		if integer, ok := new(big.Int).SetString(text, 10); ok {
			return integer.String()
		}
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return text
	}
	return pyFloatRepr(value)
}

func pyFloatRepr(value float64) string {
	switch {
	case math.IsInf(value, 1):
		return "inf"
	case math.IsInf(value, -1):
		return "-inf"
	case math.IsNaN(value):
		return "nan"
	}
	exponent := strconv.FormatFloat(value, 'e', -1, 64)
	mantissa, power, _ := strings.Cut(exponent, "e")
	decimal, _ := strconv.Atoi(power)
	if decimal < -4 || decimal >= 16 {
		return mantissa + "e" + power
	}
	text := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(text, ".") {
		text += ".0"
	}
	return text
}

func pyStr(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return pyRepr(value)
}

var errPyFormat = errors.New("unsupported Python format string")

var errPyFormatIndex = errors.New("Python format argument index out of range")

func pyFormat(template string, args []any) (string, error) {
	var out strings.Builder
	automatic, manual := 0, false
	for i := 0; i < len(template); {
		character := template[i]
		switch {
		case character == '{' && strings.HasPrefix(template[i:], "{{"):
			out.WriteByte('{')
			i += 2
		case character == '}' && strings.HasPrefix(template[i:], "}}"):
			out.WriteByte('}')
			i += 2
		case character == '}':
			return "", errPyFormat
		case character == '{':
			end := strings.IndexByte(template[i:], '}')
			if end < 0 {
				return "", errPyFormat
			}
			field := template[i+1 : i+end]
			i += end + 1
			field, spec, _ := strings.Cut(field, ":")
			name, conversion, hasConversion := strings.Cut(field, "!")
			if strings.ContainsAny(name, "[.{") || strings.Contains(spec, "{") {
				return "", errPyFormat
			}
			var index int
			if name == "" {
				if manual {
					return "", errPyFormat
				}
				index = automatic
				automatic++
			} else {
				if automatic > 0 {
					return "", errPyFormat
				}
				manual = true
				parsed, err := strconv.Atoi(name)
				if err != nil || parsed < 0 || strings.TrimLeft(name, "0123456789") != "" {
					return "", errPyFormat
				}
				index = parsed
			}
			if index >= len(args) {
				return "", errPyFormatIndex
			}
			value := args[index]
			switch {
			case !hasConversion:
			case conversion == "s":
				value = pyStr(value)
			case conversion == "r":
				value = pyRepr(value)
			default:
				return "", errPyFormat
			}
			formatted, err := pyFormatValue(value, spec)
			if err != nil {
				return "", err
			}
			out.WriteString(formatted)
		default:
			out.WriteByte(character)
			i++
		}
	}
	return out.String(), nil
}

var pyStringSpec = regexp.MustCompile(`^(?:(.)?([<>^]))?(0)?(\d+)?(?:\.(\d+))?s?$`)

func pyFormatValue(value any, spec string) (string, error) {
	text, isText := value.(string)
	if spec == "" {
		return pyStr(value), nil
	}
	match := pyStringSpec.FindStringSubmatch(spec)
	if !isText || match == nil || utf8.RuneCountInString(match[1]) > 1 {
		return "", errPyFormat
	}
	characters := []rune(text)
	if match[5] != "" {
		precision, err := strconv.Atoi(match[5])
		if err != nil {
			return "", errPyFormat
		}
		characters = characters[:min(precision, len(characters))]
	}
	width := 0
	if match[4] != "" {
		parsed, err := strconv.Atoi(match[4])
		if err != nil {
			return "", errPyFormat
		}
		width = parsed
	}
	fill := " "
	if match[1] != "" {
		fill = match[1]
	} else if match[3] != "" {
		fill = "0"
	}
	padding := max(width-len(characters), 0)
	left := 0
	switch match[2] {
	case ">":
		left = padding
	case "^":
		left = padding / 2
	}
	return strings.Repeat(fill, left) + string(characters) + strings.Repeat(fill, padding-left), nil
}

type pyLiteralParser struct {
	text string
	pos  int
}

func pyLiteralList(text string) ([]any, bool) {
	parser := pyLiteralParser{text: strings.TrimLeft(text, " \t")}
	parser.skipSpace()
	value, ok := parser.value()
	if !ok {
		return nil, false
	}
	parser.skipSpace()
	list, isList := value.([]any)
	if parser.pos != len(parser.text) || !isList {
		return nil, false
	}
	return list, true
}

func (p *pyLiteralParser) skipSpace() {
	for p.pos < len(p.text) && strings.IndexByte(" \t\n\r\f\v", p.text[p.pos]) >= 0 {
		p.pos++
	}
}

func (p *pyLiteralParser) value() (any, bool) {
	if p.pos >= len(p.text) {
		return nil, false
	}
	switch character := p.text[p.pos]; {
	case character == '[':
		return p.list()
	case character == '\'' || character == '"':
		return p.strings()
	case character == '-' || character == '+':
		p.pos++
		p.skipSpace()
		number, ok := p.number()
		if !ok || character == '+' {
			return number, ok
		}
		text := number.String()
		if strings.HasPrefix(text, "-") {
			return json.Number(text[1:]), true
		}
		return json.Number("-" + text), true
	case character >= '0' && character <= '9' || character == '.':
		return p.number()
	}
	for word, value := range map[string]any{"True": true, "False": false, "None": nil} {
		if strings.HasPrefix(p.text[p.pos:], word) && !p.identifierAt(p.pos+len(word)) {
			p.pos += len(word)
			return value, true
		}
	}
	return nil, false
}

func (p *pyLiteralParser) identifierAt(position int) bool {
	if position >= len(p.text) {
		return false
	}
	character := p.text[position]
	return character == '_' || character >= '0' && character <= '9' ||
		character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= 0x80
}

func (p *pyLiteralParser) list() (any, bool) {
	p.pos++
	items := []any{}
	for {
		p.skipSpace()
		if p.pos < len(p.text) && p.text[p.pos] == ']' {
			p.pos++
			return items, true
		}
		item, ok := p.value()
		if !ok {
			return nil, false
		}
		items = append(items, item)
		p.skipSpace()
		if p.pos >= len(p.text) {
			return nil, false
		}
		switch p.text[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return items, true
		default:
			return nil, false
		}
	}
}

func (p *pyLiteralParser) strings() (any, bool) {
	var out strings.Builder
	for {
		part, ok := p.string()
		if !ok {
			return nil, false
		}
		out.WriteString(part)
		saved := p.pos
		p.skipSpace()
		if p.pos >= len(p.text) || (p.text[p.pos] != '\'' && p.text[p.pos] != '"') {
			p.pos = saved
			return out.String(), true
		}
	}
}

func (p *pyLiteralParser) string() (string, bool) {
	quote := p.text[p.pos]
	p.pos++
	var out strings.Builder
	for p.pos < len(p.text) {
		character := p.text[p.pos]
		switch {
		case character == quote:
			p.pos++
			return out.String(), true
		case character == '\n':
			return "", false
		case character == '\\':
			if !p.escape(&out) {
				return "", false
			}
		default:
			r, size := utf8.DecodeRuneInString(p.text[p.pos:])
			out.WriteRune(r)
			p.pos += size
		}
	}
	return "", false
}

func (p *pyLiteralParser) escape(out *strings.Builder) bool {
	p.pos++
	if p.pos >= len(p.text) {
		return false
	}
	character := p.text[p.pos]
	p.pos++
	simple := map[byte]string{'\n': "", '\\': `\`, '\'': `'`, '"': `"`, 'a': "\a", 'b': "\b",
		'f': "\f", 'n': "\n", 'r': "\r", 't': "\t", 'v': "\v"}
	if replacement, ok := simple[character]; ok {
		out.WriteString(replacement)
		return true
	}
	digits := map[byte]int{'x': 2, 'u': 4, 'U': 8}[character]
	if digits > 0 {
		if p.pos+digits > len(p.text) {
			return false
		}
		code, err := strconv.ParseUint(p.text[p.pos:p.pos+digits], 16, 32)
		if err != nil || code > utf8.MaxRune {
			return false
		}
		p.pos += digits
		out.WriteRune(rune(code))
		return true
	}
	if character >= '0' && character <= '7' {
		end := p.pos - 1
		for end < len(p.text) && end < p.pos+2 && p.text[end] >= '0' && p.text[end] <= '7' {
			end++
		}
		code, _ := strconv.ParseUint(p.text[p.pos-1:end], 8, 32)
		p.pos = end
		out.WriteRune(rune(code))
		return true
	}
	out.WriteByte('\\')
	out.WriteByte(character)
	return true
}

func (p *pyLiteralParser) number() (json.Number, bool) {
	start := p.pos
	for p.pos < len(p.text) && strings.IndexByte("0123456789.eE", p.text[p.pos]) >= 0 {
		if (p.text[p.pos] == 'e' || p.text[p.pos] == 'E') && p.pos+1 < len(p.text) &&
			(p.text[p.pos+1] == '-' || p.text[p.pos+1] == '+') {
			p.pos++
		}
		p.pos++
	}
	text := p.text[start:p.pos]
	if p.identifierAt(p.pos) {
		return "", false
	}
	if !strings.ContainsAny(text, ".eE") {
		if len(text) > 1 && text[0] == '0' && strings.Trim(text, "0") != "" {
			return "", false
		}
		integer, ok := new(big.Int).SetString(text, 10)
		if !ok {
			return "", false
		}
		return json.Number(integer.String()), true
	}
	if _, err := strconv.ParseFloat(text, 64); err != nil && !errors.Is(err, strconv.ErrRange) {
		return "", false
	}
	return json.Number(text), true
}

func decodePythonJSON(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	value, err := decodePythonJSONValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, ErrUnexpected
	}
	return value, nil
}

func decodePythonJSONValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, ErrUnexpected
	}
	switch token {
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			item, err := decodePythonJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		_, err := decoder.Token()
		return items, err
	case json.Delim('{'):
		object := pyDict{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, ErrUnexpected
			}
			key, _ := keyToken.(string)
			value, err := decodePythonJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			if index := slices.IndexFunc(object, func(pair pyPair) bool { return pair.key == key }); index >= 0 {
				object[index].value = value
			} else {
				object = append(object, pyPair{key: key, value: value})
			}
		}
		_, err := decoder.Token()
		return object, err
	}
	return token, nil
}

func plainPythonValue(value any) any {
	switch typed := value.(type) {
	case pyDict:
		object := make(map[string]any, len(typed))
		for _, pair := range typed {
			object[pair.key] = plainPythonValue(pair.value)
		}
		return object
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = plainPythonValue(item)
		}
		return items
	}
	return value
}

func pyContains(container any, key string) (bool, error) {
	switch typed := container.(type) {
	case string:
		return strings.Contains(typed, key), nil
	case pyDict:
		_, found := typed.get(key)
		return found, nil
	case map[string]any:
		_, found := typed[key]
		return found, nil
	case []any:
		return slices.ContainsFunc(typed, func(item any) bool { return item == any(key) }), nil
	}
	return false, ErrUnexpected
}

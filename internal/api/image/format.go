package image

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"

	domain "github.com/JSYoo5B/sandstack/internal/domain/image"
)

var formatDescriptions = map[string]string{
	"container_format": "Format of the container",
	"disk_format":      "Format of the disk",
}

func imageFormats(field string) []string {
	if field == "container_format" {
		return domain.ContainerFormats()
	}
	return domain.DiskFormats()
}

func parseImageFormat(raw json.RawMessage, field string) (*string, error) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, errImageCreate
	}
	switch value := value.(type) {
	case nil:
		return nil, nil
	case string:
		if slices.Contains(imageFormats(field), value) {
			return &value, nil
		}
		return nil, formatSchemaError(field, "enum", pythonStringRepr(value)+" is not one of "+formatEnumRepr(field),
			pythonPrettyString(value))
	}
	repr := pythonJSONRepr(raw)
	return nil, formatSchemaError(field, "type", repr+" is not of type 'null', 'string'", repr)
}

func parseImageFormatUpdate(raw json.RawMessage, field string) (*string, error) {
	format, err := parseImageFormat(raw, field)
	if err == nil && format == nil {
		empty := ""
		format = &empty
	}
	return format, err
}

func formatSchemaError(field, validator, message, instance string) error {
	return errors.New("Provided object does not match schema 'image': " + message + "\n\n" +
		"Failed validating '" + validator + "' in schema['properties']['" + field + "']:\n" +
		"    " + formatSchemaRepr(field) + "\n\n" +
		"On instance['" + field + "']:\n" +
		"    " + strings.ReplaceAll(instance, "\n", "\n    "))
}

func formatEnumRepr(field string) string {
	items := []string{"None"}
	for _, format := range imageFormats(field) {
		items = append(items, pythonStringRepr(format))
	}
	return "[" + strings.Join(items, ", ") + "]"
}

func formatSchemaRepr(field string) string {
	items := []string{"None"}
	for _, format := range imageFormats(field) {
		items = append(items, pythonStringRepr(format))
	}
	return "{'type': ['null', 'string'],\n" +
		"     'description': " + pythonStringRepr(formatDescriptions[field]) + ",\n" +
		"     'enum': [" + strings.Join(items, ",\n              ") + "]}"
}

func pythonJSONRepr(raw json.RawMessage) string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var builder strings.Builder
	writePythonJSON(decoder, &builder)
	return builder.String()
}

func writePythonJSON(decoder *json.Decoder, builder *strings.Builder) {
	token, err := decoder.Token()
	if err != nil {
		return
	}
	switch token := token.(type) {
	case json.Delim:
		closing := "]"
		if token == '{' {
			closing = "}"
		}
		var keys []string
		members := map[string]string{}
		for index := 0; decoder.More(); index++ {
			key := strconv.Itoa(index)
			if token == '{' {
				var name strings.Builder
				writePythonJSON(decoder, &name)
				key = name.String()
			}
			var member strings.Builder
			writePythonJSON(decoder, &member)
			if _, seen := members[key]; !seen {
				keys = append(keys, key)
			}
			members[key] = member.String()
		}
		_, _ = decoder.Token()
		builder.WriteString(string(token))
		for i, key := range keys {
			if i > 0 {
				builder.WriteString(", ")
			}
			if token == '{' {
				builder.WriteString(key + ": ")
			}
			builder.WriteString(members[key])
		}
		builder.WriteString(closing)
	case string:
		builder.WriteString(pythonStringRepr(token))
	case json.Number:
		builder.WriteString(pythonNumberRepr(token))
	case bool:
		builder.WriteString(map[bool]string{true: "True", false: "False"}[token])
	case nil:
		builder.WriteString("None")
	}
}

func pythonNumberRepr(number json.Number) string {
	text := number.String()
	if !strings.ContainsAny(text, ".eE") {
		if strings.TrimLeft(strings.TrimPrefix(text, "-"), "0") == "" {
			return "0"
		}
		return text
	}
	value, _ := strconv.ParseFloat(text, 64)
	switch {
	case math.IsInf(value, 1):
		return "inf"
	case math.IsInf(value, -1):
		return "-inf"
	}
	scientific := strconv.FormatFloat(value, 'e', -1, 64)
	_, exponentText, _ := strings.Cut(scientific, "e")
	exponent, _ := strconv.Atoi(exponentText)
	if exponent < -4 || exponent >= 16 {
		return scientific
	}
	decimal := strconv.FormatFloat(value, 'f', -1, 64)
	if !strings.Contains(decimal, ".") {
		decimal += ".0"
	}
	return decimal
}

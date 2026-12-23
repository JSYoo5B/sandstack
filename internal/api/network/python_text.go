package network

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func pythonText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return text
	}
	return pythonRepr(raw)
}

func pythonRepr(raw json.RawMessage) string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var builder strings.Builder
	if writePythonValue(&builder, decoder) != nil {
		return string(raw)
	}
	return builder.String()
}

func writePythonValue(builder *strings.Builder, decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch value := token.(type) {
	case json.Delim:
		closing, open := "]", "["
		if value == '{' {
			closing, open = "}", "{"
		}
		builder.WriteString(open)
		for first := true; decoder.More(); first = false {
			if !first {
				builder.WriteString(", ")
			}
			if value == '{' {
				key, err := decoder.Token()
				if err != nil {
					return err
				}
				builder.WriteString(pythontext.Quote(key.(string)))
				builder.WriteString(": ")
			}
			if err := writePythonValue(builder, decoder); err != nil {
				return err
			}
		}
		if _, err := decoder.Token(); err != nil {
			return err
		}
		builder.WriteString(closing)
	case string:
		builder.WriteString(pythontext.Quote(value))
	case json.Number:
		builder.WriteString(pythontext.NumberRepr(value))
	case bool:
		if value {
			builder.WriteString("True")
		} else {
			builder.WriteString("False")
		}
	case nil:
		builder.WriteString("None")
	}
	return nil
}

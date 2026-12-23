package volume

import (
	"bytes"
	"encoding/json"
	"strconv"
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
		var keys []string
		members := map[string]string{}
		for index := 0; decoder.More(); index++ {
			key := strconv.Itoa(index)
			if value == '{' {
				token, err := decoder.Token()
				if err != nil {
					return err
				}
				key = pythontext.Quote(token.(string))
			}
			var member strings.Builder
			if err := writePythonValue(&member, decoder); err != nil {
				return err
			}
			if _, seen := members[key]; !seen {
				keys = append(keys, key)
			}
			members[key] = member.String()
		}
		if _, err := decoder.Token(); err != nil {
			return err
		}
		builder.WriteString(open)
		for i, key := range keys {
			if i > 0 {
				builder.WriteString(", ")
			}
			if value == '{' {
				builder.WriteString(key + ": ")
			}
			builder.WriteString(members[key])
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

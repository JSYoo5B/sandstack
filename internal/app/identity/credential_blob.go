package identity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

type blobMember struct {
	key   string
	value any
}

type blobObject []blobMember

func (o blobObject) get(key string) (any, bool) {
	for _, member := range o {
		if member.key == key {
			return member.value, true
		}
	}
	return nil, false
}

func (o blobObject) without(keys ...string) blobObject {
	kept := blobObject{}
	for _, member := range o {
		if !slices.Contains(keys, member.key) {
			kept = append(kept, member)
		}
	}
	return kept
}

func decodeBlob(text string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	value, err := decodeBlobValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("extra data after the blob")
	}
	return value, nil
}

func decodeBlobValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := blobObject{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, _ := keyToken.(string)
			value, err := decodeBlobValue(decoder)
			if err != nil {
				return nil, err
			}
			replaced := false
			for i := range object {
				if object[i].key == key {
					object[i].value, replaced = value, true
				}
			}
			if !replaced {
				object = append(object, blobMember{key: key, value: value})
			}
		}
		_, err := decoder.Token()
		return object, err
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			value, err := decodeBlobValue(decoder)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		_, err := decoder.Token()
		return items, err
	}
	return token, nil
}

func encodeBlob(value any) string {
	var buffer bytes.Buffer
	writeBlobValue(&buffer, value)
	return buffer.String()
}

func writeBlobValue(buffer *bytes.Buffer, value any) {
	switch typed := value.(type) {
	case nil:
		buffer.WriteString("null")
	case bool:
		buffer.WriteString(strconv.FormatBool(typed))
	case json.Number:
		buffer.WriteString(typed.String())
	case string:
		writeBlobString(buffer, typed)
	case []any:
		buffer.WriteByte('[')
		for i, item := range typed {
			if i > 0 {
				buffer.WriteString(", ")
			}
			writeBlobValue(buffer, item)
		}
		buffer.WriteByte(']')
	case blobObject:
		buffer.WriteByte('{')
		for i, member := range typed {
			if i > 0 {
				buffer.WriteString(", ")
			}
			writeBlobString(buffer, member.key)
			buffer.WriteString(": ")
			writeBlobValue(buffer, member.value)
		}
		buffer.WriteByte('}')
	}
}

func writeBlobString(buffer *bytes.Buffer, text string) {
	buffer.WriteByte('"')
	for _, r := range text {
		switch {
		case r == '"':
			buffer.WriteString(`\"`)
		case r == '\\':
			buffer.WriteString(`\\`)
		case r == '\n':
			buffer.WriteString(`\n`)
		case r == '\r':
			buffer.WriteString(`\r`)
		case r == '\t':
			buffer.WriteString(`\t`)
		case r == '\b':
			buffer.WriteString(`\b`)
		case r == '\f':
			buffer.WriteString(`\f`)
		case r < 0x20 || (r > 0x7f && r <= 0xffff):
			fmt.Fprintf(buffer, `\u%04x`, r)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(buffer, `\u%04x\u%04x`, high, low)
		default:
			buffer.WriteRune(r)
		}
	}
	buffer.WriteByte('"')
}

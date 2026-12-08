package identity

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	oauth2MaxMultipartFieldBytes = 500_000
	oauth2MaxMultipartParts      = 1000
)

var errOAuth2FormTooLarge = errors.New("multipart form exceeds framework limits")

// Werkzeug 3.1.9 recognizes ASCII Basic schemes, strictly decodes base64 and
// UTF-8, and accepts a missing colon as an empty password. Invalid Basic data
// leaves form credentials available; valid empty credentials override them.
func oauth2BasicCredentials(header string) (string, string, bool) {
	scheme, encoded, _ := strings.Cut(header, " ")
	if len(scheme) != len("basic") {
		return "", "", false
	}
	for index, expected := range []byte("basic") {
		actual := scheme[index]
		if actual >= 'A' && actual <= 'Z' {
			actual += 'a' - 'A'
		}
		if actual != expected {
			return "", "", false
		}
	}
	encoded = strings.Trim(encoded, " \t")
	if strings.ContainsAny(encoded, "\r\n") {
		return "", "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !utf8.Valid(decoded) {
		return "", "", false
	}
	username, password, _ := strings.Cut(string(decoded), ":")
	return username, password, true
}

func readOAuth2Form(r *http.Request) (map[string]string, error) {
	empty := map[string]string{}
	mediaType, parameters, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "" {
		return empty, nil
	}
	switch mediaType {
	case "application/x-www-form-urlencoded":
		data, err := io.ReadAll(r.Body)
		if err != nil || !utf8.Valid(data) {
			return empty, nil
		}
		for _, pair := range strings.Split(string(data), "&") {
			if pair == "" {
				continue
			}
			key, value, _ := strings.Cut(pair, "=")
			key, value = decodeOAuth2FormValue(key), decodeOAuth2FormValue(value)
			if _, exists := empty[key]; !exists {
				empty[key] = value
			}
		}
		return empty, nil
	case "multipart/form-data":
		if parameters["boundary"] == "" {
			return empty, nil
		}
		return readOAuth2Multipart(multipart.NewReader(r.Body, parameters["boundary"]))
	default:
		// Query fields, JSON, and unknown content types are not request.form.
		return empty, nil
	}
}

// Python's parse_qsl preserves malformed percent escapes and requotes decoded
// bytes that are invalid UTF-8, instead of dropping the entire form value.
func decodeOAuth2FormValue(value string) string {
	decoded := make([]byte, 0, len(value))
	for index := 0; index < len(value); index++ {
		switch {
		case value[index] == '+':
			decoded = append(decoded, ' ')
		case value[index] == '%' && index+2 < len(value):
			high, low := oauth2Hex(value[index+1]), oauth2Hex(value[index+2])
			if high >= 0 && low >= 0 {
				decoded = append(decoded, byte(high<<4|low))
				index += 2
			} else {
				decoded = append(decoded, value[index])
			}
		default:
			decoded = append(decoded, value[index])
		}
	}
	var result strings.Builder
	const hex = "0123456789ABCDEF"
	for len(decoded) != 0 {
		r, size := utf8.DecodeRune(decoded)
		if r == utf8.RuneError && size == 1 {
			result.WriteByte('%')
			result.WriteByte(hex[decoded[0]>>4])
			result.WriteByte(hex[decoded[0]&15])
		} else {
			result.Write(decoded[:size])
		}
		decoded = decoded[size:]
	}
	return result.String()
}

func oauth2Hex(value byte) int {
	switch {
	case value >= '0' && value <= '9':
		return int(value - '0')
	case value >= 'A' && value <= 'F':
		return int(value-'A') + 10
	case value >= 'a' && value <= 'f':
		return int(value-'a') + 10
	default:
		return -1
	}
}

func readOAuth2Multipart(reader *multipart.Reader) (map[string]string, error) {
	form := map[string]string{}
	for count := 0; ; count++ {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return form, nil
		}
		if err != nil {
			return map[string]string{}, nil
		}
		if count >= oauth2MaxMultipartParts {
			return nil, errOAuth2FormTooLarge
		}
		_, parameters, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name, named := parameters["name"]
		if err != nil || !named {
			return map[string]string{}, nil
		}
		if _, file := parameters["filename"]; file {
			if _, err := io.Copy(io.Discard, part); err != nil {
				return map[string]string{}, nil
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part, oauth2MaxMultipartFieldBytes+1))
		if err != nil {
			return map[string]string{}, nil
		}
		if len(data) > oauth2MaxMultipartFieldBytes {
			return nil, errOAuth2FormTooLarge
		}
		if _, exists := form[name]; !exists {
			form[name] = decodeOAuth2MultipartValue(part.Header.Get("Content-Type"), data)
		}
	}
}

func decodeOAuth2MultipartValue(contentType string, data []byte) string {
	_, parameters, _ := mime.ParseMediaType(contentType)
	charset := strings.ToLower(parameters["charset"])
	var value strings.Builder
	for len(data) > 0 {
		if charset == "iso-8859-1" {
			value.WriteRune(rune(data[0]))
			data = data[1:]
			continue
		}
		if charset == "ascii" || charset == "us-ascii" {
			if data[0] > 127 {
				value.WriteRune(utf8.RuneError)
			} else {
				value.WriteByte(data[0])
			}
			data = data[1:]
			continue
		}
		r, size := utf8.DecodeRune(data)
		value.WriteRune(r)
		if r == utf8.RuneError && size == 1 {
			size = oauth2InvalidUTF8Prefix(data)
		}
		data = data[size:]
	}
	return value.String()
}

// Python replacement decoding consumes a valid, incomplete sequence prefix
// together. An invalid lead or out-of-range second byte remains a single-byte
// error, including overlong encodings and surrogate code points.
func oauth2InvalidUTF8Prefix(data []byte) int {
	expected := 0
	switch {
	case data[0] >= 0xC2 && data[0] <= 0xDF:
		expected = 2
	case data[0] >= 0xE0 && data[0] <= 0xEF:
		expected = 3
	case data[0] >= 0xF0 && data[0] <= 0xF4:
		expected = 4
	default:
		return 1
	}
	for index := 1; index < expected; index++ {
		if index >= len(data) || data[index] < 0x80 || data[index] > 0xBF {
			return index
		}
		if index == 1 && ((data[0] == 0xE0 && data[1] < 0xA0) ||
			(data[0] == 0xED && data[1] > 0x9F) ||
			(data[0] == 0xF0 && data[1] < 0x90) ||
			(data[0] == 0xF4 && data[1] > 0x8F)) {
			return 1
		}
	}
	return 1
}

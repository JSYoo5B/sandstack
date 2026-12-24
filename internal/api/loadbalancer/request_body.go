package loadbalancer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// conversionError is a value that WSME cannot turn into the attribute's basic
// type. WSME reports it for the whole request body instead of the attribute.
type conversionError struct {
	message string
}

func (e *conversionError) Error() string { return e.message }

// crash is a Python exception that Octavia does not handle.
type crash struct {
	message string
}

func (e *crash) Error() string { return e.message }

// emptyWrapper is a body without the resource it should wrap. Octavia finds out
// with an AttributeError once it reads an attribute.
type emptyWrapper struct {
	name string
}

func (e *emptyWrapper) Error() string { return e.Unwrap().Error() }

func (e *emptyWrapper) Unwrap() error {
	return inputError(e.name, nil, "Mandatory field missing.")
}

// readBody converts the wrapped value of a request body. The argument is the
// name of the controller parameter, which WSME puts in its messages.
// https://opendev.org/x/wsme/src/commit/112aa3033dc41bd53e4dac14187ecb12c318a964/wsme/rest/args.py
func readBody[T any](
	r *http.Request, argument, name string, convert func(value any, path string) (T, error),
) (T, error) {
	var none T
	data, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxBody))
	if err != nil {
		return none, err
	}
	if len(data) == 0 {
		return none, missingArgument(argument)
	}
	if err := checkMediaType(r, argument, data); err != nil {
		return none, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		return none, &clientError{message: "Request is not in valid JSON format"}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return none, &clientError{message: "Request is not in valid JSON format"}
	}
	var converted T
	keep := func(value any, _ string) (any, string, error) { return value, "", nil }
	wrapper, err := decode(document, argument, []attribute{optional(name, keep)})
	if err == nil && wrapper[name] == nil {
		return none, &emptyWrapper{name: name}
	}
	if err == nil {
		converted, err = convert(wrapper[name], argument+"."+name)
	}
	var conversion *conversionError
	if errors.As(err, &conversion) {
		return none, inputError(argument, bodyText(data), conversion.message)
	}
	return converted, err
}

func readObject(r *http.Request, argument, name string, attributes []attribute) (object, error) {
	return readBody(r, argument, name, func(value any, path string) (object, error) {
		return decode(value, path, attributes)
	})
}

// readUpdate reads the body of an update. Octavia looks the resource up before
// it reads an attribute, so an unknown one is reported before an empty wrapper.
func readUpdate(
	r *http.Request, argument, name string, attributes []attribute, find func() error,
) (object, error) {
	given, err := readObject(r, argument, name, attributes)
	var empty *emptyWrapper
	if errors.As(err, &empty) {
		if missing := find(); missing != nil {
			return nil, missing
		}
	}
	return given, err
}

func missingArgument(name string) error {
	return &clientError{message: `Missing argument: "` + name + `"`}
}

// checkMediaType refuses a body that is not declared as JSON. A form is read
// as parameters, none of which the controllers know.
func checkMediaType(r *http.Request, argument string, data []byte) error {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		media, _, _ = strings.Cut(r.Header.Get("Content-Type"), ";")
	}
	switch {
	case slices.Contains([]string{"application/json", "text/javascript", "application/javascript"}, media):
		return nil
	case media == "application/x-www-form-urlencoded", media == "" && r.Method == http.MethodPost:
		form, _ := url.ParseQuery(string(data))
		if len(form) == 0 {
			return missingArgument(argument)
		}
		names := []string{}
		for name := range form {
			names = append(names, name)
		}
		slices.Sort(names)
		return &clientError{message: `Unknown argument: "` + strings.Join(names, ", ") + `"`}
	default:
		return &clientError{message: "Unknown mimetype: " + media, status: http.StatusUnsupportedMediaType}
	}
}

// bodyText renders a valid JSON body as Python's str does and keeps the order
// of its keys.
func bodyText(data []byte) string {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var text strings.Builder
	writeValue(&text, decoder)
	return text.String()
}

func writeValue(text *strings.Builder, decoder *json.Decoder) {
	token, _ := decoder.Token()
	opening, nested := token.(json.Delim)
	if !nested {
		text.WriteString(pythontext.ValueRepr(token))
		return
	}
	text.WriteString(opening.String())
	for first := true; decoder.More(); first = false {
		if !first {
			text.WriteString(", ")
		}
		if opening == '{' {
			name, _ := decoder.Token()
			text.WriteString(pythontext.Repr(name.(string)) + ": ")
		}
		writeValue(text, decoder)
	}
	closing, _ := decoder.Token()
	text.WriteString(closing.(json.Delim).String())
}

func pythonType(value any) string {
	switch given := value.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case json.Number:
		if strings.ContainsAny(given.String(), ".eE") {
			return "float"
		}
		return "int"
	case []any:
		return "list"
	default:
		return "dict"
	}
}

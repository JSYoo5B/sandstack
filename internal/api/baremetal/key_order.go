package baremetal

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/baremetal"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// maximumReordered bounds the values that one refusal looks for.
const maximumReordered = 1000

// inRequestOrder writes the objects that a refusal quotes with their keys in
// the order of the request, as a Python dict keeps them. The application
// prints them sorted, because its maps have no order.
func (c call) inRequestOrder(err error) error {
	message := err.Error()
	if !strings.Contains(message, "{") {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(c.body))
	decoder.UseNumber()
	document, failure := orderedValue(decoder)
	if failure != nil {
		return err
	}
	pending := []any{document}
	for examined := 0; len(pending) > 0 && examined < maximumReordered; examined++ {
		value := pending[0]
		pending = pending[1:]
		sorted := app.Repr(unordered(value))
		if strings.Contains(message, sorted) {
			message = strings.ReplaceAll(message, sorted, python.Repr(value))
			continue
		}
		pending = append(pending, containers(value)...)
	}
	return withMessage(err, message)
}

var python = pythontext.Printer{Leaf: app.Repr}

func withMessage(err error, message string) error {
	var refusal *app.Error
	var raised fault
	switch {
	case errors.As(err, &raised):
		raised.detail = message
		return raised
	case errors.As(err, &refusal):
		return &app.Error{Kind: refusal.Kind, Message: message}
	}
	return err
}

func containers(value any) []any {
	var members []any
	switch value := value.(type) {
	case pythontext.Dict:
		for _, entry := range value {
			members = append(members, entry.Value)
		}
	case []any:
		members = slices.Clone(value)
	}
	return slices.DeleteFunc(members, func(member any) bool {
		switch member := member.(type) {
		case pythontext.Dict:
			return len(member) == 0
		case []any:
			return len(member) == 0
		}
		return true
	})
}

func unordered(value any) any {
	switch value := value.(type) {
	case pythontext.Dict:
		object := make(map[string]any, len(value))
		for _, entry := range value {
			object[entry.Key] = unordered(entry.Value)
		}
		return object
	case []any:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = unordered(item)
		}
		return items
	}
	return value
}

func orderedValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := pythontext.Dict{}
		positions := map[string]int{}
		for decoder.More() {
			name, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := orderedValue(decoder)
			if err != nil {
				return nil, err
			}
			key, _ := name.(string)
			position, repeated := positions[key]
			if repeated {
				object[position].Value = value
				continue
			}
			positions[key] = len(object)
			object = append(object, pythontext.Entry{Key: key, Value: value})
		}
		_, err := decoder.Token()
		return object, err
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			value, err := orderedValue(decoder)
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

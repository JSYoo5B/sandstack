package image

import (
	"encoding/json"
	"slices"
	"strings"
)

// orderedObject keeps the member order Python dictionaries print in.
type orderedObject []orderedMember

type orderedMember struct {
	name  string
	value any
}

func (o orderedObject) lookup(name string) (any, bool) {
	for _, member := range o {
		if member.name == name {
			return member.value, true
		}
	}
	return nil, false
}

func (o orderedObject) object(name string) orderedObject {
	value, _ := o.lookup(name)
	object, _ := value.(orderedObject)
	return object
}

func (o orderedObject) with(name string, value any) orderedObject {
	changed := slices.Clone(o)
	for i := range changed {
		if changed[i].name == name {
			changed[i].value = value
		}
	}
	return changed
}

func (o orderedObject) served() map[string]any {
	return unordered(o).(map[string]any)
}

func unordered(value any) any {
	switch value := value.(type) {
	case orderedObject:
		members := make(map[string]any, len(value))
		for _, member := range value {
			members[member.name] = unordered(member.value)
		}
		return members
	case []any:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = unordered(item)
		}
		return items
	}
	return value
}

// decodeImageValue decodes one valid JSON value, keeping numbers verbatim.
func decodeImageValue(raw json.RawMessage) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	return decodeOrderedValue(decoder)
}

func decodeOrderedValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			item, err := decodeOrderedValue(decoder)
			if err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		_, err = decoder.Token()
		return items, err
	case json.Delim('{'):
		object := orderedObject{}
		positions := map[string]int{}
		for decoder.More() {
			name, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := decodeOrderedValue(decoder)
			if err != nil {
				return nil, err
			}
			key, _ := name.(string)
			index, repeated := positions[key]
			if !repeated {
				positions[key] = len(object)
				object = append(object, orderedMember{name: key, value: value})
			} else {
				object[index].value = value
			}
		}
		_, err = decoder.Token()
		return object, err
	}
	return token, nil
}

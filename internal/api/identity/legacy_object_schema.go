package identity

import (
	"sort"
	"strings"
)

func plainMember(value any) map[string]any {
	body, _ := plain(value).(map[string]any)
	return body
}

func legacyValidateObject(definition pyDict, instance any) error {
	return legacyObjectAt(definition, instance, legacyLocation{})
}

func legacyObjectAt(definition pyDict, instance any, location legacyLocation) error {
	body, isObject := instance.(*object)
	for _, keyword := range definition {
		switch keyword.key {
		case "type":
			if !isObject {
				return location.failure(pyRepr(pyValue(instance))+" is not of type 'object'", keyword.key,
					definition, instance)
			}
		case "properties":
			if !isObject {
				continue
			}
			for _, property := range keyword.value.(pyDict) {
				value, present := body.get(property.key)
				if !present {
					continue
				}
				subschema := property.value.(pyDict)
				for _, check := range subschema {
					if message, failed := legacyKeyword(subschema, check, pyValue(value)); failed {
						return location.property(property.key).failure(message, check.key, subschema, value)
					}
				}
			}
		case "required":
			if !isObject {
				continue
			}
			for _, name := range keyword.value.([]any) {
				if _, present := body.get(name.(string)); !present {
					return location.failure(pythonRepr(name)+" is a required property", keyword.key,
						definition, instance)
				}
			}
		case "not":
			forbidden := keyword.value.(pyDict)
			if legacyValidateObject(forbidden, instance) == nil {
				return location.failure(pyRepr(pyValue(instance))+" should not be valid under "+pyRepr(forbidden),
					keyword.key, definition, instance)
			}
		case "minProperties":
			if !isObject {
				continue
			}
			if int64(len(body.keys)) < keyword.value.(int64) {
				return location.failure(pyRepr(pyValue(instance))+" should be non-empty", keyword.key,
					definition, instance)
			}
		case "maxProperties":
			if isObject && int64(len(body.keys)) > keyword.value.(int64) {
				return location.failure(pyRepr(pyValue(instance))+" has too many properties", keyword.key, definition, instance)
			}
		case "additionalProperties":
			if !isObject || keyword.value != false {
				continue
			}
			propertyDefinition, _ := definition.get("properties")
			properties, _ := propertyDefinition.(pyDict)
			var extras []string
			for _, key := range body.keys {
				if _, known := properties.get(key); !known {
					extras = append(extras, key)
				}
			}
			if len(extras) != 0 {
				sort.Strings(extras)
				quoted := make([]string, len(extras))
				for i, key := range extras {
					quoted[i] = pythonRepr(key)
				}
				verb := " was"
				if len(extras) > 1 {
					verb = " were"
				}
				return location.failure("Additional properties are not allowed ("+strings.Join(quoted, ", ")+verb+" unexpected)", keyword.key, definition, instance)
			}
		}
	}
	return nil
}

func pyValue(value any) any {
	switch typed := value.(type) {
	case *object:
		dict := make(pyDict, 0, len(typed.keys))
		for _, key := range typed.keys {
			dict = append(dict, pyItem{key: key, value: pyValue(typed.values[key])})
		}
		return dict
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = pyValue(item)
		}
		return items
	}
	return value
}

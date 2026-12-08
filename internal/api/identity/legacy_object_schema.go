package identity

import appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"

func plainMember(value any) map[string]any {
	body, _ := plain(value).(map[string]any)
	return body
}

func legacyValidateObject(definition pyDict, instance any) error {
	body, isObject := instance.(*object)
	for _, keyword := range definition {
		switch keyword.key {
		case "type":
			if !isObject {
				return legacyFailure(pyRepr(pyValue(instance))+" is not of type 'object'", keyword.key, "",
					definition, instance)
			}
		case "properties":
			for _, property := range keyword.value.(pyDict) {
				value, present := body.get(property.key)
				if !present {
					continue
				}
				subschema := property.value.(pyDict)
				for _, check := range subschema {
					if message, failed := legacyKeyword(subschema, check, pyValue(value)); failed {
						return legacyFailure("Invalid input for field '"+property.key+"': "+message, check.key,
							property.key, subschema, value)
					}
				}
			}
		case "required":
			for _, name := range keyword.value.([]any) {
				if _, present := body.get(name.(string)); !present {
					return legacyFailure(pythonRepr(name)+" is a required property", keyword.key, "",
						definition, instance)
				}
			}
		case "not":
			forbidden := keyword.value.(pyDict)
			if legacyValidateObject(forbidden, instance) == nil {
				return legacyFailure(pyRepr(pyValue(instance))+" should not be valid under "+pyRepr(forbidden),
					keyword.key, "", definition, instance)
			}
		case "minProperties":
			if int64(len(body.keys)) < keyword.value.(int64) {
				return legacyFailure(pyRepr(pyValue(instance))+" should be non-empty", keyword.key, "",
					definition, instance)
			}
		}
	}
	return nil
}

func legacyFailure(message, keyword, property string, subschema pyDict, instance any) error {
	schemaPath, instancePath := "schema", "instance"
	if property != "" {
		schemaPath += "['properties'][" + pythonRepr(property) + "]"
		instancePath += "[" + pythonRepr(property) + "]"
	}
	return appidentity.ValidationError{Message: message + "\n\nFailed validating " + pythonRepr(keyword) +
		" in " + schemaPath + ":\n    " + pformatIndented(subschema) + "\n\nOn " + instancePath + ":\n    " +
		pformatIndented(pyValue(instance))}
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

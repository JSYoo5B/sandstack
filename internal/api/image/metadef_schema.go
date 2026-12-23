package image

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	//go:embed schemas/metadef_namespace.json
	metadefNamespaceSchemaDocument []byte
	//go:embed schemas/metadef_resource_type.json
	metadefAssociationSchemaDocument []byte
	//go:embed schemas/metadef_object.json
	metadefObjectSchemaDocument []byte
	//go:embed schemas/metadef_tag.json
	metadefTagSchemaDocument []byte
	//go:embed schemas/metadef_tag_bulk.json
	metadefTagBatchSchemaDocument []byte

	metadefNamespaceSchema     = decodeSchema(metadefNamespaceSchemaDocument)
	metadefNamespaceListSchema = metadefListSchema("namespaces", metadefNamespaceSchema)

	metadefAssociationSchema     = decodeSchema(metadefAssociationSchemaDocument)
	metadefAssociationListSchema = metadefListSchema("resource_type_associations", metadefAssociationSchema)

	metadefPropertySchema     = metadefSinglePropertySchema()
	metadefPropertyListSchema = metadefPropertyCollectionSchema(metadefPropertySchema)

	metadefObjectSchema         = metadefContentSchema(metadefObjectSchemaDocument)
	metadefObjectListSchema     = metadefListSchema("objects", metadefObjectSchema)
	metadefObjectPropertySchema = metadefUnnamedPropertySchema()

	metadefTagSchema      = decodeSchema(metadefTagSchemaDocument)
	metadefTagListSchema  = metadefListSchema("tags", metadefTagSchema)
	metadefTagBatchSchema = decodeSchema(metadefTagBatchSchemaDocument)
)

var metadefMemberOrders = [][]string{
	{
		"namespace", "display_name", "description", "visibility", "protected", "owner", "created_at",
		"updated_at", "schema", "self", "resource_type_associations", "properties", "objects", "tags",
	},
	{
		"name", "title", "description", "operators", "type", "required", "minimum", "maximum", "maxLength",
		"minLength", "pattern", "enum", "readonly", "default", "items", "maxItems", "minItems", "uniqueItems",
		"additionalItems",
	},
	{"name", "prefix", "properties_target", "created_at", "updated_at"},
	{"name", "description", "required", "properties", "schema", "self", "created_at", "updated_at"},
}

func metadefListSchema(name string, item map[string]any) map[string]any {
	items := maps.Clone(item)
	delete(items, "definitions")
	return metadefCollection(name, map[string]any{"type": "array", "items": items}, item["definitions"])
}

func metadefCollection(name string, members map[string]any, definitions any) map[string]any {
	list := map[string]any{
		"name": name,
		"properties": map[string]any{
			name:     members,
			"first":  schemaStringProperty,
			"next":   schemaStringProperty,
			"schema": schemaStringProperty,
		},
		"links": []map[string]string{
			{"rel": "first", "href": "{first}"},
			{"rel": "next", "href": "{next}"},
			{"rel": "describedby", "href": "{schema}"},
		},
	}
	if definitions != nil {
		list["definitions"] = definitions
	}
	return list
}

func metadefContentSchema(document []byte) map[string]any {
	schema := decodeSchema(document)
	schema["definitions"] = decodeSchema(metadefNamespaceSchemaDocument)["definitions"]
	return schema
}

func metadefUnnamedPropertySchema() map[string]any {
	schema := metadefSinglePropertySchema()
	schema["required"] = []any{"type", "title"}
	return schema
}

func metadefSinglePropertySchema() map[string]any {
	namespace := decodeSchema(metadefNamespaceSchemaDocument)
	definitions := namespace["definitions"].(map[string]any)
	property := definitions["property"].(map[string]any)["additionalProperties"].(map[string]any)
	strings := maps.Clone(definitions["stringArray"].(map[string]any))
	strings["minItems"] = float64(1)
	return map[string]any{
		"name":                 "property",
		"properties":           property["properties"],
		"additionalProperties": false,
		"definitions": map[string]any{
			"positiveInteger":         definitions["positiveInteger"],
			"positiveIntegerDefault0": definitions["positiveIntegerDefault0"],
			"stringArray":             strings,
		},
		"required": []any{"type", "title", "name"},
	}
}

func metadefPropertyCollectionSchema(property map[string]any) map[string]any {
	item := maps.Clone(property)
	delete(item, "definitions")
	item["required"] = []any{"type", "title"}
	return metadefCollection("properties", map[string]any{"type": "object", "additionalProperties": item},
		property["definitions"])
}

type metadefFailure struct {
	message      string
	validator    string
	schemaPath   string
	instancePath string
	schema       map[string]any
	instance     any
	path         []any
	typed        bool
}

type metadefValidation struct {
	document map[string]any
	best     *metadefFailure
}

func validateMetadef(document map[string]any, instance any) error {
	validation := &metadefValidation{document: document}
	validation.visit(document, instance, metadefFailure{})
	failure := validation.best
	if failure == nil {
		return nil
	}
	indented := func(value any) string {
		return "    " + strings.ReplaceAll(pythonPretty(value, 0, 0, 0), "\n", "\n    ")
	}
	return errors.New("Provided object does not match schema '" + document["name"].(string) + "': " +
		failure.message + "\n\n" +
		"Failed validating '" + failure.validator + "' in schema" + failure.schemaPath + ":\n" +
		indented(failure.schema) + "\n\n" +
		"On instance" + failure.instancePath + ":\n" + indented(failure.instance))
}

func (v *metadefValidation) report(at metadefFailure, validator, message string) {
	at.validator, at.message = validator, message
	if v.best == nil || metadefPrefers(at, *v.best) {
		v.best = &at
	}
}

// metadefPrefers orders refusals the way jsonschema's best_match does: the
// shallowest instance, then the path that sorts last, then a type mismatch.
func metadefPrefers(next, best metadefFailure) bool {
	if len(next.path) != len(best.path) {
		return len(next.path) < len(best.path)
	}
	order := slices.CompareFunc(next.path, best.path, func(a, b any) int {
		if name, ok := a.(string); ok {
			other, _ := b.(string)
			return strings.Compare(name, other)
		}
		index, _ := a.(int)
		other, _ := b.(int)
		return cmp.Compare(index, other)
	})
	if order != 0 {
		return order > 0
	}
	return !next.typed && best.typed
}

func (v *metadefValidation) visit(schema map[string]any, instance any, at metadefFailure) {
	if reference, ok := schema["$ref"].(string); ok {
		definitions := v.document["definitions"].(map[string]any)
		v.visit(definitions[reference[strings.LastIndex(reference, "/")+1:]].(map[string]any), instance, at)
		return
	}
	at.schema, at.instance = schema, instance
	kind, hasType := schema["type"].(string)
	at.typed = hasType && metadefHasType(instance, kind)
	if hasType && !at.typed {
		v.report(at, "type", pythonValueRepr(instance)+" is not of type '"+kind+"'")
	}
	v.constraints(schema, instance, at)
	below := func(child map[string]any, value any, schemaSuffix string, step any) {
		next := at
		next.schemaPath += schemaSuffix
		switch step := step.(type) {
		case string:
			next.instancePath += "['" + step + "']"
		case int:
			next.instancePath += "[" + strconv.Itoa(step) + "]"
		}
		if step != nil {
			next.path = append(slices.Clip(at.path), step)
		}
		v.visit(child, value, next)
	}
	if items, ok := schema["items"].(map[string]any); ok {
		list, _ := instance.([]any)
		for i, item := range list {
			below(items, item, "['items']", i)
		}
	}
	object, isObject := instance.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	if isObject {
		for _, name := range metadefOrder(properties) {
			child, declared := properties[name].(map[string]any)
			if value, present := object[name]; present && declared {
				below(child, value, "['properties']['"+name+"']", name)
			}
		}
		var unknown []string
		for _, name := range slices.Sorted(maps.Keys(object)) {
			if _, known := properties[name]; known {
				continue
			}
			if child, ok := schema["additionalProperties"].(map[string]any); ok {
				below(child, object[name], "['additionalProperties']", name)
				continue
			}
			unknown = append(unknown, pythonStringRepr(name))
		}
		if schema["additionalProperties"] == false && len(unknown) != 0 {
			verb := "was"
			if len(unknown) > 1 {
				verb = "were"
			}
			v.report(at, "additionalProperties", "Additional properties are not allowed ("+
				strings.Join(unknown, ", ")+" "+verb+" unexpected)")
		}
		required, _ := schema["required"].([]any)
		for _, name := range required {
			if _, present := object[name.(string)]; !present {
				v.report(at, "required", pythonValueRepr(name)+" is a required property")
			}
		}
	}
	if all, ok := schema["allOf"].([]any); ok {
		for i, child := range all {
			below(child.(map[string]any), instance, "['allOf']["+strconv.Itoa(i)+"]", nil)
		}
	}
}

func (v *metadefValidation) constraints(schema map[string]any, instance any, at metadefFailure) {
	repr := pythonValueRepr(instance)
	if choices, ok := schema["enum"].([]any); ok && !slices.ContainsFunc(choices, func(choice any) bool {
		return choice == instance
	}) {
		v.report(at, "enum", repr+" is not one of "+pythonValueRepr(choices))
	}
	switch value := instance.(type) {
	case string:
		if limit, ok := schema["maxLength"].(float64); ok && utf8.RuneCountInString(value) > int(limit) {
			v.report(at, "maxLength", repr+" is too long")
		}
	case json.Number:
		number, err := value.Float64()
		if minimum, ok := schema["minimum"].(float64); ok && err == nil && number < minimum {
			v.report(at, "minimum", repr+" is less than the minimum of "+pythonValueRepr(minimum))
		}
	case []any:
		if minimum, ok := schema["minItems"].(float64); ok && len(value) < int(minimum) {
			v.report(at, "minItems", repr+" should be non-empty")
		}
		seen := map[string]bool{}
		for _, item := range value {
			seen[pythonValueRepr(item)] = true
		}
		if schema["uniqueItems"] == true && len(seen) != len(value) {
			v.report(at, "uniqueItems", repr+" has non-unique elements")
		}
	}
}

func metadefOrder(properties map[string]any) []string {
	for _, order := range metadefMemberOrders {
		covered := 0
		for _, name := range order {
			if _, ok := properties[name]; ok {
				covered++
			}
		}
		if covered == len(properties) {
			return order
		}
	}
	return slices.Sorted(maps.Keys(properties))
}

func metadefHasType(value any, kind string) bool {
	switch value := value.(type) {
	case string:
		return kind == "string"
	case bool:
		return kind == "boolean"
	case []any:
		return kind == "array"
	case map[string]any, orderedObject:
		return kind == "object"
	case json.Number:
		number, err := value.Float64()
		return kind == "number" || kind == "integer" && err == nil && number == float64(int64(number))
	}
	return false
}

func pythonValueRepr(value any) string {
	switch value := value.(type) {
	case nil:
		return "None"
	case bool:
		if value {
			return "True"
		}
		return "False"
	case string:
		return pythonStringRepr(value)
	case json.Number:
		return pythonNumberRepr(value)
	case float64:
		encoded, _ := json.Marshal(value)
		return string(encoded)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			items[i] = pythonValueRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case orderedObject:
		members := make([]string, len(value))
		for i, member := range value {
			members[i] = pythonStringRepr(member.name) + ": " + pythonValueRepr(member.value)
		}
		return "{" + strings.Join(members, ", ") + "}"
	case map[string]any:
		members := make([]string, 0, len(value))
		for _, key := range slices.Sorted(maps.Keys(value)) {
			members = append(members, pythonStringRepr(key)+": "+pythonValueRepr(value[key]))
		}
		return "{" + strings.Join(members, ", ") + "}"
	}
	return ""
}

func pythonPretty(value any, indent, allowance, level int) string {
	whole := pythonValueRepr(value)
	if utf8.RuneCountInString(whole) <= pythonPrettyWidth-indent-allowance {
		return whole
	}
	switch value := value.(type) {
	case string:
		return pythonPrettyStringAt(value, indent, allowance, level == 0)
	case []any:
		items := make([]string, len(value))
		for i, item := range value {
			itemAllowance := 1
			if i == len(value)-1 {
				itemAllowance = allowance + 1
			}
			items[i] = pythonPretty(item, indent+1, itemAllowance, level+1)
		}
		return "[" + strings.Join(items, ",\n"+strings.Repeat(" ", indent+1)) + "]"
	case orderedObject:
		members := make([]string, len(value))
		for i, member := range value {
			name := pythonStringRepr(member.name)
			itemAllowance := 1
			if i == len(value)-1 {
				itemAllowance = allowance + 1
			}
			column := indent + 1 + utf8.RuneCountInString(name) + 2
			members[i] = name + ": " + pythonPretty(member.value, column, itemAllowance, level+1)
		}
		return "{" + strings.Join(members, ",\n"+strings.Repeat(" ", indent+1)) + "}"
	case map[string]any:
		keys := slices.Sorted(maps.Keys(value))
		members := make([]string, len(keys))
		for i, key := range keys {
			name := pythonStringRepr(key)
			itemAllowance := 1
			if i == len(keys)-1 {
				itemAllowance = allowance + 1
			}
			column := indent + 1 + utf8.RuneCountInString(name) + 2
			members[i] = name + ": " + pythonPretty(value[key], column, itemAllowance, level+1)
		}
		return "{" + strings.Join(members, ",\n"+strings.Repeat(" ", indent+1)) + "}"
	}
	return whole
}

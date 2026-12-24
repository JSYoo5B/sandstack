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

	metadefNamespaceSchema     = metadefDocument(metadefNamespaceSchemaDocument)
	metadefNamespaceListSchema = metadefListSchema("namespaces", metadefNamespaceSchema)

	metadefAssociationSchema     = metadefDocument(metadefAssociationSchemaDocument)
	metadefAssociationListSchema = metadefListSchema("resource_type_associations", metadefAssociationSchema)

	metadefPropertySchema     = metadefSinglePropertySchema()
	metadefPropertyListSchema = metadefPropertyCollectionSchema(metadefPropertySchema)

	metadefObjectSchema         = metadefContentSchema(metadefObjectSchemaDocument)
	metadefObjectListSchema     = metadefListSchema("objects", metadefObjectSchema)
	metadefObjectPropertySchema = metadefUnnamedPropertySchema()

	metadefTagSchema      = metadefDocument(metadefTagSchemaDocument)
	metadefTagListSchema  = metadefListSchema("tags", metadefTagSchema)
	metadefTagBatchSchema = metadefDocument(metadefTagBatchSchemaDocument)
)

func metadefListSchema(name string, item orderedObject) map[string]any {
	items := item.served()
	definitions := items["definitions"]
	delete(items, "definitions")
	return metadefCollection(name, map[string]any{"type": "array", "items": items}, definitions)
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

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/schema.py#L84-L95
func metadefDocument(document []byte) orderedObject {
	value, err := decodeImageValue(document)
	if err != nil {
		panic(err)
	}
	return value.(orderedObject)
}

func metadefContentSchema(document []byte) orderedObject {
	schema := metadefDocument(document)
	definitions, _ := metadefDocument(metadefNamespaceSchemaDocument).lookup("definitions")
	required := slices.IndexFunc(schema, func(member orderedMember) bool { return member.name == "required" })
	return slices.Insert(schema, required, orderedMember{name: "definitions", value: definitions})
}

func metadefUnnamedPropertySchema() orderedObject {
	return metadefSinglePropertySchema().with("required", []any{"type", "title"})
}

// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/metadef_properties.py#L348-L373
func metadefSinglePropertySchema() orderedObject {
	namespace := metadefDocument(metadefNamespaceSchemaDocument)
	definitions := namespace.object("definitions")
	property := definitions.object("property").object("additionalProperties")
	strings := definitions.object("stringArray")
	unique := slices.IndexFunc(strings, func(member orderedMember) bool { return member.name == "uniqueItems" })
	strings = slices.Insert(slices.Clone(strings), unique, orderedMember{name: "minItems", value: json.Number("1")})
	return orderedObject{
		{name: "name", value: "property"},
		{name: "properties", value: property.object("properties")},
		{name: "additionalProperties", value: false},
		{name: "definitions", value: orderedObject{
			{name: "positiveInteger", value: definitions.object("positiveInteger")},
			{name: "positiveIntegerDefault0", value: definitions.object("positiveIntegerDefault0")},
			{name: "stringArray", value: strings},
		}},
		{name: "required", value: []any{"type", "title", "name"}},
	}
}

func metadefPropertyCollectionSchema(property orderedObject) map[string]any {
	item := property.with("required", []any{"type", "title"}).served()
	definitions := item["definitions"]
	delete(item, "definitions")
	return metadefCollection("properties", map[string]any{"type": "object", "additionalProperties": item},
		definitions)
}

type metadefFailure struct {
	message      string
	validator    string
	schemaPath   string
	instancePath string
	schema       orderedObject
	instance     any
	path         []any
	typed        bool
}

type metadefValidation struct {
	definitions orderedObject
	best        *metadefFailure
}

func validateMetadefBody(schema orderedObject, data []byte) error {
	instance, err := decodeImageValue(data)
	if err != nil {
		return err
	}
	return validateMetadef(schema, instance)
}

func validateMetadef(document orderedObject, instance any) error {
	validation := &metadefValidation{}
	if definitions, ok := document.lookup("definitions"); ok {
		validation.definitions = definitions.(orderedObject)
	}
	validation.visit(document, instance, metadefFailure{})
	failure := validation.best
	if failure == nil {
		return nil
	}
	indented := func(value any) string {
		return "    " + strings.ReplaceAll(pythonPretty(value, 0, 0, 0), "\n", "\n    ")
	}
	name, _ := document.lookup("name")
	return errors.New("Provided object does not match schema '" + name.(string) + "': " +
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

func (v *metadefValidation) visit(schema orderedObject, instance any, at metadefFailure) {
	if reference, ok := schema.lookup("$ref"); ok {
		path := reference.(string)
		v.visit(v.definitions.object(path[strings.LastIndex(path, "/")+1:]), instance, at)
		return
	}
	at.schema, at.instance = schema, instance
	declaredType, _ := schema.lookup("type")
	kind, hasType := declaredType.(string)
	at.typed = hasType && metadefHasType(instance, kind)
	below := func(child any, value any, schemaSuffix string, step any) {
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
		v.visit(child.(orderedObject), value, next)
	}
	object, isObject := instance.(orderedObject)
	for _, keyword := range schema {
		switch keyword.name {
		case "type":
			if !at.typed {
				v.report(at, "type", pythonValueRepr(instance)+" is not of type '"+kind+"'")
			}
		case "items":
			list, _ := instance.([]any)
			for i, item := range list {
				below(keyword.value, item, "['items']", i)
			}
		case "properties":
			for _, declared := range keyword.value.(orderedObject) {
				if value, present := object.lookup(declared.name); present {
					below(declared.value, value, "['properties']['"+declared.name+"']", declared.name)
				}
			}
		case "additionalProperties":
			properties := schema.object("properties")
			var unknown []string
			for _, member := range object {
				if _, known := properties.lookup(member.name); known {
					continue
				}
				if child, ok := keyword.value.(orderedObject); ok {
					below(child, member.value, "['additionalProperties']", member.name)
					continue
				}
				unknown = append(unknown, pythonStringRepr(member.name))
			}
			if keyword.value == false && len(unknown) != 0 {
				slices.Sort(unknown)
				verb := "was"
				if len(unknown) > 1 {
					verb = "were"
				}
				v.report(at, "additionalProperties", "Additional properties are not allowed ("+
					strings.Join(unknown, ", ")+" "+verb+" unexpected)")
			}
		case "required":
			for _, name := range keyword.value.([]any) {
				if _, present := object.lookup(name.(string)); isObject && !present {
					v.report(at, "required", pythonValueRepr(name)+" is a required property")
				}
			}
		case "allOf":
			for i, child := range keyword.value.([]any) {
				below(child, instance, "['allOf']["+strconv.Itoa(i)+"]", nil)
			}
		default:
			v.constraint(keyword, instance, at)
		}
	}
}

func (v *metadefValidation) constraint(keyword orderedMember, instance any, at metadefFailure) {
	repr := pythonValueRepr(instance)
	limit, _ := keyword.value.(json.Number)
	bound, _ := limit.Float64()
	switch value := instance.(type) {
	case string:
		if keyword.name == "maxLength" && utf8.RuneCountInString(value) > int(bound) {
			v.report(at, "maxLength", repr+" is too long")
		}
	case json.Number:
		number, err := value.Float64()
		if keyword.name == "minimum" && err == nil && number < bound {
			v.report(at, "minimum", repr+" is less than the minimum of "+pythonValueRepr(limit))
		}
	case []any:
		if keyword.name == "minItems" && len(value) < int(bound) {
			v.report(at, "minItems", repr+" should be non-empty")
		}
		seen := map[string]bool{}
		for _, item := range value {
			seen[pythonValueRepr(unordered(item))] = true
		}
		if keyword.name == "uniqueItems" && keyword.value == true && len(seen) != len(value) {
			v.report(at, "uniqueItems", repr+" has non-unique elements")
		}
	}
	choices, ok := keyword.value.([]any)
	if keyword.name == "enum" && ok && !slices.ContainsFunc(choices, func(choice any) bool {
		return choice == instance
	}) {
		v.report(at, "enum", repr+" is not one of "+pythonValueRepr(choices))
	}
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

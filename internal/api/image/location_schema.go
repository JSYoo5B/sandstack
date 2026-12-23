package image

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type imageSchemaViolation struct {
	message, validator, path, instancePath string
	schema                                 orderedObject
	instance                               any
	depth                                  int
	typed                                  bool
}

// validateImageLocations applies the image schema to a list of locations and
// reports the failure jsonschema ranks first.
// https://github.com/openstack/glance/blob/a5e540f5fce9cd58c385941c0c2c67122b146947/glance/api/v2/images.py#L1691-L1712
func validateImageLocations(value any) error {
	declared, _ := imageSchemaProperty("locations")
	var best *imageSchemaViolation
	visitImageSchema(declared, value, imageSchemaViolation{
		path: "['properties']['locations']", instancePath: "['locations']", depth: 1,
	}, func(found imageSchemaViolation) {
		if best == nil || found.depth < best.depth || found.depth == best.depth && !found.typed && best.typed {
			best = &found
		}
	})
	if best == nil {
		return nil
	}
	return imageSchemaError(best.message, best.validator, best.path, best.instancePath, best.schema, best.instance)
}

func visitImageSchema(schema orderedObject, instance any, at imageSchemaViolation, report func(imageSchemaViolation)) {
	at.schema, at.instance = schema, instance
	kind, _ := schema.lookup("type")
	name, hasType := kind.(string)
	at.typed = hasType && metadefHasType(instance, name)
	refuse := func(validator, message string) {
		found := at
		found.validator, found.message = validator, message
		report(found)
	}
	below := func(child any, value any, schemaSuffix, instanceSuffix string) {
		next := at
		next.path += schemaSuffix
		next.instancePath += instanceSuffix
		next.depth++
		visitImageSchema(child.(orderedObject), value, next, report)
	}
	object, isObject := instance.(orderedObject)
	text, isText := instance.(string)
	for _, keyword := range schema {
		switch keyword.name {
		case "type":
			if !at.typed {
				refuse("type", pythonValueRepr(instance)+" is not of type "+pythonStringRepr(name))
			}
		case "maxLength", "minLength":
			limit, _ := strconv.Atoi(pythonValueRepr(keyword.value))
			switch {
			case !isText:
			case keyword.name == "maxLength" && utf8.RuneCountInString(text) > limit:
				refuse(keyword.name, pythonStringRepr(text)+" is too long")
			case keyword.name == "minLength" && utf8.RuneCountInString(text) < limit:
				refuse(keyword.name, pythonStringRepr(text)+" is too short")
			}
		case "items":
			list, _ := instance.([]any)
			for i, item := range list {
				below(keyword.value, item, "['items']", "["+strconv.Itoa(i)+"]")
			}
		case "properties":
			for _, declared := range keyword.value.(orderedObject) {
				if value, present := object.lookup(declared.name); present {
					below(declared.value, value, "['properties']['"+declared.name+"']", "['"+declared.name+"']")
				}
			}
		case "required":
			for _, required := range keyword.value.([]any) {
				if _, present := object.lookup(required.(string)); isObject && !present {
					refuse("required", pythonValueRepr(required)+" is a required property")
				}
			}
		case "additionalProperties":
			declared, _ := schema.lookup("properties")
			properties, _ := declared.(orderedObject)
			var unknown []string
			for _, member := range object {
				if _, known := properties.lookup(member.name); !known {
					unknown = append(unknown, pythonStringRepr(member.name))
				}
			}
			if keyword.value != false || len(unknown) == 0 {
				continue
			}
			verb := " was unexpected)"
			if len(unknown) > 1 {
				slices.Sort(unknown)
				verb = " were unexpected)"
			}
			refuse("additionalProperties",
				"Additional properties are not allowed ("+strings.Join(unknown, ", ")+verb)
		}
	}
}

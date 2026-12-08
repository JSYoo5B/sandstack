package identity

import (
	"slices"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

// These finite schemas compose the local references in Keystone's mapping
// schemas. They validate stored mapping data, not arbitrary submitted schemas.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/utils.py#L44-L225
func mappingSchema(version string) schema {
	text := schema{types: []string{"string"}}
	closed := false
	objectSchema := func(properties []property, required ...string) schema {
		return schema{types: []string{"object"}, properties: properties,
			required: required, additionalProperties: &closed}
	}
	array := func(item schema) schema { return schema{types: []string{"array"}, items: &item} }
	domain := objectSchema([]property{{"id", text}, {"name", text}})
	roles := array(objectSchema([]property{{"name", text}}, "name"))
	projectProperties := []property{{"name", text}, {"roles", roles}}
	if version == "2.0" || version == "3.0" {
		projectProperties = append(projectProperties, property{"domain", domain})
	}
	projects := array(objectSchema(projectProperties, "name", "roles"))
	user := objectSchema([]property{
		{"id", text}, {"name", text}, {"email", text}, {"domain", domain},
		{"type", schema{types: []string{"string"}, enum: []any{"ephemeral", "local"}}},
	})
	groupByID := objectSchema([]property{{"id", text}}, "id")
	groupByID.definition = pyDict{{"$ref", "#/definitions/group_by_id"}}
	groupByName := objectSchema([]property{{"name", text}, {"domain", domain}}, "name", "domain")
	groupByName.definition = pyDict{{"$ref", "#/definitions/group_by_name"}}
	group := schema{types: []string{"object"}, oneOf: []schema{groupByID, groupByName}}
	localProperties := []property{
		{"user", user}, {"projects", projects}, {"group", group},
		{"groups", text}, {"group_ids", text}, {"domain", domain},
	}
	if version == "3.0" {
		localProperties = append(localProperties, property{"projects_json", text})
	}
	local := array(objectSchema(localProperties))
	empty := objectSchema([]property{{"type", text}}, "type")
	empty.definition = pyDict{{"$ref", "#/definitions/empty"}}
	remoteBranches := []schema{empty}
	for _, condition := range []string{"any_one_of", "not_any_of", "blacklist", "whitelist"} {
		branch := objectSchema([]property{
			{"type", text}, {condition, schema{types: []string{"array"}}},
			{"regex", schema{types: []string{"boolean"}}},
		}, "type", condition)
		branch.definition = pyDict{{"$ref", "#/definitions/" + condition}}
		remoteBranches = append(remoteBranches, branch)
	}
	remote := array(schema{types: []string{"object"}, oneOf: remoteBranches})
	remote.minItems = 1
	rules := array(objectSchema([]property{{"local", local}, {"remote", remote}}, "local", "remote"))
	rules.minItems = 1
	// Unlike the rule and local objects, the root intentionally permits extras.
	return schema{types: []string{"object"}, required: []string{"rules"}, properties: []property{
		{"rules", rules}, {"schema_version", text},
	}}
}

func validateMappingSchema(version string, normalized *object) error {
	var failures []schemaError
	mappingSchema(version).check(normalized, nil, &failures)
	if len(failures) == 0 {
		return nil
	}
	messages := make([]string, len(failures))
	for i, failure := range failures {
		messages[i] = failure.message
	}
	// Native sorts str(ValidationError). The message is its first component;
	// errors with identical messages produce identical output here regardless
	// of their subsequent path ordering.
	slices.Sort(messages)
	return appidentity.ValidationError{Message: strings.Join(messages, "\n") + "\n"}
}

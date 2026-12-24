package identity

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249,
// keystone/application_credential/schema.py: the create request schema.
var (
	credentialNameSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}
	stringOrNullSchema   = schema{types: []string{"string", "null"}}

	applicationCredentialAccessRuleSchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "id", schema: idStringSchema},
			{name: "path", schema: schema{types: []string{"string"}, maxLength: 225, pattern: `^/\.*`}},
			{name: "service", schema: idStringSchema},
			{name: "method", schema: schema{
				types: []string{"string"}, enum: []any{"DELETE", "GET", "HEAD", "PATCH", "POST", "PUT"},
			}},
		},
	}
	applicationCredentialRoleSchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "id", schema: idStringSchema},
			{name: "name", schema: credentialNameSchema},
		},
		minProperties: 1, maxProperties: 1, additionalProperties: &closed,
	}
	applicationCredentialCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "application_credential", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "id", schema: schema{types: []string{"string"}}},
				{name: "secret", schema: stringOrNullSchema},
				{name: "name", schema: credentialNameSchema},
				{name: "description", schema: stringOrNullSchema},
				{name: "expires_at", schema: stringOrNullSchema},
				{name: "project_id", schema: schema{types: []string{"string"}}},
				{name: "access_rules", schema: schema{
					types: []string{"array"}, items: &applicationCredentialAccessRuleSchema,
				}},
				{name: "unrestricted", schema: schema{types: []string{"boolean", "null"}}},
				{name: "system", schema: stringOrNullSchema},
				{name: "roles", schema: schema{types: []string{"array"}, items: &applicationCredentialRoleSchema}},
			},
			required: []string{"name"}, additionalProperties: &closed, additionalFirst: true,
		}}},
		required: []string{"application_credential"}, additionalProperties: &closed,
	}
)

package identity

var (
	closed = false

	booleanSchema = schema{
		types: []string{"boolean", "string", "null"},
		enum: []any{
			true, "True", "TRUE", "true", false, "False", "FALSE", "false", "", "1", "0",
			"y", "Y", "n", "N", "on", "ON", "off", "OFF", "yes", "no",
		},
	}
	idStringSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 64, pattern: `^[a-zA-Z0-9-]+$`}

	projectOptionsSchema = schema{
		types:                []string{"object"},
		properties:           []property{{name: "immutable", schema: schema{types: []string{"boolean", "null"}}}},
		additionalProperties: &closed,
	}

	projectCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "project", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "description", schema: schema{types: []string{"string", "null"}}},
				{name: "domain_id", schema: nullable(idStringSchema)},
				{name: "enabled", schema: booleanSchema},
				{name: "is_domain", schema: booleanSchema},
				{name: "parent_id", schema: nullable(idStringSchema)},
				{name: "name", schema: schema{
					types: []string{"string"}, minLength: 1, maxLength: 64, pattern: `[\S]+`,
				}},
				{name: "tags", schema: schema{
					types: []string{"array"},
					items: &schema{
						types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `^[^,/]*$`,
					},
					maxItems:    80,
					uniqueItems: true,
				}},
				{name: "options", schema: projectOptionsSchema},
			},
			required: []string{"name"},
		}}},
		additionalProperties: &closed,
	}

	userOptionsSchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "ignore_change_password_upon_first_use", schema: schema{types: []string{"boolean", "null"}}},
			{name: "ignore_password_expiry", schema: schema{types: []string{"boolean", "null"}}},
			{name: "ignore_lockout_failure_attempts", schema: schema{types: []string{"boolean", "null"}}},
			{name: "lock_password", schema: schema{types: []string{"boolean", "null"}}},
			{name: "ignore_user_inactivity", schema: schema{types: []string{"boolean", "null"}}},
			{name: "multi_factor_auth_rules", schema: schema{
				types: []string{"array", "null"},
				items: &schema{
					types: []string{"array"}, items: &schema{types: []string{"string"}}, minItems: 1, uniqueItems: true,
				},
				uniqueItems: true,
			}},
			{name: "multi_factor_auth_enabled", schema: schema{types: []string{"boolean", "null"}}},
		},
		additionalProperties: &closed,
	}

	userDomainIDSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 64, pattern: `^[a-zA-Z0-9-]+$`}

	userCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "user", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "domain_id", schema: userDomainIDSchema},
				{name: "default_project_id", schema: schema{types: []string{"string", "null"}}},
				{name: "description", schema: schema{types: []string{"string", "null"}}},
				{name: "enabled", schema: booleanSchema},
				{name: "federated", schema: schema{
					types: []string{"array"},
					items: &schema{
						types: []string{"object"},
						properties: []property{
							{name: "idp_id", schema: schema{types: []string{"string"}}},
							{name: "protocols", schema: schema{
								types: []string{"array"},
								items: &schema{
									types: []string{"object"},
									properties: []property{
										{name: "protocol_id", schema: schema{types: []string{"string"}}},
										{name: "unique_id", schema: schema{types: []string{"string"}}},
									},
									required: []string{"protocol_id", "unique_id"},
								},
								minItems: 1,
							}},
						},
						required: []string{"idp_id", "protocols"},
					},
				}},
				{name: "name", schema: schema{
					types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`,
				}},
				{name: "password", schema: schema{types: []string{"string", "null"}}},
				{name: "options", schema: userOptionsSchema},
			},
			required: []string{"name"},
		}}},
		required:             []string{"user"},
		additionalProperties: &closed,
	}
)

func nullable(base schema) schema {
	base.types = append(append([]string{}, base.types...), "null")
	return base
}

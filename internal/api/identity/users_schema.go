package identity

var (
	userUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "user", schema: schema{
			types:         []string{"object"},
			properties:    userCreateSchema.properties[0].schema.properties,
			minProperties: 1,
		}}},
		required:             []string{"user"},
		additionalProperties: &closed,
	}

	userListQuerySchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "domain_id", schema: idStringSchema},
			{name: "enabled", schema: booleanSchema},
			{name: "idp_id", schema: schema{types: []string{"string"}}},
			{name: "name", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}},
			{name: "password_expires_at", schema: schema{types: []string{"string"}}},
			{name: "protocol_id", schema: schema{types: []string{"string"}}},
			{name: "unique_id", schema: schema{types: []string{"string"}}},
			{name: "marker", schema: schema{types: []string{"string"}}},
			{name: "limit", schema: schema{types: []string{"integer", "string"}}},
			{name: "sort_key", schema: schema{types: []string{"string"}}},
			{name: "sort_dir", schema: schema{types: []string{"string"}, enum: []any{"asc", "desc"}}},
		},
	}
)

package identity

var (
	domainExtraAttributes = true

	domainNameSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 64, pattern: `[\S]+`}

	domainProperties = []property{
		{name: "description", schema: schema{types: []string{"string", "null"}, maxLength: 255}},
		{name: "enabled", schema: booleanSchema},
		{name: "name", schema: domainNameSchema},
		{name: "options", schema: projectOptionsSchema},
		{name: "tags", schema: schema{
			types: []string{"array"},
			items: &schema{
				types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `^[^,/]*$`,
			},
			maxItems:    80,
			uniqueItems: true,
		}},
	}

	domainCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "domain", schema: schema{
			types: []string{"object"},
			properties: append([]property{{name: "explicit_domain_id", schema: schema{
				types: []string{"string"}, minLength: 1, maxLength: 64, pattern: `^[a-zA-Z0-9-]+$`,
			}}}, domainProperties...),
			required:             []string{"name"},
			additionalProperties: &domainExtraAttributes,
		}}},
		required:             []string{"domain"},
		additionalProperties: &closed,
	}

	domainUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "domain", schema: schema{
			types:         []string{"object"},
			properties:    domainProperties,
			minProperties: 1,
		}}},
		required:             []string{"domain"},
		additionalProperties: &closed,
	}

	domainListQuerySchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "enabled", schema: booleanSchema},
			{name: "name", schema: domainNameSchema},
			{name: "marker", schema: schema{types: []string{"string"}}},
			{name: "limit", schema: schema{types: []string{"integer", "string"}}},
		},
	}
)

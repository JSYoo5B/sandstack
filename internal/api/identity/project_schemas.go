package identity

var (
	projectNameSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 64, pattern: `[\S]+`}
	projectTagSchema  = schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `^[^,/]*$`}
	queryStringSchema = schema{types: []string{"string"}}

	projectListQuerySchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "domain_id", schema: idStringSchema},
			{name: "enabled", schema: booleanSchema},
			{name: "name", schema: projectNameSchema},
			{name: "parent_id", schema: schema{types: []string{"string"}, format: "uuid"}},
			{name: "is_domain", schema: booleanSchema},
			{name: "tags", schema: queryStringSchema},
			{name: "tags-any", schema: queryStringSchema},
			{name: "not-tags", schema: queryStringSchema},
			{name: "not-tags-any", schema: queryStringSchema},
			{name: "marker", schema: queryStringSchema},
			{name: "limit", schema: schema{types: []string{"integer", "string"}}},
		},
	}

	projectUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "project", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "description", schema: schema{types: []string{"string", "null"}}},
				{name: "enabled", schema: booleanSchema},
				{name: "name", schema: projectNameSchema},
				{name: "options", schema: projectOptionsSchema},
				{name: "tags", schema: schema{
					types: []string{"array"}, items: &projectTagSchema, maxItems: 80, uniqueItems: true,
				}},
			},
		}}},
		additionalProperties: &closed,
	}

	projectTagsUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "tags", schema: schema{
			types: []string{"array"}, items: &projectTagSchema,
		}}},
		additionalProperties: &closed,
	}

	projectTagLegacySchema = pyDict{
		{"type", "string"},
		{"minLength", int64(1)},
		{"maxLength", int64(255)},
		{"pattern", "^[^,/]*$"},
	}

	projectTagListLegacySchema = pyDict{
		{"type", "array"},
		{"items", projectTagLegacySchema},
		{"required", []any{}},
		{"maxItems", int64(maxProjectTags)},
		{"uniqueItems", true},
	}
)

const maxProjectTags = 80

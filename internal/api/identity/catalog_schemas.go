package identity

var (
	regionIDSchema      = schema{types: []string{"string", "null"}, minLength: 1, maxLength: 255}
	regionDescription   = schema{types: []string{"string", "null"}, maxLength: 255}
	strictBooleanSchema = schema{types: []string{"boolean"}}
	interfaceSchema     = schema{types: []string{"string"}, enum: []any{"admin", "internal", "public"}}

	regionCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "region", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "description", schema: regionDescription},
				{name: "id", schema: schema{types: []string{"string", "null"}, maxLength: 255}},
				{name: "parent_region_id", schema: regionIDSchema},
			},
		}}},
		required:             []string{"region"},
		additionalProperties: &closed,
	}

	regionUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "region", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "description", schema: regionDescription},
				{name: "id", schema: regionIDSchema},
				{name: "parent_region_id", schema: regionIDSchema},
			},
			minProperties: 1,
		}}},
		required:             []string{"region"},
		additionalProperties: &closed,
	}

	regionListQuerySchema = schema{
		types:                []string{"object"},
		properties:           []property{{name: "parent_region_id", schema: regionIDSchema}},
		additionalProperties: &closed,
	}

	serviceProperties = []property{
		{name: "enabled", schema: strictBooleanSchema},
		{name: "type", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255}},
		{name: "name", schema: schema{types: []string{"string"}, minLength: 1, maxLength: 255}},
	}

	serviceCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "service", schema: schema{
			types:      []string{"object"},
			properties: serviceProperties,
			required:   []string{"type"},
		}}},
	}

	serviceUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "service", schema: schema{
			types:         []string{"object"},
			properties:    serviceProperties,
			minProperties: 1,
		}}},
		required: []string{"service"},
	}

	endpointProperties = []property{
		{name: "enabled", schema: strictBooleanSchema},
		{name: "interface", schema: interfaceSchema},
		{name: "region_id", schema: schema{types: []string{"string", "null"}}},
		{name: "region", schema: schema{types: []string{"string", "null"}}},
		{name: "service_id", schema: schema{types: []string{"string"}}},
		{name: "url", schema: schema{types: []string{"string"}, maxLength: 225, pattern: `^[a-zA-Z0-9+.-]+:.+`}},
		{name: "name", schema: schema{types: []string{"string"}}},
		{name: "description", schema: schema{types: []string{"string", "null"}}},
	}

	endpointCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "endpoint", schema: schema{
			types: []string{"object"},
			properties: append([]property{{name: "id", schema: schema{types: []string{"string"}}}},
				endpointProperties...),
			required: []string{"interface", "service_id", "url"},
		}}},
		additionalProperties: &closed,
	}

	endpointUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "endpoint", schema: schema{
			types:         []string{"object"},
			properties:    endpointProperties,
			minProperties: 1,
		}}},
		required:             []string{"endpoint"},
		additionalProperties: &closed,
	}

	endpointListQuerySchema = schema{
		types: []string{"object"},
		properties: []property{
			{name: "interface", schema: interfaceSchema},
			{name: "region_id", schema: schema{types: []string{"string", "null"}}},
			{name: "service_id", schema: schema{types: []string{"string"}}},
		},
	}

	endpointGroupNameSchema = schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}

	endpointGroupProperties = []property{
		{name: "description", schema: schema{types: []string{"string", "null"}}},
		{name: "filters", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "interface", schema: interfaceSchema},
				{name: "service_id", schema: schema{types: []string{"string"}}},
				{name: "region_id", schema: schema{types: []string{"string", "null"}}},
				{name: "enabled", schema: strictBooleanSchema},
			},
		}},
		{name: "name", schema: endpointGroupNameSchema},
	}

	endpointGroupCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "endpoint_group", schema: schema{
			types:                []string{"object"},
			properties:           endpointGroupProperties,
			required:             []string{"name", "filters"},
			additionalProperties: &closed,
		}}},
		additionalProperties: &closed,
	}

	endpointGroupUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "endpoint_group", schema: schema{
			types:                []string{"object"},
			properties:           endpointGroupProperties,
			minProperties:        1,
			additionalProperties: &closed,
		}}},
		required:             []string{"endpoint_group"},
		additionalProperties: &closed,
	}

	endpointGroupListQuerySchema = schema{
		types:                []string{"object"},
		properties:           []property{{name: "name", schema: endpointGroupNameSchema}},
		additionalProperties: &closed,
	}
)

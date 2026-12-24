package identity

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/schema.py#L187-L420
var (
	limitProperties = []property{
		{name: "resource_name", schema: registeredLimitName},
		{name: "region_id", schema: regionIDSchema},
		{name: "service_id", schema: registeredLimitServiceID},
		{name: "resource_limit", schema: registeredLimitInteger},
		{name: "description", schema: schema{types: []string{"string", "null"}, maxLength: 255}},
	}
	limitCreateItem = schema{
		types: []string{"object"},
		properties: append([]property{
			{name: "project_id", schema: nullable(idStringSchema)},
			{name: "domain_id", schema: nullable(idStringSchema)},
		}, limitProperties...),
		required: []string{"service_id", "resource_name", "resource_limit"},
		oneOfRequired: [][]string{
			{"service_id", "resource_name", "resource_limit", "domain_id"},
			{"service_id", "resource_name", "resource_limit", "project_id"},
		},
		additionalProperties: &closed,
	}
	limitsCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "limits", schema: schema{
			types: []string{"array"}, items: &limitCreateItem, minItems: 1,
		}}},
		required: []string{"limits"}, additionalProperties: &closed,
	}
	limitUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "limit", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "resource_limit", schema: registeredLimitInteger},
				{name: "description", schema: schema{types: []string{"string", "null"}, maxLength: 255}},
			},
			additionalProperties: &closed,
		}}},
		required: []string{"limit"}, additionalProperties: &closed, additionalFirst: true,
	}
	limitQuerySchema = schema{types: []string{"object"}, properties: []property{
		{name: "service_id", schema: registeredLimitServiceID},
		{name: "region_id", schema: regionIDSchema},
		{name: "resource_name", schema: registeredLimitName},
		{name: "project_id", schema: idStringSchema},
		{name: "domain_id", schema: idStringSchema},
	}}
)

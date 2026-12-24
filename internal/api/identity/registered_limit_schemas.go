package identity

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/limit/schema.py#L21-L47
var (
	registeredLimitMinimum    = float64(-1)
	registeredLimitMaximum    = float64(2147483647)
	registeredLimitInteger    = schema{types: []string{"integer"}, minimum: &registeredLimitMinimum, maximum: &registeredLimitMaximum}
	registeredLimitName       = schema{types: []string{"string"}, minLength: 1, maxLength: 255, pattern: `[\S]+`}
	registeredLimitServiceID  = schema{types: []string{"string"}, format: "uuid"}
	registeredLimitProperties = []property{
		{name: "service_id", schema: registeredLimitServiceID},
		{name: "region_id", schema: regionIDSchema},
		{name: "resource_name", schema: registeredLimitName},
		{name: "default_limit", schema: registeredLimitInteger},
		{name: "description", schema: schema{types: []string{"string", "null"}, maxLength: 255}},
	}
	registeredLimitCreateItem = schema{
		types: []string{"object"}, properties: registeredLimitProperties,
		required: []string{"service_id", "resource_name", "default_limit"}, additionalProperties: &closed,
		additionalFirst: true,
	}
	registeredLimitsCreateSchema = schema{
		types:      []string{"object"},
		properties: []property{{name: "registered_limits", schema: schema{types: []string{"array"}, items: &registeredLimitCreateItem, minItems: 1}}},
		required:   []string{"registered_limits"}, additionalProperties: &closed,
	}
	registeredLimitUpdateSchema = schema{
		types:      []string{"object"},
		properties: []property{{name: "registered_limit", schema: schema{types: []string{"object"}, properties: registeredLimitProperties, additionalProperties: &closed}}},
		required:   []string{"registered_limit"}, additionalProperties: &closed, additionalFirst: true,
	}
	registeredLimitQuerySchema = schema{types: []string{"object"}, properties: []property{
		{name: "service_id", schema: registeredLimitServiceID},
		{name: "region_id", schema: regionIDSchema},
		{name: "resource_name", schema: registeredLimitName},
	}}
)

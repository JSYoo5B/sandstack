package identity

// Keystone f6ee80e153b7309b04bca598846431fe9c4a7249,
// keystone/federation/schema.py: service provider request schemas.
var (
	federationServiceProviderURL = schema{
		types: []string{"string"}, maxLength: 225, pattern: `^[a-zA-Z0-9+.-]+:.+`,
	}
	federationServiceProviderProperties = []property{
		{name: "auth_url", schema: federationServiceProviderURL},
		{name: "sp_url", schema: federationServiceProviderURL},
		{name: "description", schema: schema{types: []string{"string", "null"}}},
		{name: "enabled", schema: booleanSchema},
		{name: "relay_state_prefix", schema: schema{types: []string{"string", "null"}}},
	}
	federationServiceProviderCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "service_provider", schema: schema{
			types: []string{"object"}, properties: federationServiceProviderProperties,
			required: []string{"auth_url", "sp_url"}, additionalProperties: &closed,
		}}},
		required: []string{"service_provider"}, additionalProperties: &closed,
	}
	federationServiceProviderUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "service_provider", schema: schema{
			types: []string{"object"}, properties: federationServiceProviderProperties,
			minProperties: 1, additionalProperties: &closed,
		}}},
		required: []string{"service_provider"}, additionalProperties: &closed,
	}
)

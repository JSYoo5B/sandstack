package identity

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/federation/schema.py#L181-L432
var (
	identityProviderTTLMinimum     = float64(0)
	identityProviderRemoteIDSchema = schema{types: []string{"string"}, maxLength: 255}
	identityProviderProperties     = []property{
		{name: "enabled", schema: booleanSchema},
		{name: "description", schema: schema{types: []string{"string", "null"}}},
		{name: "authorization_ttl", schema: schema{
			types: []string{"integer", "null"}, minimum: &identityProviderTTLMinimum,
		}},
		{name: "remote_ids", schema: schema{
			types: []string{"array", "null"}, items: &identityProviderRemoteIDSchema, uniqueItems: true,
		}},
	}
	identityProviderCreateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "identity_provider", schema: schema{
			types:                []string{"object"},
			properties:           append(append([]property{}, identityProviderProperties...), property{name: "domain_id", schema: nullable(idStringSchema)}),
			additionalProperties: &closed,
		}}},
		additionalProperties: &closed,
	}
	identityProviderUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "identity_provider", schema: schema{
			types: []string{"object"}, properties: identityProviderProperties,
			minProperties: 1, additionalProperties: &closed,
		}}},
		required: []string{"identity_provider"},
	}
	identityProviderQuerySchema = schema{types: []string{"object"}, properties: []property{
		{name: "id", schema: schema{types: []string{"string"}}},
		{name: "enabled", schema: booleanSchema},
	}}
	federationMappingIDSchema       = schema{types: []string{"string"}, minLength: 1, maxLength: 64}
	federationRemoteAttributeSchema = schema{types: []string{"string"}, maxLength: 64}
	federationProtocolCreateSchema  = schema{
		types: []string{"object"},
		properties: []property{{name: "protocol", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "mapping_id", schema: federationMappingIDSchema},
				{name: "remote_id_attribute", schema: nullable(federationRemoteAttributeSchema)},
			},
			required: []string{"mapping_id"}, additionalProperties: &closed, additionalFirst: true,
		}}},
		required: []string{"protocol"}, additionalProperties: &closed,
	}
	federationProtocolUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "protocol", schema: schema{
			types: []string{"object"},
			properties: []property{
				{name: "mapping_id", schema: federationMappingIDSchema},
				{name: "remote_id_attribute", schema: federationRemoteAttributeSchema},
			},
			minProperties: 1, additionalProperties: &closed,
		}}},
		required: []string{"protocol"}, additionalProperties: &closed,
	}
)

package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L69-L84
func TestPlacementSchemaErrorsShowTheSchemaAndTheInstanceWire(t *testing.T) {
	const placementConsumer = "55555555-5555-4555-8555-555555555555"
	caller := newPlacementCaller(t)
	caller.seed()

	for name, test := range map[string]struct {
		method, version, path, body, want string
	}{
		"inventory below the minimum": {
			http.MethodPost, "1.39", "/resource_providers/" + placementRoot + "/inventories",
			`{"resource_class": "DISK_GB", "total": 0}`,
			"JSON does not validate: " + `0 is less than the minimum of 1

Failed validating 'minimum' in schema['properties']['total']:
    {'type': 'integer', 'maximum': 2147483647, 'minimum': 1}

On instance['total']:
    0`,
		},
		"allocation of nothing of a class": {
			http.MethodPut, "1.38", "/allocations/" + placementConsumer,
			`{"allocations": {"` + placementRoot + `": {"resources": {"VCPU": 0}}},` +
				`"project_id": "p", "user_id": "u", "consumer_generation": null, "consumer_type": "X"}`,
			"JSON does not validate: " + `0 is less than the minimum of 1

Failed validating 'minimum' in schema['properties']['allocations']['patternProperties']['^[0-9a-fA-F-]{36}$']['properties']['resources']['patternProperties']['^[A-Z0-9_]+$']:
    {'type': 'integer', 'minimum': 1}

On instance['allocations']['` + placementRoot + `']['resources']['VCPU']:
    0`,
		},
		"empty project": {
			http.MethodPut, "1.38", "/allocations/" + placementConsumer,
			`{"allocations": {"` + placementRoot + `": {"resources": {"VCPU": 1}}},` +
				`"project_id": "", "user_id": "u", "consumer_generation": null, "consumer_type": "X"}`,
			"JSON does not validate: " + `'' should be non-empty

Failed validating 'minLength' in schema['properties']['project_id']:
    {'type': 'string', 'minLength': 1, 'maxLength': 255}

On instance['project_id']:
    ''`,
		},
		"malformed parent": {
			http.MethodPost, "1.39", "/resource_providers",
			`{"name": "new", "parent_provider_uuid": "x"}`,
			"JSON does not validate: " + `'x' is not a 'uuid'

Failed validating 'format' in schema[0]:
    {'type': 'string', 'format': 'uuid'}

On instance:
    'x'`,
		},
		"zero limit": {
			http.MethodGet, "1.39", "/allocation_candidates?resources=VCPU:1&limit=0",
			"",
			"Invalid query string parameters: " + `'0' does not match '^[1-9][0-9]*$'

Failed validating 'pattern' in schema['properties']['limit']:
    {'type': ['integer', 'string'],
     'pattern': '^[1-9][0-9]*$',
     'minimum': 1,
     'minLength': 1}

On instance['limit']:
    '0'`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			detail, _ := caller.refusal(http.StatusBadRequest, test.method, test.version, test.path, test.body)

			assert.Equal(t, placementBadRequest+strings.ReplaceAll(test.want, "\n", " ")+"  ", detail)
		})
	}
}

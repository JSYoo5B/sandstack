package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The resource and its collection share one name, which Neutron's controller
// takes for a bulk body.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/api/v2/base.py#L448-L475
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/db/security_groups_default_statefulness.py
func TestDefaultStatefulnessRequestsWire(t *testing.T) {
	const (
		path    = networkPath + "/v2.0/security-groups-default-statefulness"
		missing = path + "/00000000-0000-0000-0000-000000000000"
		empty   = `{"security_groups_default_statefulness":[]}`
	)
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	member := authenticate(t, instance).Token()
	failure := neutronError("HTTPInternalServerError",
		"Request Failed: internal server error while processing your request.")
	notFound := neutronError("SecurityGroupDefaultStatefulnessNotFound",
		"Security group default statefulness 00000000-0000-0000-0000-000000000000 could not be found.")
	refusal := func(message string) string { return neutronError("HTTPBadRequest", message) }

	for _, test := range []struct {
		name, method, path, body, token string
		status                          int
		want                            string
	}{
		{"list", http.MethodGet, path, "", member, http.StatusOK, empty},
		{"filters", http.MethodGet, path + "?project_id=x&stateful=no&id=y&sort_key=stateful&sort_dir=desc", "", admin,
			http.StatusOK, empty},
		{"boolean filter", http.MethodGet, path + "?stateful=maybe", "", admin, http.StatusBadRequest,
			neutronError("InvalidInput", "Invalid input for operation: 'maybe' cannot be converted to boolean.")},
		{"unknown filter", http.MethodGet, path + "?name=x", "", admin, http.StatusBadRequest,
			refusal("['name'] is invalid attribute for filtering")},
		{"unsortable", http.MethodGet, path + "?sort_key=name&sort_dir=asc", "", admin, http.StatusBadRequest,
			refusal("['name'] is invalid attribute for sort_keys")},
		{"create for a project", http.MethodPost, path,
			`{"security_groups_default_statefulness":{"stateful":false}}`, admin, http.StatusInternalServerError, failure},
		{"create for the cloud", http.MethodPost, path,
			`{"security_groups_default_statefulness":{"project_id":null,"stateful":false}}`, admin,
			http.StatusInternalServerError, failure},
		{"create by a member", http.MethodPost, path, `{"security_groups_default_statefulness":{}}`, member,
			http.StatusInternalServerError, failure},
		{"another project", http.MethodPost, path, `{"security_groups_default_statefulness":{"project_id":null}}`,
			member, http.StatusBadRequest, refusal("Specifying 'project_id' other than the authenticated project " +
				"in request is not allowed for the current user.")},
		{"identifier", http.MethodPost, path, `{"security_groups_default_statefulness":{"id":"x"}}`, admin,
			http.StatusBadRequest, refusal("Attribute 'id' not allowed in POST")},
		{"unknown attribute", http.MethodPost, path, `{"security_groups_default_statefulness":{"name":"x"}}`, admin,
			http.StatusBadRequest, refusal("Unrecognized attribute(s) 'name'")},
		{"bulk", http.MethodPost, path, `{"security_groups_default_statefulnesss":[]}`, admin,
			http.StatusBadRequest, refusal("Bulk operation not supported")},
		{"absent resource", http.MethodPost, path, `{"stateful":true}`, admin, http.StatusBadRequest,
			refusal("Unable to find 'security_groups_default_statefulness' in request body")},
		{"list as resource", http.MethodPost, path, `{"security_groups_default_statefulness":[]}`, admin,
			http.StatusBadRequest, refusal("Object 'security_groups_default_statefulness' contains invalid data")},
		{"show", http.MethodGet, missing, "", member, http.StatusNotFound, notFound},
		{"update", http.MethodPut, missing, `{"security_groups_default_statefulness":{"stateful":true}}`, member,
			http.StatusNotFound, notFound},
		{"update project", http.MethodPut, missing, `{"security_groups_default_statefulness":{"project_id":"x"}}`,
			admin, http.StatusBadRequest, refusal("Cannot update read-only attribute project_id")},
		{"delete", http.MethodDelete, missing, "", admin, http.StatusNotFound, notFound},
		{"delete with a body", http.MethodDelete, missing, `{"a":1}`, admin, http.StatusBadRequest,
			refusal("Request body is not supported in DELETE.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := networkPolicySend(t, instance, test.method, test.path, test.body, test.token)

			assert.Equal(t, test.status, status, "%s", body)
			assert.JSONEq(t, test.want, string(body))
		})
	}

	status, body := networkPolicySend(t, instance, http.MethodGet, path, "", admin)
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, empty, string(body))
}

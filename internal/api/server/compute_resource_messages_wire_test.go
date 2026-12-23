package server_test

import (
	"net/http"
	"testing"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/validators.py#L291-L330
func TestNovaResourceBodyAndLookupMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	server := "/servers/" + fixtureServerID
	unknown := "00000000-0000-4000-8000-000000000000"
	field := func(name, value, message string) string {
		return "Invalid input for field/attribute " + name + ". Value: " + value + ". " + message
	}
	required := func(name, value, property string) string {
		return field(name, value, "'"+property+"' is a required property")
	}

	for _, test := range []struct {
		token, method, path, body string
		status                    int
		message                   string
	}{
		{member, http.MethodPost, "/os-keypairs", `{}`, 400, "'keypair' is a required property"},
		{member, http.MethodPost, "/os-keypairs", `{"keypair":{}}`, 400, required("keypair", "{}", "name")},
		{member, http.MethodPost, "/os-keypairs", `{"keypair":{"name":"a","extra":1}}`, 400,
			field("keypair", "{'name': 'a', 'extra': 1}",
				"Additional properties are not allowed ('extra' was unexpected)")},
		{member, http.MethodPost, "/os-keypairs", `{"keypair":{"name":"a/b"}}`, 400,
			field("name", "a/b", `'a/b' does not match '^[_\\- a-zA-Z0-9]+$'`)},
		{member, http.MethodPost, server + "/metadata", `{}`, 400, "'metadata' is a required property"},
		{member, http.MethodPost, server + "/metadata", `{"metadata":{"a":1}}`, 400,
			field("a", "1", "1 is not of type 'string'")},
		{member, http.MethodPut, server + "/metadata", `{"metadata":{"a/b":"c"}}`, 400,
			field("metadata", "{'a/b': 'c'}",
				"'a/b' does not match any of the regexes: '^[a-zA-Z0-9-_:. ]{1,255}$'")},
		{member, http.MethodPut, server + "/metadata/a", `{"meta":{"a":"1","b":"2"}}`, 400,
			field("meta", "{'a': '1', 'b': '2'}", "{'a': '1', 'b': '2'} has too many properties")},

		{member, http.MethodPost, "/os-aggregates", `{"aggregate":{}}`, 400, required("aggregate", "{}", "name")},
		{admin, http.MethodPut, "/os-aggregates/999", `{"aggregate":{}}`, 400,
			field("aggregate", "{}", "{} is not valid under any of the given schemas")},
		{admin, http.MethodPut, "/os-aggregates/999", `{"aggregate":{"name":"a"}}`, 404,
			"Aggregate 999 could not be found."},
		{member, http.MethodPost, "/os-aggregates/999/action", `{"add_host":{}}`, 400,
			required("add_host", "{}", "host")},
		{member, http.MethodPost, "/os-aggregates/999/action", `{"add_host":{"host":"a"}}`, 403,
			"Policy doesn't allow os_compute_api:os-aggregates:add_host to be performed."},

		{member, http.MethodPost, "/flavors/nope/action", `{"addTenantAccess":{}}`, 400,
			required("addTenantAccess", "{}", "tenant")},
		{admin, http.MethodPost, "/flavors/nope/action", `{"addTenantAccess":{"tenant":"` + projectID + `"}}`, 404,
			"Flavor nope could not be found."},
		{admin, http.MethodPost, "/flavors/1/action", `{"addTenantAccess":{"tenant":"` + projectID + `"}}`, 409,
			"Can not add access to a public flavor."},
		{member, http.MethodPost, "/flavors/nope/os-extra_specs", `{"extra_specs":{"a":[]}}`, 400,
			field("a", "[]", "[] is not of type 'string', 'number'")},
		{admin, http.MethodPost, "/flavors/nope/os-extra_specs", `{"extra_specs":{"a":"b"}}`, 404,
			"Flavor nope could not be found."},
		{admin, http.MethodPut, "/flavors/nope/os-extra_specs/a", `{"b":"c"}`, 400, "Request body and URI mismatch"},
		{member, http.MethodGet, "/flavors/1/os-extra_specs/none", "", 404,
			"Flavor 1 has no extra specs with key none."},
		{admin, http.MethodDelete, "/flavors/1/os-extra_specs/none", "", 404,
			"Flavor 1 has no extra specs with key none."},

		{member, http.MethodPut, server + "/tags", `{}`, 400, "'tags' is a required property"},
		{member, http.MethodPut, server + "/tags", `{"tags":["a,b"]}`, 400,
			field("0", "a,b", "'a,b' does not match '^[^,/]*$'")},
		{member, http.MethodPut, server + "/tags/a", `{"a":1}`, 400, "{'a': 1} is not of type 'null'"},
		{member, http.MethodGet, server + "/tags/none", "", 404,
			"Server " + fixtureServerID + " has no tag 'none'"},
		{member, http.MethodDelete, server + "/tags/none", "", 404,
			"Instance " + fixtureServerID + " has no tag 'none'"},
		{member, http.MethodDelete, "/servers/" + unknown + "/tags", "", 404,
			"Instance " + unknown + " has no mapping to a cell."},
	} {
		code := map[int]string{400: "badRequest", 403: "forbidden", 404: "itemNotFound", 409: "conflictingRequest"}

		status, headers, body := computeVersionCall(t, instance, test.token, "2.26", test.method, test.path, test.body)

		requireNovaMessage(t, test.status, code[test.status], test.message, status, headers, body)
	}
}

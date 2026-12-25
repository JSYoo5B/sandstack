package server_test

import (
	"net/http"
	"testing"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/servers.py#L574-L733
func TestNovaReportsTheFirstOfTwoFaultsWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	server := "/servers/" + fixtureServerID
	digits := func(name string) string {
		return "Invalid input for query parameters " + name + ". Value: x. 'x' does not match '^[0-9]*$'"
	}
	body := func(name, value, kinds string) string {
		return "Invalid input for field/attribute " + name + ". Value: " + value + ". " + value + " is not of type " +
			kinds
	}

	for _, given := range []struct{ version, method, path, body, message string }{
		{"2.102", http.MethodGet, "/os-keypairs?z=1&a=1", "",
			"Additional properties are not allowed ('a', 'z' were unexpected)"},
		{"2.75", http.MethodGet, "/os-keypairs?bogus=1&limit=x", "", digits("limit")},
		{"2.75", http.MethodGet, "/os-server-groups?offset=x&limit=x", "", digits("limit")},
		{"2.75", http.MethodGet, "/os-server-groups?bogus=1&offset=x", "", digits("offset")},
		{"2.75", http.MethodGet, server + "/os-volume_attachments?bogus=1&limit=x", "", digits("limit")},
		{"2.75", http.MethodGet, "/os-simple-tenant-usage?bogus=1&limit=x", "", digits("limit")},
		{"2.75", http.MethodGet, server + "/os-instance-actions?bogus=1&limit=x", "", digits("limit")},
		{"2.1", http.MethodGet, "/servers?ramdisk_id=&kernel_id=", "",
			"Invalid input for query parameters kernel_id. Value: . '' is not a 'regex'"},
		{"2.1", http.MethodGet, "/servers?limit=x&hostname=", "",
			"Invalid input for query parameters hostname. Value: . '' is not a 'regex'"},
		{"2.1", http.MethodPost, server + "/action",
			`{"os-migrateLive":{"host":7,"disk_over_commit":7,"block_migration":true}}`,
			body("disk_over_commit", "7", "'boolean', 'string'")},
		{"2.1", http.MethodPost, server + "/action",
			`{"evacuate":{"adminPass":7,"onSharedStorage":7}}`, body("onSharedStorage", "7", "'boolean', 'string'")},
		{"2.81", http.MethodPost, "/os-aggregates/1/images", `{"cache":[{"bogus":1}]}`,
			"Invalid input for field/attribute 0. Value: {'bogus': 1}. " +
				"Additional properties are not allowed ('bogus' was unexpected)"},
	} {
		status, headers, response := computeVersionCall(
			t, instance, admin, given.version, given.method, given.path, given.body)

		requireNovaMessage(t, http.StatusBadRequest, "badRequest", given.message, status, headers, response)
	}
}

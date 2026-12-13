package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	novaQuotaSetV21 = `"cores":20,"fixed_ips":-1,"floating_ips":-1,"injected_file_content_bytes":10240,` +
		`"injected_file_path_bytes":255,"injected_files":5,"instances":10,"key_pairs":100,` +
		`"metadata_items":128,"ram":51200,"security_group_rules":-1,"security_groups":-1,` +
		`"server_group_members":10,"server_groups":10`
	novaQuotaSetV236 = `"cores":20,"injected_file_content_bytes":10240,"injected_file_path_bytes":255,` +
		`"injected_files":5,"instances":10,"key_pairs":100,"metadata_items":128,"ram":51200,` +
		`"server_group_members":10,"server_groups":10`
	novaQuotaClassV21 = `"cores":20,"fixed_ips":-1,"floating_ips":-1,"injected_file_content_bytes":10240,` +
		`"injected_file_path_bytes":255,"injected_files":5,"instances":10,"key_pairs":100,` +
		`"metadata_items":128,"ram":51200,"security_group_rules":-1,"security_groups":-1`
)

func quotaCall(
	t *testing.T, instance *httptest.Server, token, method, path, body, version string,
) (int, http.Header, []byte) {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": token}
	if version != "" {
		headers["OpenStack-API-Version"] = "compute " + version
	}
	return request(t, instance, method, computePath+path, body, headers)
}

func requireQuotaBody(t *testing.T, want string, status int, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.Equal(t, want, strings.TrimSpace(string(body)))
}

func requireQuotaFault(t *testing.T, wantStatus int, message string, status int, headers http.Header, body []byte) {
	t.Helper()
	kind := map[int]string{http.StatusBadRequest: "badRequest", http.StatusForbidden: "forbidden"}[wantStatus]
	requireNovaFault(t, wantStatus, kind, status, headers, body)
	want, err := json.Marshal(map[string]map[string]any{kind: {"code": wantStatus, "message": message}})
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(body))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L52-L257
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_sets.py#L116-L292
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L1417-L1447
func TestNovaQuotaSetReadsWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	reader := computeRoleToken(t, instance, projectID, "reader")
	path := "/os-quota-sets/" + projectID

	status, _, show := quotaCall(t, instance, member, http.MethodGet, path, "", "")
	readerStatus, _, readerShow := quotaCall(t, instance, reader, http.MethodGet, path, "", "2.35")
	filteredStatus, _, filtered := quotaCall(t, instance, member, http.MethodGet, path, "", "2.36")
	defaultsStatus, _, defaults := quotaCall(t, instance, member, http.MethodGet, path+"/defaults", "", "2.40")
	detailStatus, _, detail := quotaCall(t, instance, reader, http.MethodGet, path+"/detail", "", "2.36")

	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV21+`}}`, status, show)
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV21+`}}`, readerStatus, readerShow)
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV236+`}}`, filteredStatus, filtered)
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV236+`}}`, defaultsStatus, defaults)
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+
		`"cores":{"limit":20,"in_use":1,"reserved":0},`+
		`"injected_file_content_bytes":{"limit":10240,"in_use":0,"reserved":0},`+
		`"injected_file_path_bytes":{"limit":255,"in_use":0,"reserved":0},`+
		`"injected_files":{"limit":5,"in_use":0,"reserved":0},`+
		`"instances":{"limit":10,"in_use":1,"reserved":0},`+
		`"key_pairs":{"limit":100,"in_use":0,"reserved":0},`+
		`"metadata_items":{"limit":128,"in_use":0,"reserved":0},`+
		`"ram":{"limit":51200,"in_use":512,"reserved":0},`+
		`"server_group_members":{"limit":10,"in_use":0,"reserved":0},`+
		`"server_groups":{"limit":10,"in_use":0,"reserved":0}}}`, detailStatus, detail)

	status, headers, body := quotaCall(t, instance, member, http.MethodGet, "/os-quota-sets/other-project", "", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-quota-sets:show", status, headers, body)
	status, headers, body = quotaCall(t, instance, member, http.MethodGet,
		"/os-quota-sets/other-project/detail", "", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-quota-sets:detail", status, headers, body)
	status, _, body = quotaCall(t, instance, member, http.MethodGet, "/os-quota-sets/other-project/defaults", "", "")
	requireQuotaBody(t, `{"quota_set":{"id":"other-project",`+novaQuotaSetV21+`}}`, status, body)
	status, headers, body = quotaCall(t, instance, member, http.MethodGet, "/os-quota-class-sets/default", "", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-quota-class-sets:show", status, headers, body)

	admin := issueAdminToken(t, instance, "").ID
	status, headers, body = quotaCall(t, instance, admin, http.MethodGet, "/os-quota-sets/missing", "", "")
	requireQuotaFault(t, http.StatusBadRequest, "Project ID missing is not a valid project.", status, headers, body)
	status, _, body = quotaCall(t, instance, admin, http.MethodGet, "/os-quota-class-sets/default", "", "")
	requireQuotaBody(t, `{"quota_class_set":{"id":"default",`+novaQuotaClassV21+`}}`, status, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_sets.py#L154-L218
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/quota_sets.py#L19-L81
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/validators.py#L258-L346
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policies/quota_sets.py#L25-L84
func TestNovaQuotaSetUpdateValidationWire(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	path := "/os-quota-sets/" + projectID

	status, headers, body := quotaCall(t, instance, member, http.MethodPut, path, `{"quota_set":{"cores":5}}`, "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-quota-sets:update", status, headers, body)
	status, headers, body = quotaCall(t, instance, member, http.MethodDelete, path, "", "")
	requireNovaPolicyRefusal(t, "os_compute_api:os-quota-sets:delete", status, headers, body)

	for _, test := range []struct {
		version, body, message string
	}{
		{"", `{"quota":{}}`, "'quota_set' is a required property"},
		{"", `{"quota_set":{"cores":"abc"}}`,
			"Invalid input for field/attribute cores. Value: abc. 'abc' does not match '^-?[0-9]+$'"},
		{"", `{"quota_set":{"cores":-2}}`,
			"Invalid input for field/attribute cores. Value: -2. -2 is less than the minimum of -1"},
		{"", `{"quota_set":{"ram":"2147483648"}}`,
			"Invalid input for field/attribute ram. Value: 2147483648. 2147483648 is greater than the maximum of 2147483647"},
		{"", `{"quota_set":{"cores":true}}`,
			"Invalid input for field/attribute cores. Value: True. True is not of type 'integer', 'string'"},
		{"", `{"quota_set":{"networks":1}}`,
			"Invalid input for field/attribute quota_set. Value: {'networks': 1}. " +
				"Additional properties are not allowed ('networks' was unexpected)"},
		{"2.36", `{"quota_set":{"floating_ips":1}}`,
			"Invalid input for field/attribute quota_set. Value: {'floating_ips': 1}. " +
				"Additional properties are not allowed ('floating_ips' was unexpected)"},
	} {
		status, headers, body = quotaCall(t, instance, member, http.MethodPut, path, test.body, test.version)
		requireQuotaFault(t, http.StatusBadRequest, test.message, status, headers, body)
	}

	status, headers, body = quotaCall(t, instance, admin, http.MethodPut, path,
		`{"quota_set":{"cores":3,"instances":0}}`, "")
	requireQuotaFault(t, http.StatusBadRequest,
		"Quota limit 0 for instances must be greater than or equal to already used and reserved 1.",
		status, headers, body)
	status, headers, body = quotaCall(t, instance, admin, http.MethodPut, "/os-quota-sets/missing",
		`{"quota_set":{"cores":3}}`, "")
	requireQuotaFault(t, http.StatusBadRequest, "Project ID missing is not a valid project.", status, headers, body)
	status, _, body = quotaCall(t, instance, admin, http.MethodGet, path, "", "")
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV21+`}}`, status, body)

	status, _, body = quotaCall(t, instance, admin, http.MethodPut, path,
		`{"quota_set":{"floating_ips":"7","instances":0,"force":"True"}}`, "2.35")
	requireQuotaBody(t, `{"quota_set":{`+strings.NewReplacer(
		`"floating_ips":-1`, `"floating_ips":7`, `"instances":10`, `"instances":0`).Replace(novaQuotaSetV21)+`}}`,
		status, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/quota.py#L179-L290
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/quota_classes.py#L89-L152
func TestNovaQuotaSetUsersClassesAndResetWire(t *testing.T) {
	instance := startServer(t, "")
	_, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	path := "/os-quota-sets/" + projectID

	status, _, body := quotaCall(t, instance, admin, http.MethodPut, path+"?user_id=&user_id=alice",
		`{"quota_set":{"cores":3,"fixed_ips":4}}`, "")
	userStatus, _, user := quotaCall(t, instance, admin, http.MethodGet, path+"?user_id=alice", "", "2.36")
	projectStatus, _, project := quotaCall(t, instance, admin, http.MethodGet, path, "", "")
	detailStatus, _, detail := quotaCall(t, instance, admin, http.MethodGet,
		path+"/detail?user_id=bob&user_id=alice", "", "2.36")

	alice := strings.Replace(novaQuotaSetV236, `"cores":20`, `"cores":3`, 1)
	requireQuotaBody(t, `{"quota_set":{`+strings.NewReplacer(
		`"cores":20`, `"cores":3`, `"fixed_ips":-1`, `"fixed_ips":4`).Replace(novaQuotaSetV21)+`}}`, status, body)
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+alice+`}}`, userStatus, user)
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+
		strings.Replace(novaQuotaSetV21, `"fixed_ips":-1`, `"fixed_ips":4`, 1)+`}}`, projectStatus, project)
	require.Equal(t, http.StatusOK, detailStatus, "%s", detail)
	assert.Contains(t, string(detail), `"cores":{"limit":3,"in_use":0,"reserved":0}`)
	assert.Contains(t, string(detail), `"instances":{"limit":10,"in_use":0,"reserved":0}`)
	status, headers, body := quotaCall(t, instance, admin, http.MethodPut, path+"?user_id=alice",
		`{"quota_set":{"cores":21}}`, "")
	requireQuotaFault(t, http.StatusBadRequest, "Quota limit 21 for cores must be less than or equal to 20.",
		status, headers, body)

	status, headers, body = quotaCall(t, instance, admin, http.MethodDelete, path, "", "")
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Empty(t, body)
	assert.Equal(t, "application/json", headers.Get("Content-Type"))
	status, _, body = quotaCall(t, instance, admin, http.MethodGet, path+"?user_id=alice", "", "")
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV21+`}}`, status, body)

	status, _, body = quotaCall(t, instance, admin, http.MethodPut, "/os-quota-class-sets/default",
		`{"quota_class_set":{"instances":"50","server_groups":3}}`, "2.40")
	classDefaults := strings.NewReplacer(`"instances":10`, `"instances":50`, `"server_groups":10`, `"server_groups":3`)
	requireQuotaBody(t, `{"quota_class_set":{`+classDefaults.Replace(novaQuotaClassV21)+`}}`, status, body)
	status, _, body = quotaCall(t, instance, admin, http.MethodGet, path+"/defaults", "", "")
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+classDefaults.Replace(novaQuotaSetV21)+`}}`,
		status, body)
	status, _, body = quotaCall(t, instance, admin, http.MethodGet, "/os-quota-class-sets/gold", "", "")
	requireQuotaBody(t, `{"quota_class_set":{"id":"gold",`+novaQuotaClassV21+`}}`, status, body)
	status, headers, body = quotaCall(t, instance, admin, http.MethodPut,
		"/os-quota-class-sets/"+strings.Repeat("c", 256), `{"quota_class_set":{"cores":1}}`, "")
	requireQuotaFault(t, http.StatusBadRequest, "quota_class_name has 256 characters, more than 255.",
		status, headers, body)
	status, headers, body = quotaCall(t, instance, admin, http.MethodPut, "/os-quota-class-sets/gold",
		`{"quota_class_set":{"force":true}}`, "")
	requireQuotaFault(t, http.StatusBadRequest, "Invalid input for field/attribute quota_class_set. "+
		"Value: {'force': True}. Additional properties are not allowed ('force' was unexpected)", status, headers, body)

	status, _, body = quotaCall(t, instance, admin, http.MethodPut, path, `{"quota_set":{"ram":1024}}`, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	admin = issueAdminToken(t, instance, "").ID
	status, _, body = quotaCall(t, instance, admin, http.MethodGet, path, "", "")
	requireQuotaBody(t, `{"quota_set":{"id":"`+projectID+`",`+novaQuotaSetV21+`}}`, status, body)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L834-L836
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1178-L1180
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/keypairs.py#L102-L103
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/server_groups.py#L222-L231
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/limits.py#L63-L76
func TestNovaQuotaEnforcementWire(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, _, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-sets/"+projectID,
		`{"quota_set":{"instances":1,"ram":1024,"key_pairs":0,"server_groups":0,"metadata_items":1}}`, "")
	require.Equal(t, http.StatusOK, status, "%s", body)

	createStatus, createHeaders, created := quotaCall(t, instance, member, http.MethodPost, "/servers",
		`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1"}}`, "")
	keyStatus, keyHeaders, key := quotaCall(t, instance, member, http.MethodPost, "/os-keypairs",
		`{"keypair":{"name":"deploy"}}`, "")
	groupStatus, groupHeaders, group := quotaCall(t, instance, member, http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"web","policies":["affinity"]}}`, "")
	metadataStatus, metadataHeaders, metadata := quotaCall(t, instance, member, http.MethodPost,
		"/servers/"+fixtureServerID+"/metadata", `{"metadata":{"a":"1","b":"2"}}`, "")
	resizeStatus, resizeHeaders, resize := quotaCall(t, instance, member, http.MethodPost,
		"/servers/"+fixtureServerID+"/action", `{"resize":{"flavorRef":"2"}}`, "")
	limitsStatus, _, limits := quotaCall(t, instance, member, http.MethodGet, "/limits", "", "2.40")

	requireQuotaFault(t, http.StatusForbidden, "Quota exceeded for instances: Requested 1, but already used 1 of 1 instances",
		createStatus, createHeaders, created)
	requireQuotaFault(t, http.StatusForbidden, "Quota exceeded, too many key pairs.", keyStatus, keyHeaders, key)
	requireQuotaFault(t, http.StatusForbidden, "Quota exceeded, too many server groups.",
		groupStatus, groupHeaders, group)
	requireQuotaFault(t, http.StatusForbidden, "Maximum number of metadata items exceeds 1",
		metadataStatus, metadataHeaders, metadata)
	requireQuotaFault(t, http.StatusForbidden, "Quota exceeded for ram: Requested 1536, but already used 512 of 1024 ram",
		resizeStatus, resizeHeaders, resize)
	require.Equal(t, http.StatusOK, limitsStatus, "%s", limits)
	assert.JSONEq(t, `{"limits":{"rate":[],"absolute":{"maxTotalInstances":1,"maxTotalCores":20,`+
		`"maxTotalRAMSize":1024,"maxServerMeta":1,"maxPersonality":5,"maxPersonalitySize":10240,`+
		`"maxTotalKeypairs":0,"maxServerGroups":0,"maxServerGroupMembers":10,"totalRAMUsed":512,`+
		`"totalCoresUsed":1,"totalInstancesUsed":1,"totalServerGroupsUsed":0}}}`, string(limits))
}

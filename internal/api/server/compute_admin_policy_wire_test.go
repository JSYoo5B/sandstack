package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bootSecondProjectServer(t *testing.T, instance *httptest.Server, name string) (string, string) {
	t.Helper()
	provider := authenticateSecond(t, instance)
	clients := newProjectClients(t, provider)
	imageID, _ := prepareSecondProjectBoot(t, clients)
	return bootImageServer(t, clients.compute, name, imageID), routerProjectID(t, provider)
}

func listedServerFields(t *testing.T, body []byte) []map[string]json.RawMessage {
	t.Helper()
	var listed struct {
		Servers []map[string]json.RawMessage `json:"servers"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	return listed.Servers
}

func listedServerIDs(t *testing.T, body []byte) []string {
	t.Helper()
	servers := listedServerFields(t, body)
	ids := make([]string, len(servers))
	for i, fields := range servers {
		require.NoError(t, json.Unmarshal(fields["id"], &ids[i]))
	}
	return ids
}

func domainScopedComputeToken(t *testing.T, instance *httptest.Server) string {
	t.Helper()
	admin := issueAdminToken(t, instance, "").ID
	user := createGrantUser(t, instance, admin, "compute-domain-member", "default")
	status, data := keystoneRequest(t, instance, admin, http.MethodPut,
		"/domains/default/users/"+user+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, body := scopedUserToken(t, instance, user, `{"domain":{"id":"default"}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	return token
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L192-L366
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1497-L1608
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/common.py#L504-L519
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L3264-L3270
func TestComputeAdminListsServersAcrossProjects(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	member, projectID := primaryComputeToken(t, instance)
	foreign, foreignProject := bootSecondProjectServer(t, instance, "foreign-web")
	admin := issueAdminToken(t, instance, "").ID
	list := func(token, path string, query url.Values) (int, http.Header, []byte) {
		t.Helper()
		return computeCall(t, instance, token, http.MethodGet, path+"?"+query.Encode(), "")
	}

	allStatus, _, all := list(admin, "/servers/detail", url.Values{"all_tenants": {"1"}})
	emptyStatus, _, empty := list(admin, "/servers", url.Values{"all_tenants": {""}, "project_id": {foreignProject}})
	_, _, scoped := list(admin, "/servers", url.Values{"all_tenants": {" YES "}, "tenant_id": {foreignProject}})
	_, _, lastWins := list(admin, "/servers",
		url.Values{"all_tenants": {"on"}, "project_id": {foreignProject}, "tenant_id": {projectID}})
	_, _, ignored := list(admin, "/servers", url.Values{"tenant_id": {foreignProject}, "project_id": {foreignProject}})
	_, _, disabled := list(admin, "/servers", url.Values{"all_tenants": {"off"}})
	_, _, ownDetail := list(member, "/servers/detail", url.Values{"project_id": {foreignProject}})

	require.Equal(t, http.StatusOK, allStatus, "%s", all)
	assert.ElementsMatch(t, []string{foreign, fixtureServerID}, listedServerIDs(t, all))
	for _, fields := range listedServerFields(t, all) {
		assert.JSONEq(t, `"sandstack"`, string(fields["OS-EXT-SRV-ATTR:host"]))
		assert.NotContains(t, fields, "host_status")
	}
	require.Equal(t, http.StatusOK, emptyStatus, "%s", empty)
	assert.Equal(t, []string{foreign}, listedServerIDs(t, empty))
	assert.Equal(t, []string{foreign}, listedServerIDs(t, scoped))
	assert.Equal(t, []string{fixtureServerID}, listedServerIDs(t, lastWins))
	assert.Empty(t, listedServerIDs(t, ignored))
	assert.Empty(t, listedServerIDs(t, disabled))
	assert.Equal(t, []string{fixtureServerID}, listedServerIDs(t, ownDetail))
	for _, fields := range listedServerFields(t, ownDetail) {
		assert.NotContains(t, fields, "OS-EXT-SRV-ATTR:host")
	}
}

func TestComputeAllTenantsRefusalsFollowNovaOrder(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID

	indexStatus, indexHeaders, index := computeCall(t, instance, member, http.MethodGet,
		"/servers?all_tenants=1&limit=1", "")
	detailStatus, detailHeaders, detail := computeCall(t, instance, member, http.MethodGet,
		"/servers/detail?all_tenants=true", "")
	statusFirst, _, unknown := computeCall(t, instance, member, http.MethodGet,
		"/servers/detail?all_tenants=1&status=bogus", "")
	invalidStatus, invalidHeaders, invalid := computeCall(t, instance, admin, http.MethodGet,
		"/servers?all_tenants=maybe", "")

	requireNovaPolicyRefusal(t, "os_compute_api:servers:index:get_all_tenants", indexStatus, indexHeaders, index)
	requireNovaPolicyRefusal(t, "os_compute_api:servers:detail:get_all_tenants", detailStatus, detailHeaders, detail)
	require.Equal(t, http.StatusOK, statusFirst, "%s", unknown)
	assert.JSONEq(t, `{"servers":[]}`, string(unknown))
	require.Equal(t, http.StatusBadRequest, invalidStatus, "%s", invalid)
	assert.Equal(t, "application/json; charset=UTF-8", invalidHeaders.Get("Content-Type"))
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Unrecognized value 'maybe', `+
		`acceptable values are: '0', '1', 'f', 'false', 'n', 'no', 'off', 'on', 't', 'true', 'y', 'yes'"}}`,
		string(invalid))
}

func TestComputeAllTenantsPagesKeepTheQuery(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	foreign, _ := bootSecondProjectServer(t, instance, "foreign-page")
	admin := issueAdminToken(t, instance, "").ID

	status, _, body := computeCall(t, instance, admin, http.MethodGet, "/servers?all_tenants=1&limit=1", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var page struct {
		Servers []struct {
			ID string `json:"id"`
		} `json:"servers"`
		Links []struct {
			Href string `json:"href"`
		} `json:"servers_links"`
	}
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Servers, 1)
	require.Len(t, page.Links, 1)
	next, err := url.Parse(page.Links[0].Href)
	require.NoError(t, err)
	status, _, rest := computeCall(t, instance, admin, http.MethodGet, "/servers?"+next.RawQuery, "")

	assert.Equal(t, "1", next.Query().Get("all_tenants"))
	assert.Equal(t, page.Servers[0].ID, next.Query().Get("marker"))
	require.Equal(t, http.StatusOK, status, "%s", rest)
	assert.ElementsMatch(t, []string{foreign, fixtureServerID}, append(listedServerIDs(t, rest), page.Servers[0].ID))
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/views/servers.py#L355-L388
func TestComputeShowAddsExtendedAttributesForAdmins(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID

	_, _, adminBody := computeCall(t, instance, admin, http.MethodGet, server, "")
	_, _, memberBody := computeCall(t, instance, member, http.MethodGet, server, "")
	var adminView, memberView struct {
		Server map[string]json.RawMessage `json:"server"`
	}
	require.NoError(t, json.Unmarshal(adminBody, &adminView))
	require.NoError(t, json.Unmarshal(memberBody, &memberView))

	assert.JSONEq(t, `"sandstack"`, string(adminView.Server["OS-EXT-SRV-ATTR:host"]))
	assert.JSONEq(t, `"sandstack"`, string(adminView.Server["OS-EXT-SRV-ATTR:hypervisor_hostname"]))
	assert.JSONEq(t, `"instance-00000001"`, string(adminView.Server["OS-EXT-SRV-ATTR:instance_name"]))
	for _, key := range []string{"host", "hypervisor_hostname", "instance_name"} {
		assert.NotContains(t, memberView.Server, "OS-EXT-SRV-ATTR:"+key)
		delete(adminView.Server, "OS-EXT-SRV-ATTR:"+key)
	}
	assert.Equal(t, memberView.Server, adminView.Server)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L246-L252
func TestComputeAdminActsOnLockedServer(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	server := "/servers/" + fixtureServerID
	action := server + "/action"
	require.Equal(t, http.StatusAccepted, responseStatus(computeCall(t, instance, member, http.MethodPost, action,
		`{"lock":null}`)))

	memberStatus, memberHeaders, memberBody := computeCall(t, instance, member, http.MethodPost, action,
		`{"os-stop":null}`)
	adminStop := responseStatus(computeCall(t, instance, admin, http.MethodPost, action, `{"os-stop":null}`))
	adminMetadata, _, metadata := computeCall(t, instance, admin, http.MethodPut, server+"/metadata/owner",
		`{"meta":{"owner":"admin"}}`)
	_, _, shown := computeCall(t, instance, member, http.MethodGet, server, "")

	require.Equal(t, http.StatusConflict, memberStatus, "%s", memberBody)
	assert.Equal(t, "application/json; charset=UTF-8", memberHeaders.Get("Content-Type"))
	assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":"Instance `+fixtureServerID+` is locked"}}`,
		string(memberBody))
	assert.Equal(t, http.StatusAccepted, adminStop)
	assert.Equal(t, http.StatusOK, adminMetadata, "%s", metadata)
	assert.Equal(t, "SHUTOFF", decodeWireComputeServer(t, shown).Status)
}

// https://github.com/openstack/oslo.policy/blob/1ba12b667f931073317b6cc5f1b62ef7e6c7af3e/oslo_policy/policy.py#L1121-L1147
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/policy.py#L190-L197
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/context.py#L342-L358
func TestComputeDomainAndSystemTokensFollowNovaScopeChecks(t *testing.T) {
	instance := startServer(t, "")
	system := issueAdminToken(t, instance, `{"scope":"system"}`).ID
	domain := domainScopedComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	missing := "/servers/00000000-0000-4000-8000-000000000000"

	for name, token := range map[string]string{"system admin": system, "domain member": domain} {
		t.Run(name, func(t *testing.T) {
			for _, call := range []struct {
				rule, method, path, body string
			}{
				{"os_compute_api:servers:index", http.MethodGet, "/servers", ""},
				{"os_compute_api:servers:detail", http.MethodGet, "/servers/detail?all_tenants=1", ""},
				{"os_compute_api:servers:create", http.MethodPost, "/servers",
					`{"server":{"name":"new","imageRef":"962a0750-d2e0-4400-88e0-a9ad35758eac","flavorRef":"1"}}`},
				{"os_compute_api:os-keypairs:index", http.MethodGet, "/os-keypairs", ""},
				{"os_compute_api:os-server-groups:index", http.MethodGet, "/os-server-groups", ""},
				{"os_compute_api:limits", http.MethodGet, "/limits", ""},
				{"os_compute_api:os-availability-zone:list", http.MethodGet, "/os-availability-zone", ""},
			} {
				status, headers, body := computeCall(t, instance, token, call.method, call.path, call.body)

				requireNovaPolicyRefusal(t, call.rule, status, headers, body)
			}
			missingStatus, missingHeaders, missingBody := computeCall(t, instance, token, http.MethodGet, missing, "")
			flavorStatus, flavorHeaders, flavor := computeCall(t, instance, token, http.MethodGet, "/flavors/1", "")

			requireNovaFault(t, http.StatusNotFound, "itemNotFound", missingStatus, missingHeaders, missingBody)
			if token == system {
				assert.Equal(t, http.StatusOK, flavorStatus, "%s", flavor)
			} else {
				requireNovaFault(t, http.StatusForbidden, "forbidden", flavorStatus, flavorHeaders, flavor)
			}
		})
	}

	adminStatus, adminHeaders, adminBody := computeCall(t, instance, system, http.MethodGet, server, "")
	memberStatus, memberHeaders, memberBody := computeCall(t, instance, domain, http.MethodPost, server+"/action",
		`{"os-stop":null}`)

	requireNovaPolicyRefusal(t, "os_compute_api:servers:show", adminStatus, adminHeaders, adminBody)
	require.Equal(t, http.StatusForbidden, memberStatus, "%s", memberBody)
	assert.Equal(t, "application/json; charset=UTF-8", memberHeaders.Get("Content-Type"))
	assert.JSONEq(t, `{"forbidden":{"code":403,"message":"Forbidden"}}`, string(memberBody))
}

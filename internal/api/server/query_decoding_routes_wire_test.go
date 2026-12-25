package server_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// beyondNetURL makes a query longer than net/url parses, without a parameter.
var beyondNetURL = strings.Repeat("&", 10_000)

func TestListsNeverDropTheFilterOfALongQueryWire(t *testing.T) {
	instance := startOptionalServices(t, enableEveryService)
	for _, service := range queriedServices {
		t.Run(service.name, func(t *testing.T) {
			headers := service.requestHeaders(t, instance)
			for i, value := range []string{"wanted", "other"} {
				body := fmt.Sprintf(service.create, value)
				if service.name == "DNS" {
					body = fmt.Sprintf(`{"name":"long%d.example.","email":"a@example.org","description":%q}`, i, value)
				}
				status, _, data := request(t, instance, http.MethodPost, service.path, body, headers)
				require.Less(t, status, http.StatusMultipleChoices, "%s", data)
			}

			status, _, data := request(t, instance, http.MethodGet,
				service.path+"?"+service.filter+"=wanted"+beyondNetURL, "", headers)

			if status != http.StatusBadRequest {
				require.Equal(t, http.StatusOK, status, "%s", data)
				assert.Equal(t, []any{"wanted"}, service.listed(t, instance, data, headers))
			}
		})
	}
}

func TestKeyPairDeleteKeepsTheUserOfALongQueryWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{
		"X-Auth-Token": issueAdminToken(t, instance, "").ID, "X-OpenStack-Nova-API-Version": "2.10",
	}
	const keyPairs = "/compute/v2.1/os-keypairs"
	for _, body := range []string{
		`{"keypair":{"name":"shared"}}`, `{"keypair":{"name":"shared","user_id":"someone"}}`,
	} {
		status, _, data := request(t, instance, http.MethodPost, keyPairs, body, headers)
		require.Equal(t, http.StatusCreated, status, "%s", data)
	}

	deleted, _, data := request(
		t, instance, http.MethodDelete, keyPairs+"/shared?user_id=someone"+beyondNetURL, "", headers)
	own, _, _ := request(t, instance, http.MethodGet, keyPairs+"/shared", "", headers)
	theirs, _, _ := request(t, instance, http.MethodGet, keyPairs+"/shared?user_id=someone", "", headers)

	require.Equal(t, http.StatusNoContent, deleted, "%s", data)
	assert.Equal(t, http.StatusOK, own)
	assert.Equal(t, http.StatusNotFound, theirs)
}

func TestVolumePageOfALongQueryKeepsItsNextLinkWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	specs := volumePath + "/" + f.adminProject + "/qos-specs"
	for _, name := range []string{"one", "two"} {
		f.send(t, http.MethodPost, specs, fmt.Sprintf(`{"qos_specs":{"name":%q}}`, name), f.admin, http.StatusOK)
	}

	page := f.send(t, http.MethodGet, specs+"?limit=1"+beyondNetURL, "", f.admin, http.StatusOK)

	assert.Contains(t, string(page), `"rel":"next"`)
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/limits.py#L27-L30
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/views/groups.py#L71-L76
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/common.py#L326-L327
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L223-L228
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/contrib/quotas.py#L75-L79
func TestVolumeRoutesRefuseQueriesThatAreNotUTF8Wire(t *testing.T) {
	wire := genericGroupWire{f: newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "undecodable"))
	for _, test := range []struct {
		name, path, version string
		headers             map[string]string
		want                int
	}{
		{"limits", "/limits", "3.0", wire.f.owner, http.StatusBadRequest},
		{"group", "/groups/" + group, "3.25", wire.f.owner, http.StatusBadRequest},
		{"group before list_volume", "/groups/" + group, "3.24", wire.f.owner, http.StatusOK},
		{"group snapshots before paging", "/group_snapshots", "3.28", wire.f.owner, http.StatusBadRequest},
		{"summary of a member", "/volumes/summary", "3.12", wire.f.owner, http.StatusBadRequest},
		{"quota set ahead of its policy", "/os-quota-sets/" + wire.f.adminProject, "3.0", wire.f.reader,
			http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := maps.Clone(test.headers)
			headers["OpenStack-API-Version"] = "volume " + test.version

			status, _, data := request(
				t, wire.f.instance, http.MethodGet, volumePath+"/"+wire.f.project+test.path+"?x=%88", "", headers)

			assert.Equal(t, test.want, status, "%s", data)
			if test.want == http.StatusBadRequest {
				assert.Contains(t, string(data), "could not be decoded by Cinder.")
			}
		})
	}
}

// These controllers of Neutron take only the path and the body.
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/tagging.py#L205-L222
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/quotasv2.py#L82-L124
// https://github.com/openstack/neutron/blob/8b7193b8b7d88f216b6ab89814750d9e8a2ed779/neutron/extensions/dhcpagentscheduler.py#L69-L76
func TestNetworkRoutesThatReadNoQueryTakeAnyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	network := createdID(t, f.send(t, http.MethodPost, networksPath, `{"network":{"name":"n"}}`, f.admin,
		http.StatusCreated), "network")
	for path, want := range map[string]int{
		networksPath + "/" + network + "/tags":           http.StatusOK,
		networksPath + "/" + network + "/dhcp-agents":    http.StatusOK,
		"/network/v2.0/quotas":                           http.StatusOK,
		"/network/v2.0/quotas/" + f.project:              http.StatusOK,
		"/network/v2.0/quotas/" + f.project + "/default": http.StatusOK,
		"/network/v2.0/agents":                           http.StatusInternalServerError,
		networksPath + "/" + network:                     http.StatusInternalServerError,
	} {
		t.Run(path, func(t *testing.T) {
			status, _, data := request(t, f.instance, http.MethodGet, path+"?x=%88", "", f.admin)

			assert.Equal(t, want, status, "%s", data)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/simple_tenant_usage.py#L250-L262
func TestUsageDetailComesFromTheRawQueryWire(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{
		"X-Auth-Token": issueAdminToken(t, instance, "").ID, "X-OpenStack-Nova-API-Version": "2.37",
	}
	status, _, data := request(t, instance, http.MethodPost, "/compute/v2.1/servers",
		`{"server":{"name":"used","flavorRef":"1","imageRef":"`+fixtureImageID+`","networks":"none"}}`, headers)
	require.Equal(t, http.StatusAccepted, status, "%s", data)
	reported := func(query string) map[string]json.RawMessage {
		status, _, data := request(
			t, instance, http.MethodGet, "/compute/v2.1/os-simple-tenant-usage?"+query, "", headers)
		require.Equal(t, http.StatusOK, status, "%s", data)
		var body struct {
			Usages []map[string]json.RawMessage `json:"tenant_usages"`
		}
		require.NoError(t, json.Unmarshal(data, &body))
		require.NotEmpty(t, body.Usages, "%s", data)
		return body.Usages[0]
	}

	detailed, plain := reported("detailed=1"), reported("detailed=1;x")

	assert.Contains(t, detailed, "server_usages")
	assert.NotContains(t, plain, "server_usages")
}

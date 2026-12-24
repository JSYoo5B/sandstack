package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dnsFloatingIPs = "/reverse/floatingips"

type dnsFloatingIP struct {
	ID      string `json:"id"`
	Address string `json:"floating_ip_address"`
}

func (f dnsFloatingIP) path() string { return dnsFloatingIPs + "/RegionOne:" + f.ID }

// reverseNames gives the names of the reverse zone and of the PTR record.
func (f dnsFloatingIP) reverseNames() (zone, name string) {
	octets := strings.Split(f.Address, ".")
	zone = octets[2] + "." + octets[1] + "." + octets[0] + ".in-addr.arpa."
	return zone, octets[3] + "." + zone
}

// allocateFloatingIP creates a floating IP. The members come after its
// network.
func (w dnsWire) allocateFloatingIP(members string) dnsFloatingIP {
	w.t.Helper()
	status, _, data := request(w.t, w.instance, http.MethodPost, floatingIPsPath,
		`{"floatingip":{"floating_network_id":"`+externalNetworkID+`"`+members+`}}`,
		map[string]string{"X-Auth-Token": w.token})
	require.Equal(w.t, http.StatusCreated, status, "%s", data)
	var created struct {
		FloatingIP dnsFloatingIP `json:"floatingip"`
	}
	require.NoError(w.t, json.Unmarshal(data, &created))
	return created.FloatingIP
}

func (w dnsWire) releaseFloatingIP(floatingIP dnsFloatingIP) {
	w.t.Helper()
	status, _, data := request(w.t, w.instance, http.MethodDelete, floatingIPsPath+"/"+floatingIP.ID, "",
		map[string]string{"X-Auth-Token": w.token})
	require.Equal(w.t, http.StatusNoContent, status, "%s", data)
}

func TestDNSFloatingIPNameLifecycleWire(t *testing.T) {
	w := newDNSWire(t)
	floatingIP := w.allocateFloatingIP("")
	zoneName, recordName := floatingIP.reverseNames()

	unnamed, _ := w.send(http.MethodGet, floatingIP.path(), "", http.StatusNotFound)
	set, _ := w.send(http.MethodPatch, floatingIP.path(),
		`{"ptrdname":"www.example.com.","description":"web"}`, http.StatusAccepted)
	shown, _ := w.send(http.MethodGet, floatingIP.path(), "", http.StatusOK)
	changed, _ := w.send(http.MethodPatch, floatingIP.path(),
		`{"ptrdname":"mail.example.com.","ttl":600}`, http.StatusAccepted)
	listed, _ := w.send(http.MethodGet, dnsFloatingIPs, "", http.StatusOK)
	sets, _ := w.send(http.MethodGet, "/recordsets?type=PTR", "", http.StatusOK)
	zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)
	managed, _ := w.admin().send(http.MethodGet, "/zones?name="+zoneName, "", http.StatusOK,
		"X-Auth-All-Projects", "true")
	ignored, _ := w.send(http.MethodPatch, floatingIP.path(), `{"ttl":60}`, http.StatusAccepted)
	kept, _ := w.send(http.MethodGet, floatingIP.path(), "", http.StatusOK)
	unset, _ := w.send(http.MethodPatch, floatingIP.path(), `{"ptrdname":null}`, http.StatusAccepted)
	gone, _ := w.send(http.MethodGet, floatingIP.path(), "", http.StatusNotFound)
	again, _ := w.send(http.MethodPatch, floatingIP.path(), `{"ptrdname":null}`, http.StatusNotFound)

	assert.Equal(t, "not_found", unnamed["type"])
	assert.Contains(t, unnamed["message"], "FloatingIP "+floatingIP.ID+` in RegionOne is not associated for project "`)
	assert.Equal(t, map[string]any{
		"id": "RegionOne:" + floatingIP.ID, "description": "web", "address": floatingIP.Address,
		"ptrdname": "www.example.com.", "ttl": 3600.0, "action": "CREATE", "status": "PENDING",
		"links": map[string]any{"self": w.instance.URL + dnsPath + floatingIP.path()},
	}, set)
	assert.Equal(t, "ACTIVE", shown["status"])
	assert.Equal(t, "NONE", shown["action"])
	assert.Equal(t, "UPDATE", changed["action"])
	assert.EqualValues(t, 600, changed["ttl"])
	assert.Nil(t, changed["description"])
	require.Len(t, listed["floatingips"], 1)
	assert.Equal(t, map[string]any{"self": w.instance.URL + dnsPath + dnsFloatingIPs}, listed["links"])
	require.Len(t, sets["recordsets"], 1)
	record := sets["recordsets"].([]any)[0].(map[string]any)
	assert.Equal(t, recordName, record["name"])
	assert.Equal(t, []any{"mail.example.com."}, record["records"])
	assert.Empty(t, zones["zones"])
	require.Len(t, managed["zones"], 1)
	zone := managed["zones"].([]any)[0].(map[string]any)
	assert.Equal(t, "00000000-0000-0000-0000-000000000000", zone["project_id"])
	assert.Equal(t, "hostmaster@example.com", zone["email"])
	assert.Nil(t, ignored)
	assert.EqualValues(t, 600, kept["ttl"])
	assert.Nil(t, unset)
	assert.Equal(t, "not_found", gone["type"])
	assert.Equal(t, "No such FloatingIP RegionOne:"+floatingIP.ID, again["message"])
}

func TestDNSFloatingIPRefusalsWire(t *testing.T) {
	owner, other, _ := newDNSPair(t)
	floatingIP := owner.allocateFloatingIP("")
	const name = `{"ptrdname":"www.example.com."}`

	foreign, _ := other.send(http.MethodPatch, floatingIP.path(), name, http.StatusNotFound)
	region, _ := owner.send(http.MethodPatch, dnsFloatingIPs+"/RegionTwo:"+floatingIP.ID, name, http.StatusForbidden)
	key, _ := owner.send(http.MethodPatch, dnsFloatingIPs+"/"+floatingIP.ID, name, http.StatusBadRequest)
	invalid, _ := owner.send(http.MethodPatch, floatingIP.path(), `{"ptrdname":"www"}`, http.StatusBadRequest)
	address, _ := owner.send(http.MethodPatch, floatingIP.path(), `{"address":"192.0.2.1"}`, http.StatusBadRequest)
	owner.send(http.MethodPost, dnsFloatingIPs, name, http.StatusMethodNotAllowed)
	owner.send(http.MethodGet, "/reverse", "", http.StatusNotFound)

	assert.Equal(t, "not_found", foreign["type"])
	assert.Equal(t, "no_endpoint", region["type"])
	assert.Equal(t, "Floating IP "+floatingIP.ID+" is not in the format of <region>:<uuid>", key["message"])
	assert.Equal(t, "Provided object is not valid. Got a ValueError error with message Domain www does not end with a dot",
		invalid["message"])
	assert.Equal(t, "Provided object does not match schema. Keys ['address'] are not valid for floatingip",
		address["message"])
}

func TestDNSProjectZoneBlocksTheReverseZoneWire(t *testing.T) {
	w := newDNSWire(t)
	floatingIP := w.allocateFloatingIP("")
	zoneName, _ := floatingIP.reverseNames()
	w.createZone(zoneName)

	refused, _ := w.send(http.MethodPatch, floatingIP.path(), `{"ptrdname":"www.example.com."}`, http.StatusConflict)

	assert.Equal(t, "duplicate_zone", refused["type"])
	assert.Equal(t, "Zone already exists, owned by a different tenant", refused["message"])
}

func TestDNSReleasedFloatingIPKeepsItsNameUntilTheCleanupWire(t *testing.T) {
	w := newDNSWire(t)
	released, kept := w.allocateFloatingIP(""), w.allocateFloatingIP("")
	for _, floatingIP := range []dnsFloatingIP{released, kept} {
		w.send(http.MethodPatch, floatingIP.path(), `{"ptrdname":"www.example.com."}`, http.StatusAccepted)
	}
	w.releaseFloatingIP(released)

	w.send(http.MethodGet, released.path(), "", http.StatusOK)
	w.send(http.MethodPatch, released.path(), `{"ptrdname":"mail.example.com."}`, http.StatusNotFound)
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/remove-stale-ptr-records"))
	w.send(http.MethodGet, released.path(), "", http.StatusNotFound)
	w.send(http.MethodGet, kept.path(), "", http.StatusOK)

	// Designate takes an empty answer from Neutron for a failure.
	w.releaseFloatingIP(kept)
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/remove-stale-ptr-records"))
	w.send(http.MethodGet, kept.path(), "", http.StatusOK)
	w.send(http.MethodPatch, kept.path(), `{"ptrdname":null}`, http.StatusAccepted)
}

func TestDNSNextOwnerOfAnAddressReplacesItsNameWire(t *testing.T) {
	owner, other, otherID := newDNSPair(t)
	first := owner.allocateFloatingIP("")
	owner.send(http.MethodPatch, first.path(), `{"ptrdname":"old.example.com."}`, http.StatusAccepted)
	owner.releaseFloatingIP(first)
	second := owner.admin().allocateFloatingIP(
		`,"floating_ip_address":"` + first.Address + `","project_id":"` + otherID + `"`)

	other.send(http.MethodGet, second.path(), "", http.StatusNotFound)
	set, _ := other.send(http.MethodPatch, second.path(), `{"ptrdname":"new.example.com."}`, http.StatusAccepted)
	previous, _ := owner.send(http.MethodGet, dnsFloatingIPs, "", http.StatusOK)
	current, _ := other.send(http.MethodGet, dnsFloatingIPs, "", http.StatusOK)

	require.Equal(t, first.Address, second.Address)
	assert.Equal(t, "UPDATE", set["action"])
	assert.Empty(t, previous["floatingips"])
	require.Len(t, current["floatingips"], 1)
	assert.Equal(t, "new.example.com.", current["floatingips"].([]any)[0].(map[string]any)["ptrdname"])
}

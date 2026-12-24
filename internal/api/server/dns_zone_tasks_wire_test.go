package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dnsDefaultPool = "794ccc2c-d751-44fe-b57f-8894c9f5c842"

func TestDNSAbandonForgetsAZoneAtOnceWire(t *testing.T) {
	w := newDNSWire(t)
	admin := w.admin()
	zone := "/zones/" + w.createZone("example.com.")
	child := "/zones/" + w.createZone("sub.example.com.")
	allProjects := []string{"X-Auth-All-Projects", "true"}
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/hold-changes"))

	refused, _ := w.send(http.MethodPost, zone+"/tasks/abandon", "", http.StatusForbidden)
	parent, _ := admin.send(http.MethodPost, zone+"/tasks/abandon", "", http.StatusBadRequest, allProjects...)
	body, _ := admin.send(http.MethodPost, child+"/tasks/abandon", "", http.StatusNoContent, allProjects...)
	missing, _ := w.send(http.MethodGet, child, "", http.StatusNotFound)
	w.send(http.MethodGet, zone+"/tasks/abandon", "", http.StatusMethodNotAllowed)

	assert.Equal(t, "forbidden", refused["type"])
	assert.Equal(t, "zone_has_sub_zone", parent["type"])
	assert.Nil(t, body)
	assert.Equal(t, "zone_not_found", missing["type"])
}

func TestDNSTransferTaskLeavesASecondaryZoneAloneWire(t *testing.T) {
	w := newDNSWire(t)
	primary := "/zones/" + w.createZone("example.com.")
	created, _ := w.send(http.MethodPost, "/zones",
		`{"name":"example.net.","type":"SECONDARY","masters":["192.0.2.1"]}`, http.StatusAccepted)
	secondary := "/zones/" + created["id"].(string)
	before, _ := w.send(http.MethodGet, secondary, "", http.StatusOK)

	status, _, body := request(t, w.instance, http.MethodPost, dnsPath+secondary+"/tasks/xfr", "",
		map[string]string{"X-Auth-Token": w.token})
	after, _ := w.send(http.MethodGet, secondary, "", http.StatusOK)
	refused, _ := w.send(http.MethodPost, primary+"/tasks/xfr", "", http.StatusBadRequest)
	w.send(http.MethodGet, secondary+"/tasks/xfr", "", http.StatusNotFound)

	assert.Equal(t, http.StatusAccepted, status)
	assert.JSONEq(t, `""`, string(body))
	assert.Equal(t, before, after)
	assert.Equal(t, "Can't XFR a non Secondary zone.", refused["message"])
}

func TestDNSPoolMoveHasNoTargetWire(t *testing.T) {
	w := newDNSWire(t)
	move := "/zones/" + w.createZone("example.com.") + "/tasks/pool_move"
	const other = `{"pool_id":"11111111-2222-3333-4444-555555555555"}`

	w.send(http.MethodPost, move, other, http.StatusForbidden)
	for body, message := range map[string]string{
		`{"pool_id":"` + dnsDefaultPool + `"}`: "Target pool must be different for zone pool move",
		other:                                  "Target pool does not exist",
		`{}`:                                   "No valid pool selected",
		`{"pool_id":null}`:                     "No valid pool selected",
		`{"pool":1}`:                           "Provided object does not match schema. Keys ['pool'] are not valid for zone",
	} {
		refused, _ := w.admin().send(http.MethodPost, move, body, http.StatusBadRequest, "X-Auth-All-Projects", "true")
		assert.Equal(t, message, refused["message"], body)
	}
}

func TestDNSPoolsAreReadByAdministratorsWire(t *testing.T) {
	w := newDNSWire(t)
	admin := w.admin()

	w.send(http.MethodGet, "/pools", "", http.StatusForbidden)
	listed, _ := admin.send(http.MethodGet, "/pools", "", http.StatusOK)
	none, _ := admin.send(http.MethodGet, "/pools?name=other", "", http.StatusOK)
	shown, _ := admin.send(http.MethodGet, "/pools/"+dnsDefaultPool, "", http.StatusOK)
	missing, _ := admin.send(http.MethodGet, "/pools/11111111-2222-3333-4444-555555555555", "", http.StatusNotFound)

	assert.Equal(t, map[string]any{
		"id": dnsDefaultPool, "project_id": nil, "name": "default", "description": nil,
		"attributes": map[string]any{}, "created_at": nil, "updated_at": nil,
		"ns_records": []any{map[string]any{"priority": 1.0, "hostname": "ns1.example.org."}},
		"links":      map[string]any{"self": w.instance.URL + dnsPath + "/pools/" + dnsDefaultPool},
	}, shown)
	assert.Equal(t, []any{shown}, listed["pools"])
	assert.Empty(t, none["pools"])
	assert.Equal(t, "pool_not_found", missing["type"])
}

func TestDNSDeletedImportStillCreatesItsZoneWire(t *testing.T) {
	w := newDNSWire(t)
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/hold-changes"))
	pending, _ := w.importZone(dnsZoneFile)
	importPath := dnsImports + "/" + pending["id"].(string)

	before, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)
	w.send(http.MethodDelete, importPath, "", http.StatusNoContent)
	after, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)
	w.send(http.MethodGet, importPath, "", http.StatusNotFound)

	assert.Empty(t, before["zones"])
	require.Len(t, after["zones"], 1)
	assert.Equal(t, "PENDING", after["zones"].([]any)[0].(map[string]any)["status"])
}

// Designate validates the pool of a new zone, then its scheduler replaces it.
func TestDNSCreateIgnoresThePoolWire(t *testing.T) {
	w := newDNSWire(t)
	create := func(name, pool string, want int) map[string]any {
		body, _ := w.send(http.MethodPost, "/zones",
			`{"name":"`+name+`","email":"admin@example.com","pool_id":`+pool+`}`, want)
		return body
	}
	const prefix = "Provided object is not valid. Got "

	for name, pool := range map[string]string{
		"null.example.": "null", "integer.example.": "7", "digits.example.": `"7"`, "float.example.": "1.5",
		"uuid.example.": `"11111111-2222-3333-4444-555555555555"`,
	} {
		assert.Equal(t, dnsDefaultPool, create(name, pool, http.StatusAccepted)["pool_id"], pool)
	}
	for pool, message := range map[string]string{
		"-1":      "an AttributeError with message 'int' object has no attribute 'replace'",
		`"poolA"`: "a ValueError error with message badly formed hexadecimal UUID string",
	} {
		assert.Equal(t, prefix+message, create("refused.example.", pool, http.StatusBadRequest)["message"], pool)
	}
}

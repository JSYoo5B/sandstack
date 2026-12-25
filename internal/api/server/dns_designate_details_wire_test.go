package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L862-L864
func TestDNSRefusesCatalogZonesWire(t *testing.T) {
	w := newDNSWire(t)

	refused, _ := w.send(http.MethodPost, "/zones", `{"name":"catalog.example.","type":"CATALOG"}`,
		http.StatusForbidden)
	unnamed, _ := w.send(http.MethodPost, "/zones", `{"type":"CATALOG"}`, http.StatusBadRequest)
	listed, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)

	assert.Equal(t, "forbidden", refused["type"])
	assert.Equal(t, "This operation is not allowed for catalog zones.", refused["message"])
	assert.Equal(t, "invalid_object", unnamed["type"])
	assert.Empty(t, listed["zones"])
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L150-L155
func TestDNSFiltersARangeWire(t *testing.T) {
	w := newDNSWire(t)
	for _, name := range []string{"a.example.", "b.example.", "c.example."} {
		w.createZone(name)
	}
	names := func(query url.Values) []string {
		query.Set("sort_key", "name")
		listed, _ := w.send(http.MethodGet, "/zones?"+query.Encode(), "", http.StatusOK)
		found := []string{}
		for _, zone := range listed["zones"].([]any) {
			found = append(found, zone.(map[string]any)["name"].(string))
		}
		return found
	}

	assert.Equal(t, []string{"a.example.", "b.example."},
		names(url.Values{"name": {"BETWEEN a.example. , b.example.,ignored"}}))
	assert.Len(t, names(url.Values{"ttl": {"BETWEEN 3600,3601"}}), 3)
	assert.Empty(t, names(url.Values{"ttl": {"BETWEEN 1,3599"}}))
	for _, malformed := range []string{"BETWEEN", "BETWEEN%20a", "BETWEENa,b"} {
		w.send(http.MethodGet, "/zones?name="+malformed, "", http.StatusInternalServerError)
	}
}

func TestDNSFiltersByALongPatternWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"
	w.send(http.MethodPost, sets, `{"name":"long.example.com.","type":"TXT","records":["\"`+
		strings.Repeat("a", 200)+`\" \"`+strings.Repeat("b", 200)+`\""]}`, http.StatusAccepted)
	count := func(ending string) int {
		pattern := "*" + strings.Repeat("a", 150) + `" "_` + strings.Repeat("b", 149) + ending + "*"
		listed, _ := w.send(http.MethodGet, sets+"?data="+url.QueryEscape(pattern), "", http.StatusOK)
		return len(listed["recordsets"].([]any))
	}

	assert.Equal(t, 1, count(""))
	assert.Equal(t, 0, count("a"))
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/utils.py#L138-L164
func TestDNSTransferRequestNamesItsZoneWire(t *testing.T) {
	w := newDNSWire(t)
	const requests = "/zones/tasks/transfer_requests"
	first, second := w.createZone("a.example."), w.createZone("b.example.")

	missing, _ := w.send(http.MethodPost, requests, `{}`, http.StatusNotFound)
	malformed, _ := w.send(http.MethodPost, requests, `{"zone_id":5}`, http.StatusBadRequest)
	repeated, _ := w.send(http.MethodPost, requests+"?zone_id=a", `{"zone_id":"b"}`, http.StatusBadRequest)
	inBody, _ := w.send(http.MethodPost, requests, `{"zone_id":"`+first+`","description":"x"}`, http.StatusCreated)
	inQuery, _ := w.send(http.MethodPost, requests+"?zone_id="+second, `{}`, http.StatusCreated)

	assert.Equal(t, "not_found", missing["type"])
	assert.NotContains(t, missing, "message")
	assert.Equal(t, "Invalid UUID zone_id: 5", malformed["message"])
	assert.Equal(t, "Invalid UUID zone_id: ['a', 'b']", repeated["message"])
	assert.Equal(t, first, inBody["zone_id"])
	assert.Equal(t, "x", inBody["description"])
	assert.Equal(t, second, inQuery["zone_id"])
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/__init__.py#L985-L994
func TestDNSRecordSetOfACallerWithoutAProjectWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"
	domainAdmin := w
	domainAdmin.token = issueDomainRoleToken(t, w.instance, "dns-domain-admin", adminRoleID)

	created, _ := domainAdmin.send(http.MethodPost, sets,
		`{"name":"www.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted,
		"X-Auth-All-Projects", "true")
	shown, _ := w.send(http.MethodGet, sets+"/"+created["id"].(string), "", http.StatusOK)

	require.Contains(t, created, "project_id")
	assert.Nil(t, created["project_id"])
	require.Contains(t, shown, "project_id")
	assert.Nil(t, shown["project_id"])
}

// Designate gives every record set the name of its zone, the SOA and NS sets it
// makes by itself among them.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L455-L463
func TestDNSManagedRecordSetsNameTheirZoneWire(t *testing.T) {
	w := newDNSWire(t)
	zone := "/zones/" + w.createZone("example.com.")

	ofZone, _ := w.send(http.MethodGet, zone+"/recordsets", "", http.StatusOK)
	everywhere, _ := w.send(http.MethodGet, "/recordsets", "", http.StatusOK)

	for _, listed := range []map[string]any{ofZone, everywhere} {
		sets := listed["recordsets"].([]any)
		require.Len(t, sets, 2)
		for _, item := range sets {
			set := item.(map[string]any)
			shown, _ := w.send(http.MethodGet, zone+"/recordsets/"+set["id"].(string), "", http.StatusOK)
			assert.Equal(t, "example.com.", set["zone_name"], "%s", set["type"])
			assert.Equal(t, "example.com.", shown["zone_name"], "%s", set["type"])
		}
	}
}

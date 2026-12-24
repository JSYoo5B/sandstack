package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/__init__.py#L985-L994
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1654-L1684
func TestDNSRecordSetBelongsToItsCreatorWire(t *testing.T) {
	w := newDNSWire(t)
	admin := dnsWire{t: t, instance: w.instance, token: issueAdminToken(t, w.instance, "").ID}
	zone, _ := w.send(http.MethodGet, "/zones/"+w.createZone("example.com."), "", http.StatusOK)
	adminZone, _ := admin.send(http.MethodGet, "/zones/"+admin.createZone("example.net."), "", http.StatusOK)
	sets := "/zones/" + zone["id"].(string) + "/recordsets"

	created, _ := admin.send(http.MethodPost, sets,
		`{"name":"www.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted,
		"X-Auth-All-Projects", "true")
	inZone, _ := w.send(http.MethodGet, sets+"?type=A", "", http.StatusOK)
	inProject, _ := w.send(http.MethodGet, "/recordsets?type=A", "", http.StatusOK)
	inAdminProject, _ := admin.send(http.MethodGet, "/recordsets?type=A", "", http.StatusOK)

	assert.NotEqual(t, zone["project_id"], adminZone["project_id"])
	assert.Equal(t, adminZone["project_id"], created["project_id"])
	assert.Len(t, inZone["recordsets"], 1)
	assert.Empty(t, inProject["recordsets"])
	assert.Len(t, inAdminProject["recordsets"], 1)
	w.send(http.MethodDelete, sets+"/"+created["id"].(string), "", http.StatusAccepted)
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1034-L1049
func TestDNSZoneTypeFilterNeedsAnAdministratorWire(t *testing.T) {
	w := newDNSWire(t)
	w.createZone("example.com.")
	admin := dnsWire{t: t, instance: w.instance, token: issueAdminToken(t, w.instance, "").ID}

	unfiltered, _ := w.send(http.MethodGet, "/zones?type=SECONDARY", "", http.StatusOK)
	filtered, _ := admin.send(http.MethodGet, "/zones?type=SECONDARY", "", http.StatusOK,
		"X-Auth-All-Projects", "true")

	assert.Len(t, unfiltered["zones"], 1)
	assert.Equal(t, map[string]any{"total_count": 1.0}, unfiltered["metadata"])
	assert.Empty(t, filtered["zones"])
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/storage/sqlalchemy/base.py#L392-L399
func TestDNSEmptyRecordSetPageCountsNothingWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"
	full, _ := w.send(http.MethodGet, sets, "", http.StatusOK)
	items := full["recordsets"].([]any)
	last := items[len(items)-1].(map[string]any)["id"].(string)

	empty, _ := w.send(http.MethodGet, sets+"?marker="+last, "", http.StatusOK)

	assert.Equal(t, map[string]any{"total_count": 2.0}, full["metadata"])
	assert.Empty(t, empty["recordsets"])
	assert.Equal(t, map[string]any{"total_count": 0.0}, empty["metadata"])
}

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/central/service.py#L1580-L1584
func TestDNSManagedRecordSetsNeedQuotaWire(t *testing.T) {
	w := newDNSWire(t)
	zone, _ := w.send(http.MethodGet, "/zones/"+w.createZone("example.com."), "", http.StatusOK)
	admin := dnsWire{t: t, instance: w.instance, token: issueAdminToken(t, w.instance, "").ID}
	admin.send(http.MethodPatch, "/quotas/"+zone["project_id"].(string), `{"zone_recordsets":1}`,
		http.StatusOK, "X-Auth-All-Projects", "true")

	refusal, _ := w.send(http.MethodPost, "/zones",
		`{"name":"example.net.","email":"admin@example.com"}`, http.StatusRequestEntityTooLarge)
	zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)

	assert.Equal(t, "Quota exceeded for zone_recordsets.", refusal["message"])
	assert.Len(t, zones["zones"], 1)
}

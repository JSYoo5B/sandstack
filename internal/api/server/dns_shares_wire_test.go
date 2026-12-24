package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newDNSPair starts a server with two projects. The third value is the ID of
// the second project.
func newDNSPair(t *testing.T) (dnsWire, dnsWire, string) {
	t.Helper()
	owner := newDNSWire(t)
	createControlFixture(t, owner.instance, secondFixtureBody)
	other := dnsWire{t: t, instance: owner.instance, token: authenticateSecond(t, owner.instance).Token()}
	probe, _ := other.send(http.MethodGet, "/zones/"+other.createZone("probe.example."), "", http.StatusOK)
	other.send(http.MethodDelete, "/zones/"+probe["id"].(string), "", http.StatusAccepted)
	return owner, other, probe["project_id"].(string)
}

func (w dnsWire) admin() dnsWire {
	w.t.Helper()
	return dnsWire{t: w.t, instance: w.instance, token: issueAdminToken(w.t, w.instance, "").ID}
}

func TestDNSSharedProjectReadsTheZoneAndOwnsItsRecordSetsWire(t *testing.T) {
	owner, other, otherID := newDNSPair(t)
	zoneID := owner.createZone("example.com.")
	zone, sets := "/zones/"+zoneID, "/zones/"+zoneID+"/recordsets"
	other.send(http.MethodGet, zone, "", http.StatusNotFound)
	ownersSet, _ := owner.send(http.MethodPost, sets,
		`{"name":"www.example.com.","type":"A","records":["192.0.2.1"]}`, http.StatusAccepted)

	share, headers := owner.send(http.MethodPost, zone+"/shares",
		`{"target_project_id":"`+otherID+`"}`, http.StatusCreated)
	shown, _ := other.send(http.MethodGet, zone, "", http.StatusOK)
	listed, _ := other.send(http.MethodGet, "/zones", "", http.StatusOK)
	created, _ := other.send(http.MethodPost, sets,
		`{"name":"app.example.com.","type":"A","records":["192.0.2.2"]}`, http.StatusAccepted)
	inZone, _ := other.send(http.MethodGet, sets+"?type=A", "", http.StatusOK)
	inProject, _ := other.send(http.MethodGet, "/recordsets", "", http.StatusOK)

	assert.Equal(t, map[string]any{
		"id": share["id"], "zone_id": zoneID, "project_id": shown["project_id"], "target_project_id": otherID,
		"created_at": share["created_at"], "updated_at": nil,
		"links": map[string]any{
			"self": owner.instance.URL + dnsPath + zone + "/shares/" + share["id"].(string),
			"zone": owner.instance.URL + dnsPath + zone,
		},
	}, share)
	assert.Empty(t, headers.Get("Location"))
	assert.Equal(t, true, shown["shared"])
	assert.Len(t, listed["zones"], 1)
	assert.Equal(t, map[string]any{"total_count": 0.0}, listed["metadata"])
	assert.Equal(t, otherID, created["project_id"])
	assert.Len(t, inZone["recordsets"], 2)
	assert.Len(t, inProject["recordsets"], 1)

	othersSet, body := sets+"/"+created["id"].(string), `{"records":["192.0.2.3"]}`
	other.send(http.MethodPut, othersSet, body, http.StatusAccepted)
	other.send(http.MethodPut, sets+"/"+ownersSet["id"].(string), body, http.StatusForbidden)
	other.send(http.MethodDelete, sets+"/"+ownersSet["id"].(string), "", http.StatusForbidden)
	other.send(http.MethodPatch, zone, `{"ttl":60}`, http.StatusForbidden)
	other.send(http.MethodDelete, zone, "", http.StatusForbidden)
	other.send(http.MethodGet, zone+"/nameservers", "", http.StatusForbidden)
	other.send(http.MethodPost, zone+"/tasks/export", "", http.StatusForbidden)
	owner.send(http.MethodPut, othersSet, `{"records":["192.0.2.4"]}`, http.StatusAccepted)
}

func TestDNSShareRefusalsWire(t *testing.T) {
	owner, other, otherID := newDNSPair(t)
	zoneID := owner.createZone("example.com.")
	shares := "/zones/" + zoneID + "/shares"
	body := `{"target_project_id":"` + otherID + `"}`
	zone, _ := owner.send(http.MethodGet, "/zones/"+zoneID, "", http.StatusOK)

	other.send(http.MethodPost, shares, body, http.StatusNotFound)
	share, _ := owner.send(http.MethodPost, shares, body, http.StatusCreated)
	duplicate, _ := owner.send(http.MethodPost, shares, body, http.StatusConflict)
	own, _ := owner.send(http.MethodPost, shares,
		`{"target_project_id":"`+zone["project_id"].(string)+`"}`, http.StatusBadRequest)
	unknown, _ := owner.admin().send(http.MethodPost, shares, `{"target_project_id":"nope"}`,
		http.StatusBadRequest, "X-Auth-All-Projects", "true")
	// Keystone does not tell a member whether another project exists.
	owner.send(http.MethodPost, shares, `{"target_project_id":"nope"}`, http.StatusCreated)
	received, _ := other.send(http.MethodGet, shares, "", http.StatusOK)
	other.send(http.MethodGet, shares+"/"+share["id"].(string), "", http.StatusForbidden)
	other.send(http.MethodGet, shares+"?target_project_id=nope", "", http.StatusForbidden)

	assert.Equal(t, "duplicate_shared_zone", duplicate["type"])
	assert.Equal(t, "Cannot share the zone with the zone owner.", own["message"])
	assert.Equal(t, "invalid_project", unknown["type"])
	assert.Equal(t, "nope is not a valid project ID.", unknown["message"])
	assert.Len(t, received["shared_zones"], 1)
	assert.NotContains(t, received, "metadata")
}

func TestDNSSharesEndAfterTheirRecordSetsWire(t *testing.T) {
	owner, other, otherID := newDNSPair(t)
	zone := "/zones/" + owner.createZone("example.com.")
	share, _ := owner.send(http.MethodPost, zone+"/shares", `{"target_project_id":"`+otherID+`"}`, http.StatusCreated)
	set, _ := other.send(http.MethodPost, zone+"/recordsets",
		`{"name":"app.example.com.","type":"A","records":["192.0.2.2"]}`, http.StatusAccepted)
	path := zone + "/shares/" + share["id"].(string)

	occupied, _ := owner.send(http.MethodDelete, path, "", http.StatusBadRequest)
	other.send(http.MethodDelete, zone+"/recordsets/"+set["id"].(string), "", http.StatusAccepted)
	owner.send(http.MethodDelete, path, "", http.StatusNoContent)
	missing, _ := owner.send(http.MethodGet, path, "", http.StatusNotFound)

	assert.Equal(t, "shared_zone_has_recordsets", occupied["type"])
	assert.Equal(t, "shared_zone_not_found", missing["type"])
	other.send(http.MethodGet, zone, "", http.StatusNotFound)
}

func TestDNSSharedZoneNeedsTheDeleteSharesHeaderWire(t *testing.T) {
	owner, _, otherID := newDNSPair(t)
	zone := "/zones/" + owner.createZone("example.com.")
	owner.send(http.MethodPost, zone+"/shares", `{"target_project_id":"`+otherID+`"}`, http.StatusCreated)

	refused, _ := owner.send(http.MethodDelete, zone, "", http.StatusBadRequest)
	deleted, _ := owner.send(http.MethodDelete, zone, "", http.StatusAccepted, "X-Designate-Delete-Shares", "true")

	assert.Equal(t, "zone_is_shared", refused["type"])
	assert.Equal(t, "DELETE", deleted["action"])
	owner.send(http.MethodGet, zone, "", http.StatusNotFound)
	require.NotEmpty(t, owner.createZone("example.com."))
}

func TestDNSContextHeadersWire(t *testing.T) {
	w := newDNSWire(t)
	sets := "/zones/" + w.createZone("example.com.") + "/recordsets"
	doomed := "/zones/" + w.createZone("example.net.")

	hidden, _ := w.send(http.MethodGet, sets, "", http.StatusOK, "OpenStack-DNS-Hide-Counts", "true")
	empty, _ := w.send(http.MethodGet, sets+"?type=TXT", "", http.StatusOK, "OpenStack-DNS-Hide-Counts", "true")
	zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK, "OpenStack-DNS-Hide-Counts", "true")
	w.send(http.MethodDelete, doomed, "", http.StatusForbidden, "X-Designate-Hard-Delete", "true")
	w.admin().send(http.MethodDelete, doomed, "", http.StatusAccepted,
		"X-Designate-Hard-Delete", "true", "X-Auth-All-Projects", "true")

	assert.Equal(t, map[string]any{}, hidden["metadata"])
	assert.Equal(t, map[string]any{"total_count": 0.0}, empty["metadata"])
	assert.Equal(t, map[string]any{"total_count": 2.0}, zones["metadata"])
}

func TestDNSRefusesMethodsBelowAZoneWire(t *testing.T) {
	w := newDNSWire(t)
	zone := "/zones/" + w.createZone("example.com.")

	for name, test := range map[string]struct {
		method, path string
		want         int
	}{
		"post unknown":      {http.MethodPost, zone + "/unknown", http.StatusMethodNotAllowed},
		"put unknown":       {http.MethodPut, zone + "/unknown", http.StatusMethodNotAllowed},
		"get unknown":       {http.MethodGet, zone + "/unknown", http.StatusNotFound},
		"patch unknown":     {http.MethodPatch, zone + "/unknown", http.StatusNotFound},
		"delete unknown":    {http.MethodDelete, zone + "/unknown", http.StatusNotFound},
		"delete recordsets": {http.MethodDelete, zone + "/recordsets", http.StatusMethodNotAllowed},
		"post task":         {http.MethodPost, zone + "/tasks/unknown", http.StatusNotFound},
		"get export task":   {http.MethodGet, zone + "/tasks/export", http.StatusNotFound},
		"put imports":       {http.MethodPut, "/zones/tasks/imports", http.StatusMethodNotAllowed},
		"get other tasks":   {http.MethodGet, "/zones/tasks/unknown", http.StatusNotFound},
		"post other tasks":  {http.MethodPost, "/zones/tasks/unknown", http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			dnsWire{t: t, instance: w.instance, token: w.token}.send(test.method, test.path, "{}", test.want)
		})
	}
}

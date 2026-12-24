package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (w dnsWire) shareZone(zonePath, projectID string) string {
	w.t.Helper()
	share, _ := w.send(http.MethodPost, zonePath+"/shares",
		`{"target_project_id":"`+projectID+`"}`, http.StatusCreated)
	return zonePath + "/shares/" + share["id"].(string)
}

func TestDNSShareDoesNotLetAnAdministratorWriteTheZoneWire(t *testing.T) {
	owner, _, otherID := newDNSPair(t)
	zone := "/zones/" + owner.createZone("example.com.")
	share := owner.shareZone(zone, otherID)
	admin, sudo := owner.admin(), []string{"X-Auth-Sudo-Project-ID", otherID}
	withShares := append([]string{"X-Designate-Delete-Shares", "true"}, sudo...)

	admin.send(http.MethodGet, zone, "", http.StatusOK, sudo...)
	updated, _ := admin.send(http.MethodPatch, zone, `{"ttl":60}`, http.StatusNotFound, sudo...)
	described, _ := admin.send(http.MethodPatch, zone, `{"description":"x"}`, http.StatusNotFound, sudo...)
	unchanged, _ := owner.send(http.MethodGet, zone, "", http.StatusOK)
	shared, _ := admin.send(http.MethodDelete, zone, "", http.StatusBadRequest, sudo...)
	owner.send(http.MethodGet, share, "", http.StatusOK)
	deleted, _ := admin.send(http.MethodDelete, zone, "", http.StatusNotFound, withShares...)
	kept, _ := owner.send(http.MethodGet, zone, "", http.StatusOK)

	assert.Equal(t, "zone_not_found", updated["type"])
	assert.Equal(t, "zone_not_found", described["type"])
	assert.EqualValues(t, 3600, unchanged["ttl"])
	assert.Nil(t, unchanged["description"])
	assert.Equal(t, "zone_is_shared", shared["type"])
	assert.Equal(t, "zone_not_found", deleted["type"])
	assert.Equal(t, "ACTIVE", kept["status"])
	assert.Equal(t, false, kept["shared"])
	admin.send(http.MethodPatch, zone, `{"ttl":60}`, http.StatusAccepted, "X-Auth-All-Projects", "true")
}

// Only a transfer can give the other project a zone below a shared one.
func TestDNSShareEndsAfterTheOtherProjectsSubzoneWire(t *testing.T) {
	owner, other, otherID := newDNSPair(t)
	zone := "/zones/" + owner.createZone("example.com.")
	child := "/zones/" + owner.createZone("sub.example.com.")
	share := owner.shareZone(zone, otherID)
	offer, _ := owner.send(http.MethodPost, child+"/tasks/transfer_requests", "{}", http.StatusCreated)
	other.send(http.MethodPost, "/zones/tasks/transfer_accepts",
		`{"key":"`+offer["key"].(string)+`","zone_transfer_request_id":"`+offer["id"].(string)+`"}`,
		http.StatusCreated)

	occupied, _ := owner.send(http.MethodDelete, share, "", http.StatusBadRequest)
	other.send(http.MethodDelete, child, "", http.StatusAccepted)
	owner.send(http.MethodDelete, share, "", http.StatusNoContent)

	assert.Equal(t, "shared_zone_has_sub_zone", occupied["type"])
	assert.Equal(t, "Please delete all subzones owned by project "+otherID+" before unsharing this zone",
		occupied["message"])
}

func TestDNSImportRefusesAZoneItCannotStoreWire(t *testing.T) {
	w := newDNSWire(t)
	// Each escaped byte is one octet of the name but four characters.
	const escaped = `\001\001\001\001\001\001\001\001\001\001\001\001\001\001\001\001`

	for name, test := range map[string]struct{ file, want string }{
		"contact without a domain": {
			"$ORIGIN example.com.\n@ 60 IN SOA ns1.example.org. root. 1 1 1 1 1\n",
			"An undefined error occurred. substring not found",
		},
		"second SOA record": {
			"$ORIGIN example.com.\n@ 60 IN SOA ns1.example.org. a.example.com. 1 1 1 1 1\n" +
				"sub 60 IN SOA ns1.example.org. a.example.com. 1 1 1 1 1\n",
			"An undefined error occurred. add() has non-origin SOA",
		},
		"long name": {
			"$ORIGIN " + escaped + "." + escaped + "." + escaped + "." + escaped +
				".example.\n@ 60 IN SOA ns1.example.org. a.example.com. 1 1 1 1 1\n",
			"An undefined error occurred. Name too long",
		},
	} {
		t.Run(name, func(t *testing.T) {
			pending, _ := w.importZone(test.file)
			failed, _ := w.send(http.MethodGet, dnsImports+"/"+pending["id"].(string), "", http.StatusOK)
			zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK)

			assert.Equal(t, "ERROR", failed["status"])
			assert.Equal(t, test.want, failed["message"])
			assert.Empty(t, zones["zones"])
		})
	}
}

func TestDNSImportReadsWindowsLineEndingsWire(t *testing.T) {
	w := newDNSWire(t)

	pending, _ := w.importZone(strings.ReplaceAll(dnsZoneFile, "\n", "\r\n"))
	finished, _ := w.send(http.MethodGet, dnsImports+"/"+pending["id"].(string), "", http.StatusOK)
	require.Equal(t, "COMPLETE", finished["status"], "%v", finished["message"])
	sets, _ := w.send(http.MethodGet, "/zones/"+finished["zone_id"].(string)+"/recordsets?type=TXT", "", http.StatusOK)

	require.Len(t, sets["recordsets"], 1)
	assert.Equal(t, []any{`"kept; as is"`}, sets["recordsets"].([]any)[0].(map[string]any)["records"])
}

func TestDNSResetDropsHeldTasksWire(t *testing.T) {
	w := newDNSWire(t)
	require.Equal(t, http.StatusNoContent, w.control(http.MethodPut, "/hold-changes"))
	held, _ := w.importZone(dnsZoneFile)

	status, _, body := request(t, w.instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	finished := w.control(http.MethodPut, "/imports/"+held["id"].(string)+"/complete")
	w.token = w.admin().token
	zones, _ := w.send(http.MethodGet, "/zones", "", http.StatusOK, "X-Auth-All-Projects", "true")

	assert.Equal(t, http.StatusNotFound, finished)
	assert.Empty(t, zones["zones"])
}

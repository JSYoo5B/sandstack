package server_test

import (
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Nova's rebuild controller does not name the share refusal, so the generic
// handling of unsupported features answers it.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L1338-L1370
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L788-L796
func (s *serverSharesSuite) TestRebuildRefusesSharesAsUnsupported() {
	s.putShare(nfsShareID, "")
	id := s.stopped()
	s.attach(id, nfsShareID)

	status, headers, response := s.call(s.admin, http.MethodPost, "/servers/"+id+"/action",
		`{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)

	requireNovaMessage(s.T(), http.StatusBadRequest, "badRequest",
		"Feature not supported with instances that have shares.", status, headers, response)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3876
func TestComputeRebuildChecksTheFlavorTheServerKeeps(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	admin := issueAdminToken(t, instance, "").ID
	createWireFlavor(t, instance, admin, `{"flavor":{"name":"first","id":"reused","ram":512,"vcpus":1,"disk":1}}`)
	created, err := servers.Create(t.Context(), clients.compute, servers.CreateOpts{
		Name: "web", FlavorRef: "reused", ImageRef: fixtureImageID,
	}, nil).Extract()
	require.NoError(t, err)
	waitForServer(t, clients.compute, created.ID, "ACTIVE")
	status, _, body := flavorCall(t, instance, admin, "", http.MethodDelete, "/flavors/reused", "")
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	createWireFlavor(t, instance, admin, `{"flavor":{"name":"second","id":"reused","ram":512,"vcpus":1,"disk":0}}`)

	_, err = servers.Rebuild(t.Context(), clients.compute, created.ID,
		servers.RebuildOpts{ImageRef: fixtureImageID}).Extract()

	assert.NoError(t, err)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L79-L89
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L218-L222
func TestComputeOldAttachmentVersionsRefuseShelvedServersBeforeTheLock(t *testing.T) {
	instance := startServer(t, "")
	member, _ := primaryComputeToken(t, instance)
	server := "/servers/" + fixtureServerID
	collection := server + "/os-volume_attachments"
	attach := `{"volumeAttachment":{"volumeId":"` + fixtureVolumeID + `"}}`
	for _, action := range []string{`{"shelve":null}`, `{"lock":null}`} {
		status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, server+"/action", action)
		require.Equal(t, http.StatusAccepted, status, "%s", body)
	}

	attachStatus, _, attached := computeVersionCall(t, instance, member, "2.19", http.MethodPost, collection, attach)
	detachStatus, _, detached := computeVersionCall(t, instance, member, "2.19", http.MethodDelete,
		collection+"/"+fixtureVolumeID, "")
	lockedStatus, headers, locked := computeVersionCall(t, instance, member, "2.20", http.MethodPost, collection, attach)

	require.Equal(t, http.StatusConflict, attachStatus, "%s", attached)
	assert.JSONEq(t, stateRefusalBody(fixtureServerID, "attach_volume", "vm_state shelved_offloaded"), string(attached))
	require.Equal(t, http.StatusConflict, detachStatus, "%s", detached)
	assert.JSONEq(t, stateRefusalBody(fixtureServerID, "detach_volume", "vm_state shelved_offloaded"), string(detached))
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest", "Instance "+fixtureServerID+" is locked",
		lockedStatus, headers, locked)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L405-L427
func TestComputeDetachHidesAnotherProjectsUnattachedVolume(t *testing.T) {
	w := newCompletedOperationsWire(t)
	foreign := w.asAdmin(http.MethodPost, "/volumes", `{"volume":{"size":1}}`,
		http.StatusAccepted)["volume"].(map[string]any)["id"].(string)
	path := "/servers/" + fixtureServerID + "/os-volume_attachments/" + foreign

	hiddenStatus, hiddenHeaders, hidden := computeVersionCall(t, w.instance, w.token, "2.1", http.MethodDelete, path, "")
	seenStatus, seenHeaders, seen := computeVersionCall(t, w.instance, w.admin, "2.1", http.MethodDelete, path, "")

	requireNovaMessage(t, http.StatusNotFound, "itemNotFound", "Volume "+foreign+" could not be found.",
		hiddenStatus, hiddenHeaders, hidden)
	requireNovaMessage(t, http.StatusNotFound, "itemNotFound",
		"Instance "+fixtureServerID+" is not attached to volume "+foreign, seenStatus, seenHeaders, seen)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5732-L5748
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L809-L815
func TestComputeLiveMigrationNeedsVolumesInUse(t *testing.T) {
	instance := startServer(t, "")
	member, projectID := primaryComputeToken(t, instance)
	admin := computeRoleToken(t, instance, projectID, "admin")
	server := "/servers/" + fixtureServerID
	status, _, body := computeVersionCall(t, instance, member, "2.1", http.MethodPost, server+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, _, body = request(t, instance, http.MethodPost,
		volumePath+"/"+projectID+"/volumes/"+fixtureVolumeID+"/action",
		`{"os-reset_status":{"status":"error"}}`, map[string]string{"X-Auth-Token": admin})
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	_, _, before := computeVersionCall(t, instance, member, "2.1", http.MethodGet, server+"/os-instance-actions", "")

	status, headers, body := computeVersionCall(t, instance, admin, "2.34", http.MethodPost, server+"/action",
		`{"os-migrateLive":{"host":null,"block_migration":"auto"}}`)
	_, _, after := computeVersionCall(t, instance, member, "2.1", http.MethodGet, server+"/os-instance-actions", "")

	requireNovaMessage(t, http.StatusInternalServerError, "computeFault",
		"Unexpected API Error. Please report this at http://bugs.launchpad.net/nova/ and attach the Nova API log if "+
			"possible.\n<class 'nova.exception.InvalidVolume'>", status, headers, body)
	assert.JSONEq(t, string(before), string(after))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L215-L236
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4428-L4435
func TestComputeActionsNeedAHostAfterAStateReset(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	action := "/servers/" + fixtureServerID + "/action"
	for _, body := range []string{`{"shelve":null}`, `{"os-resetState":{"state":"active"}}`} {
		status, _, response := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, action, body)
		require.Equal(t, http.StatusAccepted, status, "%s", response)
	}

	for _, body := range []string{
		`{"os-stop":null}`, `{"os-start":null}`, `{"resize":{"flavorRef":"2"}}`, `{"migrate":null}`,
	} {
		status, headers, response := computeVersionCall(t, instance, admin, "2.1", http.MethodPost, action, body)

		requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
			"Instance "+fixtureServerID+" is not ready", status, headers, response)
	}
	client := newBootClients(t, instance).compute
	err := servers.Stop(t.Context(), client, fixtureServerID).ExtractErr()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusConflict), "%v", err)
}

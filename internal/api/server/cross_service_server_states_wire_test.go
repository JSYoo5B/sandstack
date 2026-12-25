package server_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"time"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const (
	attachVolumeCase    = "attach_volume"
	detachVolumeCase    = "detach_volume"
	attachInterfaceCase = "attach_interface"
	detachInterfaceCase = "detach_interface"
	createImageCase     = "createImage"
	createBackupCase    = "createBackup"
	addTagCase          = "update tag"
	setMetadataCase     = "update metadata"
)

// The cases leave out the refusals that the tests of the single states cover.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3540-L3583
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5350-L5462
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L5620-L5696
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/server_tags.py#L52-L62
func (s *crossServiceSuite) TestChangesOfAServerFollowItsState() {
	everything := []string{
		attachVolumeCase, detachVolumeCase, attachInterfaceCase, detachInterfaceCase,
		createImageCase, createBackupCase, addTagCase, setMetadataCase,
	}
	volumesOnly := []string{attachVolumeCase, detachVolumeCase}
	const reset = `{"os-resetState":{"state":"active"}}`
	for _, test := range []struct {
		status, vmState, enter, leave string
		allowed, refused              []string
	}{
		{
			status: "SHUTOFF", vmState: "stopped", enter: `{"os-stop":null}`, leave: `{"os-start":null}`,
			allowed: everything,
		},
		{
			status: "PAUSED", vmState: "paused", enter: `{"pause":null}`, leave: `{"unpause":null}`,
			allowed: everything,
		},
		{
			status: "SUSPENDED", vmState: "suspended", enter: `{"suspend":null}`, leave: `{"resume":null}`,
			allowed: []string{createImageCase, createBackupCase, addTagCase, setMetadataCase},
		},
		{
			status: "VERIFY_RESIZE", vmState: "resized", enter: `{"resize":{"flavorRef":"2"}}`,
			leave: `{"revertResize":null}`, allowed: volumesOnly,
			refused: []string{
				attachInterfaceCase, detachInterfaceCase, createBackupCase, addTagCase, setMetadataCase,
			},
		},
		{
			status: "RESCUE", vmState: "rescued", enter: `{"rescue":null}`, leave: `{"unrescue":null}`,
			refused: []string{detachVolumeCase, detachInterfaceCase, createBackupCase, addTagCase},
		},
		{
			status: "SOFT_DELETED", vmState: "soft-delete", leave: `{"restore":null}`, allowed: volumesOnly,
			refused: []string{
				attachInterfaceCase, detachInterfaceCase, createImageCase, createBackupCase, addTagCase, setMetadataCase,
			},
		},
		{
			status: "SHELVED_OFFLOADED", vmState: "shelved_offloaded", enter: `{"shelve":null}`,
			leave: `{"unshelve":null}`, allowed: volumesOnly,
			refused: []string{attachInterfaceCase, detachInterfaceCase, createBackupCase, setMetadataCase},
		},
		{
			status: "ERROR", vmState: "error", enter: `{"os-resetState":{"state":"error"}}`, leave: reset,
			refused: everything,
		},
	} {
		s.Run(test.status, func() {
			s.setupReclaimingServer()
			prepareBootNetwork(s.T(), s.clients.network)
			serverID := s.boot(`"networks":` + fixtureNetworkList + `,"imageRef":"` + fixtureImageID + `"`)
			ports := s.devicePorts(serverID)
			s.Require().Len(ports, 1)
			kept := s.attachData(serverID, "kept")
			added := createDataVolume(s.T(), s.instance, s.clients.volume, "added")
			if test.enter == "" {
				status, body := s.call("2.1", http.MethodDelete, "/servers/"+serverID, "")
				s.Require().Equal(http.StatusNoContent, status, "%s", body)
			} else {
				s.changeState(serverID, test.enter)
			}
			s.Require().Equal(test.status, s.state(serverID).Status)

			path := "/servers/" + serverID
			for _, change := range []struct {
				name, method, path, body string
				want                     int
			}{
				{attachVolumeCase, http.MethodPost, path + "/os-volume_attachments",
					`{"volumeAttachment":{"volumeId":"` + added + `"}}`, http.StatusOK},
				{detachVolumeCase, http.MethodDelete, path + "/os-volume_attachments/" + kept, "", http.StatusAccepted},
				{attachInterfaceCase, http.MethodPost, path + "/os-interface",
					`{"interfaceAttachment":{"net_id":"` + fixtureNetworkID + `"}}`, http.StatusOK},
				{detachInterfaceCase, http.MethodDelete, path + "/os-interface/" + ports[0].ID, "", http.StatusAccepted},
				{createImageCase, http.MethodPost, path + "/action",
					`{"createImage":{"name":"image"}}`, http.StatusAccepted},
				{createBackupCase, http.MethodPost, path + "/action",
					`{"createBackup":{"name":"backup","backup_type":"daily","rotation":1}}`, http.StatusAccepted},
				{addTagCase, http.MethodPut, path + "/tags/blue", "", http.StatusCreated},
				{setMetadataCase, http.MethodPost, path + "/metadata", `{"metadata":{"a":"b"}}`, http.StatusOK},
			} {
				allowed := slices.Contains(test.allowed, change.name)
				if !allowed && !slices.Contains(test.refused, change.name) {
					continue
				}

				status, body := s.call("2.26", change.method, change.path, change.body)

				if allowed {
					s.Equal(change.want, status, "%s: %s", change.name, body)
				} else {
					s.Equal(http.StatusConflict, status, "%s: %s", change.name, body)
					s.Contains(string(body),
						"Cannot '"+change.name+"' instance "+serverID+" while it is in vm_state "+test.vmState)
				}
				s.Equal(test.status, s.state(serverID).Status, change.name)
				s.Nil(s.state(serverID).TaskState, change.name)
			}

			s.changeState(serverID, test.leave)

			s.Equal("ACTIVE", s.state(serverID).Status)
			volumes := map[string]string{kept: "in-use", added: "available"}
			if slices.Contains(test.allowed, attachVolumeCase) {
				volumes = map[string]string{kept: "available", added: "in-use"}
			}
			s.Equal(volumes, s.volumes())
			remaining := s.devicePorts(serverID)
			s.Require().Len(remaining, 1)
			s.Equal(slices.Contains(test.allowed, detachInterfaceCase), remaining[0].ID != ports[0].ID)
		})
	}
}

func (s *crossServiceSuite) changeState(serverID, action string) {
	s.T().Helper()
	status, _, body := computeVersionCall(
		s.T(), s.instance, s.admin, "2.1", http.MethodPost, "/servers/"+serverID+"/action", action)
	s.Require().Less(status, http.StatusMultipleChoices, "%s", body)
}

// setupReclaimingServer starts a server that keeps deleted servers for a while.
func (s *crossServiceSuite) setupReclaimingServer() {
	s.T().Helper()
	config := testConfig("")
	config.ReclaimInstanceInterval = time.Hour
	handler, err := server.New(config)
	s.Require().NoError(err)
	s.instance = httptest.NewServer(handler)
	s.T().Cleanup(s.instance.Close)
	s.clients = newBootClients(s.T(), s.instance)
	s.token, s.projectID = primaryComputeToken(s.T(), s.instance)
	s.admin = computeRoleToken(s.T(), s.instance, s.projectID, "admin")
}

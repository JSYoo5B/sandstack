package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/volumeattach"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/trunks"
	"github.com/stretchr/testify/suite"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

type softDeleteSuite struct {
	suite.Suite
	elapsed  atomic.Int64
	instance *httptest.Server
	clients  bootClients
	token    string
	admin    string
}

func TestSoftDeleteSuite(t *testing.T) {
	suite.Run(t, new(softDeleteSuite))
}

func (s *softDeleteSuite) SetupTest() {
	s.elapsed.Store(0)
	started := time.Now()
	config := testConfig("")
	config.ReclaimInstanceInterval = 10 * time.Minute
	handler, err := server.NewWithClock(config, func() time.Time {
		return started.Add(time.Duration(s.elapsed.Load()))
	})
	s.Require().NoError(err)
	s.instance = httptest.NewServer(handler)
	s.T().Cleanup(s.instance.Close)
	s.clients = newBootClients(s.T(), s.instance)
	prepareBootNetwork(s.T(), s.clients.network)
	var projectID string
	s.token, projectID = primaryComputeToken(s.T(), s.instance)
	s.admin = computeRoleToken(s.T(), s.instance, projectID, "admin")
}

func (s *softDeleteSuite) boot() string {
	s.T().Helper()
	created, err := servers.Create(s.T().Context(), s.clients.compute, servers.CreateOpts{
		Name: "web", ImageRef: fixtureImageID, FlavorRef: "1",
		Networks: []servers.Network{{UUID: fixtureNetworkID}},
	}, nil).Extract()
	s.Require().NoError(err)
	waitForServer(s.T(), s.clients.compute, created.ID, "ACTIVE")
	return created.ID
}

func (s *softDeleteSuite) call(token, method, path, body string) (int, []byte) {
	s.T().Helper()
	status, _, response := computeVersionCall(s.T(), s.instance, token, "2.1", method, path, body)
	return status, response
}

func (s *softDeleteSuite) remove(id string) {
	s.T().Helper()
	status, body := s.call(s.token, http.MethodDelete, "/servers/"+id, "")
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
}

func (s *softDeleteSuite) listed(token, query string) map[string]string {
	s.T().Helper()
	status, body := s.call(token, http.MethodGet, "/servers/detail"+query, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var response struct {
		Servers []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"servers"`
	}
	s.Require().NoError(json.Unmarshal(body, &response))
	statuses := map[string]string{}
	for _, listed := range response.Servers {
		statuses[listed.ID] = listed.Status
	}
	return statuses
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3636-L3656
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/deferred_delete.py#L34-L51
func (s *softDeleteSuite) TestRestoreReturnsTheServerWithItsPortAndVolume() {
	id := s.boot()
	ctx := s.T().Context()
	_, err := volumeattach.Create(ctx, s.clients.compute, id, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	s.Require().NoError(err)

	s.remove(id)
	deleted, err := servers.Get(ctx, s.clients.compute, id).Extract()
	s.Require().NoError(err)
	owned := serverPorts(s.T(), s.clients.network, id)
	status, body := s.call(s.admin, http.MethodPost, "/servers/"+id+"/action", `{"restore":null}`)

	s.Equal("SOFT_DELETED", deleted.Status)
	s.Equal("soft-delete", deleted.VmState)
	s.EqualValues(servers.SHUTDOWN, deleted.PowerState)
	s.Require().Len(deleted.AttachedVolumes, 1)
	s.Equal(fixtureVolumeID, deleted.AttachedVolumes[0].ID)
	s.Len(owned, 1)
	s.Equal(http.StatusAccepted, status, "%s", body)
	s.Empty(body)
	restored, err := servers.Get(ctx, s.clients.compute, id).Extract()
	s.Require().NoError(err)
	s.Equal("ACTIVE", restored.Status)

	status, body = s.call(s.admin, http.MethodPost, "/servers/"+id+"/action", `{"restore":null}`)
	s.Equal(http.StatusConflict, status)
	s.JSONEq(`{"conflictingRequest":{"code":409,"message":"Cannot 'restore' instance `+id+
		` while it is in vm_state active"}}`, string(body))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3662-L3681
func (s *softDeleteSuite) TestRestorePowersOnAStoppedServer() {
	id := s.boot()
	status, body := s.call(s.token, http.MethodPost, "/servers/"+id+"/action", `{"os-stop":null}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.remove(id)

	status, body = s.call(s.admin, http.MethodPost, "/servers/"+id+"/action", `{"restore":null}`)

	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	restored, err := servers.Get(s.T().Context(), s.clients.compute, id).Extract()
	s.Require().NoError(err)
	s.Equal("ACTIVE", restored.Status)
	s.EqualValues(servers.RUNNING, restored.PowerState)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/servers.py#L259-L283
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/db/main/api.py#L1739-L1762
func (s *softDeleteSuite) TestListsTreatSoftDeletedServersAsDeleted() {
	id := s.boot()
	s.remove(id)

	for _, test := range []struct {
		query string
		admin bool
		found bool
	}{
		{"", true, false},
		{"?status=SOFT_DELETED", true, false},
		{"?soft_deleted=True", true, true},
		{"?soft_deleted=False", true, true},
		{"?soft_deleted=True", false, false},
		{"?deleted=true", true, true},
		{"?deleted=true&soft_deleted=", true, false},
		{"?deleted=true&status=SOFT_DELETED", true, true},
		{"?status=DELETED", true, false},
		{"?changes-since=2000-01-01T00:00:00Z", false, true},
	} {
		token := s.token
		if test.admin {
			token = s.admin
		}
		statuses := s.listed(token, test.query)
		if !test.found {
			s.NotContains(statuses, id, "query %q, admin %t", test.query, test.admin)
			continue
		}
		s.Equal("SOFT_DELETED", statuses[id], "query %q, admin %t", test.query, test.admin)
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L11132-L11158
func (s *softDeleteSuite) TestReclaimReleasesThePortAndVolume() {
	id := s.boot()
	ctx := s.T().Context()
	_, err := volumeattach.Create(ctx, s.clients.compute, id, volumeattach.CreateOpts{
		VolumeID: fixtureVolumeID,
	}).Extract()
	s.Require().NoError(err)
	s.remove(id)

	s.elapsed.Store(int64(10*time.Minute - time.Second))
	early, _ := s.call(s.token, http.MethodGet, "/servers/"+id, "")
	s.elapsed.Store(int64(11 * time.Minute))
	owned := serverPorts(s.T(), s.clients.network, id)
	late, _ := s.call(s.token, http.MethodGet, "/servers/"+id, "")

	s.Equal(http.StatusOK, early)
	s.Empty(owned)
	s.Equal(http.StatusNotFound, late)
	s.Equal("DELETED", s.listed(s.admin, "?deleted=true")[id])
	attach, body := s.call(s.token, http.MethodPost, "/servers/"+s.boot()+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+fixtureVolumeID+`"}}`)
	s.Equal(http.StatusOK, attach, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3138-L3167
func (s *softDeleteSuite) TestReclaimLeavesAServerWhosePortIsRefusedInError() {
	id := s.boot()
	owned := serverPorts(s.T(), s.clients.network, id)
	s.Require().Len(owned, 1)
	_, err := trunks.Create(s.T().Context(), s.clients.network, trunks.CreateOpts{PortID: owned[0].ID}).Extract()
	s.Require().NoError(err)
	s.remove(id)

	s.elapsed.Store(int64(11 * time.Minute))

	detail, err := servers.Get(s.T().Context(), s.clients.compute, id).Extract()
	s.Require().NoError(err)
	s.Equal("ERROR", detail.Status)
	s.Len(serverPorts(s.T(), s.clients.network, id), 1)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2861-L2867
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2738-L2799
func (s *softDeleteSuite) TestServersDeletedForRealKeepNovasRecordedState() {
	forced, offloaded := s.boot(), s.boot()
	s.remove(forced)
	status, body := s.call(s.admin, http.MethodPost, "/servers/"+forced+"/action", `{"forceDelete":null}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	s.Require().NoError(servers.Shelve(s.T().Context(), s.clients.compute, offloaded).ExtractErr())
	waitForServer(s.T(), s.clients.compute, offloaded, "SHELVED_OFFLOADED")
	s.remove(offloaded)

	for _, id := range []string{forced, offloaded} {
		status, _ := s.call(s.token, http.MethodGet, "/servers/"+id, "")
		s.Equal(http.StatusNotFound, status)
	}
	recorded := s.listed(s.admin, "?deleted=true&soft_deleted=")
	s.Equal("DELETED", recorded[forced])
	s.Equal("SOFT_DELETED", recorded[offloaded])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2612-L2618
func (s *softDeleteSuite) TestDeleteIsIgnoredWhileARefusedSoftDeleteIsPending() {
	id := s.boot()
	owned := serverPorts(s.T(), s.clients.network, id)
	s.Require().Len(owned, 1)
	_, err := trunks.Create(s.T().Context(), s.clients.network, trunks.CreateOpts{PortID: owned[0].ID}).Extract()
	s.Require().NoError(err)
	forceDown := func(down string) {
		status, _, body := computeVersionCall(s.T(), s.instance, s.admin, "2.11", http.MethodPut,
			"/os-services/force-down", `{"host":"sandstack","binary":"nova-compute","forced_down":`+down+`}`)
		s.Require().Equal(http.StatusOK, status, "%s", body)
	}
	forceDown("true")
	status, body := s.call(s.token, http.MethodDelete, "/servers/"+id, "")
	s.Require().Equal(http.StatusInternalServerError, status, "%s", body)
	forceDown("false")

	s.remove(id)

	detail, err := servers.Get(s.T().Context(), s.clients.compute, id).Extract()
	s.Require().NoError(err)
	s.Equal("ACTIVE", detail.Status)
	s.Equal("soft-deleting", detail.TaskState)
}

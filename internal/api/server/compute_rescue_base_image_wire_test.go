package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

const rescueImageBody = `{"name":"base","container_format":"bare","disk_format":"raw"}`

type rescueImageSuite struct {
	suite.Suite
	instance *httptest.Server
	token    string
}

func TestRescueImageSuite(t *testing.T) {
	suite.Run(t, new(rescueImageSuite))
}

func (s *rescueImageSuite) SetupTest() {
	s.instance = startServer(s.T(), "")
	s.token, _ = primaryComputeToken(s.T(), s.instance)
}

func (s *rescueImageSuite) boot(imageID string) string {
	status, _, body := computeVersionCall(s.T(), s.instance, s.token, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","imageRef":"`+imageID+`","flavorRef":"1","networks":"none"}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var id string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &id))
	return id
}

func (s *rescueImageSuite) deleteImage(imageID string) {
	status, _, body := request(s.T(), s.instance, http.MethodDelete, imagesPath+"/"+imageID, "",
		map[string]string{"X-Auth-Token": s.token})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
}

func (s *rescueImageSuite) act(token, serverID, action string) string {
	status, headers, body := computeVersionCall(s.T(), s.instance, token, "2.1", http.MethodPost,
		"/servers/"+serverID+"/action", action)
	s.Require().Less(status, 300, "%s", body)
	return headers.Get("X-Openstack-Request-Id")
}

func (s *rescueImageSuite) control(path string) {
	status, _, body := request(s.T(), s.instance, http.MethodPut, "/_sandstack/compute"+path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)
}

func (s *rescueImageSuite) requireStatus(serverID, expected string) {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.instance, s.token, "2.1", http.MethodGet, "/servers/"+serverID, "")
	s.Require().Equal(http.StatusOK, status, "%s", body)
	server := decodeComputeObject(s.T(), body, "server")
	s.Require().JSONEq(`"`+expected+`"`, string(server["status"]))
	s.Require().JSONEq(`null`, string(server["OS-EXT-STS:task_state"]))
}

func (s *rescueImageSuite) requireMissingImage(serverID, requestID, imageID string) {
	t := s.T()
	t.Helper()
	s.requireStatus(serverID, "ACTIVE")
	admin := issueAdminToken(t, s.instance, "").ID
	message := "Image " + imageID + " could not be found."
	status, _, body := computeVersionCall(t, s.instance, admin, "2.84", http.MethodGet,
		"/servers/"+serverID+"/os-instance-actions/"+requestID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		InstanceAction struct {
			Action  string `json:"action"`
			Message string `json:"message"`
			Events  []struct {
				Event   string `json:"event"`
				Result  string `json:"result"`
				Details string `json:"details"`
			} `json:"events"`
		} `json:"instanceAction"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, "rescue", response.InstanceAction.Action)
	assert.Equal(t, "Error", response.InstanceAction.Message)
	require.Len(t, response.InstanceAction.Events, 1)
	event := response.InstanceAction.Events[0]
	assert.Equal(t, "compute_rescue_instance", event.Event)
	assert.Equal(t, "Error", event.Result)
	assert.Equal(t, message, event.Details)

	s.act(admin, serverID, `{"os-resetState":{"state":"error"}}`)
	status, _, body = computeVersionCall(t, s.instance, s.token, "2.1", http.MethodGet, "/servers/"+serverID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var fault struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, body, "server")["fault"], &fault))
	assert.Equal(t, http.StatusNotFound, fault.Code)
	assert.Equal(t, message, fault.Message)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4864-L4901
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/exception.py#L870-L871
func (s *rescueImageSuite) TestDeletedBaseImageFailsRescue() {
	imageID := uploadPropertyImage(s.T(), s.instance, s.token, rescueImageBody)
	serverID := s.boot(imageID)
	s.deleteImage(imageID)

	requestID := s.act(s.token, serverID, `{"rescue":null}`)

	s.requireMissingImage(serverID, requestID, imageID)
	s.act(s.token, serverID, `{"rescue":{"rescue_image_ref":"`+fixtureImageID+`"}}`)
	s.requireStatus(serverID, "RESCUE")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2166-L2191
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4873-L4884
func (s *rescueImageSuite) TestRescueReadsTheImageASnapshotWasMadeFrom() {
	baseID := uploadPropertyImage(s.T(), s.instance, s.token, rescueImageBody)
	snapshotID := uploadPropertyImage(s.T(), s.instance, s.token,
		`{"name":"snap","container_format":"bare","disk_format":"raw","base_image_ref":"`+baseID+`"}`)
	serverID := s.boot(snapshotID)
	s.deleteImage(baseID)

	requestID := s.act(s.token, serverID, `{"rescue":null}`)

	s.requireMissingImage(serverID, requestID, baseID)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L4890-L4901
func (s *rescueImageSuite) TestRescueImageDeletedWhileHeldFailsRescue() {
	imageID := uploadPropertyImage(s.T(), s.instance, s.token, rescueImageBody)
	serverID := s.boot(fixtureImageID)
	s.control("/hold-actions")
	requestID := s.act(s.token, serverID, `{"rescue":{"rescue_image_ref":"`+imageID+`"}}`)
	s.deleteImage(imageID)

	s.control("/servers/" + serverID + "/complete-action")

	s.requireMissingImage(serverID, requestID, imageID)
}

// Nova's elevated context keeps the caller's token, so Glance still applies
// the caller's visibility.
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/context.py#L239-L253
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L55-L70
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/db/utils.py#L44-L74
func (s *rescueImageSuite) TestHiddenBaseImageFailsRescueForItsCaller() {
	createControlFixture(s.T(), s.instance, secondFixtureBody)
	owner := authenticateSecond(s.T(), s.instance).Token()
	imageID := uploadPropertyImage(s.T(), s.instance, owner,
		`{"name":"base","container_format":"bare","disk_format":"raw","visibility":"community"}`)
	hiddenID, adminID := s.boot(imageID), s.boot(imageID)
	status, _, body := request(s.T(), s.instance, http.MethodPatch, imagesPath+"/"+imageID,
		`[{"op":"replace","path":"/visibility","value":"private"}]`, map[string]string{
			"X-Auth-Token": owner, "Content-Type": "application/openstack-images-v2.1-json-patch",
		})
	s.Require().Equal(http.StatusOK, status, "%s", body)

	requestID := s.act(s.token, hiddenID, `{"rescue":null}`)
	s.act(issueAdminToken(s.T(), s.instance, "").ID, adminID, `{"rescue":null}`)

	s.requireMissingImage(hiddenID, requestID, imageID)
	s.requireStatus(adminID, "RESCUE")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/image/glance.py#L253-L284
// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/v2/images.py#L763-L773
func (s *rescueImageSuite) TestDeactivatedImagesAreFoundForRescue() {
	imageID := uploadPropertyImage(s.T(), s.instance, s.token, rescueImageBody)
	serverID := s.boot(imageID)
	status, _, body := request(s.T(), s.instance, http.MethodPost, imagesPath+"/"+imageID+"/actions/deactivate", "",
		map[string]string{"X-Auth-Token": issueAdminToken(s.T(), s.instance, "").ID})
	s.Require().Equal(http.StatusNoContent, status, "%s", body)

	for _, rescue := range []string{`{"rescue":null}`, `{"rescue":{"rescue_image_ref":"` + imageID + `"}}`} {
		s.act(s.token, serverID, rescue)
		s.requireStatus(serverID, "RESCUE")
		s.act(s.token, serverID, `{"unrescue":null}`)
	}
}

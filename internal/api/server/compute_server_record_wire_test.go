package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type serverRecordSuite struct {
	suite.Suite
	instance    *httptest.Server
	token       string
	userID      string
	userName    string
	projectName string
	roles       string
}

func TestServerRecordSuite(t *testing.T) {
	suite.Run(t, new(serverRecordSuite))
}

func (s *serverRecordSuite) SetupTest() {
	s.instance = startServer(s.T(), "")
	status, headers, body := request(s.T(), s.instance, http.MethodPost, tokensPath, scopedPasswordRequest, nil)
	s.Require().Equal(http.StatusCreated, status, "%s", body)
	var issued struct {
		Token struct {
			User    namedResource   `json:"user"`
			Project namedResource   `json:"project"`
			Roles   []namedResource `json:"roles"`
		} `json:"token"`
	}
	s.Require().NoError(json.Unmarshal(body, &issued))
	s.token = headers.Get("X-Subject-Token")
	s.userID, s.userName, s.projectName = issued.Token.User.ID, issued.Token.User.Name, issued.Token.Project.Name
	names := make([]string, len(issued.Token.Roles))
	for i, role := range issued.Token.Roles {
		names[i] = role.Name
	}
	s.roles = strings.Join(names, ",")
}

func (s *serverRecordSuite) boot(server string) string {
	s.T().Helper()
	status, _, body := computeVersionCall(s.T(), s.instance, s.token, "2.37", http.MethodPost, "/servers",
		`{"server":{"name":"guest","flavorRef":"1","networks":"none",`+server+`}}`)
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	var id string
	s.Require().NoError(json.Unmarshal(decodeComputeObject(s.T(), body, "server")["id"], &id))
	return id
}

func (s *serverRecordSuite) act(token, serverID, action string) string {
	s.T().Helper()
	status, headers, body := computeVersionCall(s.T(), s.instance, token, "2.1", http.MethodPost,
		"/servers/"+serverID+"/action", action)
	s.Require().Less(status, 300, "%s", body)
	return path.Base(headers.Get("Location"))
}

func (s *serverRecordSuite) image(token, imageID string) map[string]any {
	s.T().Helper()
	status, _, body := request(s.T(), s.instance, http.MethodGet, imagesPath+"/"+imageID, "",
		map[string]string{"X-Auth-Token": token})
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var image map[string]any
	s.Require().NoError(json.Unmarshal(body, &image))
	return image
}

func (s *serverRecordSuite) assertOwner(image map[string]any) {
	s.T().Helper()
	s.Equal(s.userName, image["owner_user_name"])
	s.Equal(s.projectName, image["owner_project_name"])
	s.Equal(s.roles, image["boot_roles"])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2182-L2196
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L2661-L2664
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/utils.py#L550-L576
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1286-L1335
func (s *serverRecordSuite) TestImagesNameTheBootUserProjectAndRoles() {
	imageServer := `"imageRef":"` + fixtureImageID + `"`
	tests := []struct {
		name   string
		server string
		action string
	}{
		{"snapshot", imageServer, `{"createImage":{"name":"copy"}}`},
		{"backup", imageServer, `{"createBackup":{"name":"copy","backup_type":"daily","rotation":1}}`},
		{"volume-backed snapshot", `"block_device_mapping_v2":[{"boot_index":0,"uuid":"` + fixtureImageID +
			`","source_type":"image","destination_type":"volume","volume_size":1}]`, `{"createImage":{"name":"copy"}}`},
	}
	for _, test := range tests {
		s.Run(test.name, func() {
			serverID := s.boot(test.server)

			imageID := s.act(s.token, serverID, test.action)

			s.assertOwner(s.image(s.token, imageID))
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L4711-L4725
func (s *serverRecordSuite) TestShelvedImageNamesTheBootUser() {
	serverID := s.boot(`"imageRef":"` + fixtureImageID + `"`)

	s.act(s.token, serverID, `{"shelve":null}`)

	status, _, body := request(s.T(), s.instance, http.MethodGet, imagesPath+"?name=guest-shelved", "",
		map[string]string{"X-Auth-Token": s.token})
	s.Require().Equal(http.StatusOK, status, "%s", body)
	var listed struct {
		Images []map[string]any `json:"images"`
	}
	s.Require().NoError(json.Unmarshal(body, &listed))
	s.Require().Len(listed.Images, 1)
	s.assertOwner(listed.Images[0])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1303-L1332
func (s *serverRecordSuite) TestOwnerNamesStayThoseOfTheBootRequest() {
	admin := issueAdminToken(s.T(), s.instance, "").ID
	serverID := s.boot(`"imageRef":"` + fixtureImageID + `"`)
	s.act(s.token, serverID, `{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)
	status, body := keystoneRequest(s.T(), s.instance, admin, http.MethodPatch, "/users/"+s.userID,
		`{"user":{"name":"renamed"}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)

	imageID := s.act(admin, serverID, `{"createImage":{"name":"copy"}}`)

	image := s.image(admin, imageID)
	s.assertOwner(image)
	s.NotEqual(s.userID, image["user_id"])
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/utils.py#L1332-L1333
func (s *serverRecordSuite) TestRequestMetadataOverridesTheOwnerNames() {
	serverID := s.boot(`"imageRef":"` + fixtureImageID + `"`)

	imageID := s.act(s.token, serverID, `{"createImage":{"name":"copy","metadata":{"owner_user_name":"other"}}}`)

	image := s.image(s.token, imageID)
	s.Equal("other", image["owner_user_name"])
	s.Equal(s.projectName, image["owner_project_name"])
}

func (s *serverRecordSuite) replaceFlavor(diskGiB string) {
	s.T().Helper()
	admin := issueAdminToken(s.T(), s.instance, "").ID
	status, _, body := computeVersionCall(s.T(), s.instance, admin, "2.1", http.MethodDelete, "/flavors/1", "")
	s.Require().Equal(http.StatusAccepted, status, "%s", body)
	status, _, body = computeVersionCall(s.T(), s.instance, admin, "2.1", http.MethodPost, "/flavors",
		`{"flavor":{"id":"1","name":"replacement","ram":8192,"vcpus":1,"disk":`+diskGiB+`}}`)
	s.Require().Equal(http.StatusOK, status, "%s", body)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L2163
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3938-L3942
func (s *serverRecordSuite) TestRebuildChecksTheFlavorTheServerKeeps() {
	imageID := uploadPropertyImage(s.T(), s.instance, s.token,
		`{"name":"large","container_format":"bare","disk_format":"raw","min_disk":3}`)
	serverID := s.boot(`"imageRef":"` + fixtureImageID + `"`)
	s.replaceFlavor("5")

	status, _, body := computeVersionCall(s.T(), s.instance, s.token, "2.1", http.MethodPost,
		"/servers/"+serverID+"/action", `{"rebuild":{"imageRef":"`+imageID+`"}}`)

	s.Equal(http.StatusBadRequest, status, "%s", body)
	s.JSONEq(`{"badRequest":{"code":400,"message":"Flavor's disk is smaller than the minimum size specified in `+
		`image metadata. Flavor disk is 1073741824 bytes, minimum size is 3221225472 bytes."}}`, string(body))
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L3950-L3972
func (s *serverRecordSuite) TestSnapshotAfterRebuildUsesTheFlavorTheServerKeeps() {
	serverID := s.boot(`"imageRef":"` + fixtureImageID + `"`)
	s.replaceFlavor("5")
	s.act(s.token, serverID, `{"rebuild":{"imageRef":"`+fixtureImageID+`"}}`)

	imageID := s.act(s.token, serverID, `{"createImage":{"name":"copy"}}`)

	s.InDelta(1, s.image(s.token, imageID)["min_disk"], 0)
}

func (s *serverRecordSuite) TestSnapshotOfSeedServerUsesTheFlavorTheServerKeeps() {
	s.replaceFlavor("5")

	imageID := s.act(s.token, fixtureServerID, `{"createImage":{"name":"copy"}}`)

	image := s.image(s.token, imageID)
	s.InDelta(1, image["min_disk"], 0)
	s.assertOwner(image)
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/manager.py#L3340-L3368
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/compute/volume_attachments.py#L394-L428
func (s *serverRecordSuite) TestFailedBuildKeepsTheRootVolumeItDoesNotDelete() {
	for _, test := range []struct {
		name     string
		remove   string
		retained bool
	}{
		{"kept", "false", true},
		{"deleted", "true", false},
	} {
		s.Run(test.name, func() {
			serverID := s.boot(`"block_device_mapping_v2":[{"boot_index":0,"uuid":"` + fixtureImageID +
				`","source_type":"image","destination_type":"volume","volume_size":1,"delete_on_termination":` +
				test.remove + `},{"boot_index":1,"image_id":"` + fixtureImageID +
				`","source_type":"blank","destination_type":"volume"}]`)
			status, _, body := computeVersionCall(s.T(), s.instance, s.token, "2.3", http.MethodGet,
				"/servers/"+serverID, "")
			s.Require().Equal(http.StatusOK, status, "%s", body)
			server := decodeComputeObject(s.T(), body, "server")
			s.Require().JSONEq(`"ERROR"`, string(server["status"]))
			var attached []struct {
				ID                  string `json:"id"`
				DeleteOnTermination bool   `json:"delete_on_termination"`
			}
			s.Require().NoError(json.Unmarshal(server["os-extended-volumes:volumes_attached"], &attached))
			if !test.retained {
				s.Empty(attached)
				return
			}
			s.Require().Len(attached, 1)
			s.False(attached[0].DeleteOnTermination)

			status, _, body = computeVersionCall(s.T(), s.instance, s.token, "2.1", http.MethodDelete,
				"/servers/"+serverID+"/os-volume_attachments/"+attached[0].ID, "")

			s.Equal(http.StatusBadRequest, status, "%s", body)
			s.JSONEq(`{"badRequest":{"code":400,"message":"Cannot detach a root device volume"}}`, string(body))
		})
	}
}

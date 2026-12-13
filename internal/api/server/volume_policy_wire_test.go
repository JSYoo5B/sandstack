package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type volumePolicyWireFixture struct {
	instance     *httptest.Server
	project      string
	adminProject string
	owner        map[string]string
	reader       map[string]string
	admin        map[string]string
}

func newVolumePolicyWireFixture(t *testing.T) volumePolicyWireFixture {
	t.Helper()
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumeProjectID(t, provider)
	admin := issueAdminToken(t, instance, "")
	require.NotNil(t, admin.Project)
	user := createGrantUser(t, instance, admin.ID, "volume-policy-reader", "default")
	status, data := keystoneRequest(t, instance, admin.ID, http.MethodPut,
		"/projects/"+project+"/users/"+user+"/roles/"+readerRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, readerToken, data := scopedUserToken(t, instance, user, fmt.Sprintf(`{"project":{"id":%q}}`, project))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	require.Contains(t, string(data), `"name":"reader"`)
	require.NotContains(t, string(data), `"name":"member"`)
	return volumePolicyWireFixture{
		instance:     instance,
		project:      project,
		adminProject: admin.Project.ID,
		owner:        map[string]string{"X-Auth-Token": provider.Token()},
		reader:       map[string]string{"X-Auth-Token": readerToken},
		admin:        map[string]string{"X-Auth-Token": admin.ID},
	}
}

func (f volumePolicyWireFixture) send(
	t *testing.T, method, path, body string, headers map[string]string, want int,
) []byte {
	t.Helper()
	status, responseHeaders, data := request(t, f.instance, method, path, body, headers)
	require.Equal(t, want, status, "%s", data)
	if len(data) > 0 {
		requireJSON(t, responseHeaders)
	}
	return data
}

func assertCinderPolicyRefusal(t *testing.T, body []byte, rule string) {
	t.Helper()
	assert.JSONEq(t, fmt.Sprintf(`{"forbidden":{"code":403,"message":%q}}`, policyRefusal(rule)), string(body))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/base.py#L150-L174
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/exception.py#L164-L165
func TestVolumeReaderOnlyTokenIsRefusedWritesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	volume := projectPath + "/volumes/" + fixtureVolumeID
	baseline := f.send(t, http.MethodGet, volume, "", f.owner, http.StatusOK)

	for _, test := range []struct {
		name, method, path, body, rule string
	}{
		{"create volume", http.MethodPost, projectPath + "/volumes", `{"volume":{"size":1}}`, "volume:create"},
		{"update volume", http.MethodPut, volume, `{"volume":{"name":"renamed"}}`, "volume:update"},
		{"delete volume", http.MethodDelete, volume, "", "volume:delete"},
		{"extend volume", http.MethodPost, volume + "/action", `{"os-extend":{"new_size":2}}`, "volume:extend"},
		{"set bootable", http.MethodPost, volume + "/action", `{"os-set_bootable":{"bootable":true}}`,
			"volume:update"},
		{"create metadata", http.MethodPost, volume + "/metadata", `{"metadata":{"k":"v"}}`,
			"volume:create_volume_metadata"},
		{"replace metadata", http.MethodPut, volume + "/metadata", `{"metadata":{"k":"v"}}`,
			"volume:update_volume_metadata"},
		{"create snapshot", http.MethodPost, projectPath + "/snapshots",
			fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, fixtureVolumeID), "volume:create_snapshot"},
		{"create backup", http.MethodPost, projectPath + "/backups",
			fmt.Sprintf(`{"backup":{"volume_id":%q}}`, fixtureVolumeID), "backup:create"},
		{"create transfer", http.MethodPost, projectPath + "/os-volume-transfer",
			fmt.Sprintf(`{"transfer":{"volume_id":%q}}`, fixtureVolumeID), "volume:create_transfer"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, test.method, test.path, test.body, f.reader, http.StatusForbidden)

			assertCinderPolicyRefusal(t, body, test.rule)
			assert.JSONEq(t, string(baseline), string(f.send(t, http.MethodGet, volume, "", f.owner, http.StatusOK)))
		})
	}
}

func TestVolumeReaderOnlyTokenKeepsReadsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := "/volumes/" + fixtureVolumeID

	for _, path := range []string{
		"/volumes", "/volumes/detail", volume, volume + "/metadata", "/snapshots/detail", "/backups/detail",
		"/os-volume-transfer", "/types", "/os-quota-sets/" + f.project,
	} {
		t.Run(path, func(t *testing.T) {
			f.send(t, http.MethodGet, volumePath+"/"+f.project+path, "", f.reader, http.StatusOK)
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L68-L95
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L417-L423
func TestVolumeLookupAndValidationPrecedeReaderPolicyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	unknown := projectPath + "/volumes/" + unknownVolumeID

	missing := f.send(t, http.MethodDelete, unknown, "", f.reader, http.StatusNotFound)
	missingAction := f.send(t, http.MethodPost, unknown+"/action", `{"os-extend":{"new_size":2}}`,
		f.reader, http.StatusNotFound)
	invalid := f.send(t, http.MethodPost, projectPath+"/volumes", `{"volume":{"size":"x"}}`,
		f.reader, http.StatusBadRequest)
	missingSnapshot := f.send(t, http.MethodPost, projectPath+"/volumes",
		fmt.Sprintf(`{"volume":{"size":1,"snapshot_id":%q}}`, unknownVolumeID), f.reader, http.StatusNotFound)

	want := fmt.Sprintf(`{"itemNotFound":{"code":404,"message":"Volume %s could not be found."}}`, unknownVolumeID)
	assert.JSONEq(t, want, string(missing))
	assert.JSONEq(t, want, string(missingAction))
	assert.Contains(t, string(invalid), `"badRequest"`)
	assert.JSONEq(t, fmt.Sprintf(`{"itemNotFound":{"code":404,"message":"Snapshot %s could not be found."}}`,
		unknownVolumeID), string(missingSnapshot))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/base.py#L150-L174
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L598-L606
func TestVolumeAdminReachesAnotherProjectsVolumeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	require.NotEqual(t, f.project, f.adminProject)
	adminPath := volumePath + "/" + f.adminProject
	foreign := adminPath + "/volumes/" + fixtureVolumeID

	shown := f.send(t, http.MethodGet, foreign, "", f.admin, http.StatusOK)
	updated := f.send(t, http.MethodPut, foreign, `{"volume":{"name":"admin-renamed"}}`, f.admin, http.StatusOK)
	metadata := f.send(t, http.MethodPost, foreign+"/metadata", `{"metadata":{"by":"admin"}}`, f.admin, http.StatusOK)
	listed := f.send(t, http.MethodGet, adminPath+"/volumes", "", f.admin, http.StatusOK)
	quotas := f.send(t, http.MethodGet, adminPath+"/os-quota-sets/"+f.project, "", f.admin, http.StatusOK)
	owned := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/volumes/"+fixtureVolumeID, "", f.owner, http.StatusOK)

	var view struct {
		Volume struct {
			ID       string            `json:"id"`
			Name     string            `json:"name"`
			Metadata map[string]string `json:"metadata"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(shown, &view))
	assert.Equal(t, fixtureVolumeID, view.Volume.ID)
	require.NoError(t, json.Unmarshal(updated, &view))
	assert.Equal(t, "admin-renamed", view.Volume.Name)
	assert.JSONEq(t, `{"metadata":{"by":"admin"}}`, string(metadata))
	assert.JSONEq(t, `{"volumes":[]}`, string(listed))
	assert.Contains(t, string(quotas), fmt.Sprintf(`"id":%q`, f.project))
	require.NoError(t, json.Unmarshal(owned, &view))
	assert.Equal(t, "admin-renamed", view.Volume.Name)
	assert.Equal(t, map[string]string{"by": "admin"}, view.Volume.Metadata)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L69-L79
func TestVolumeQuotaShowFollowsTargetProjectPolicyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)

	body := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/os-quota-sets/"+f.adminProject, "",
		f.reader, http.StatusForbidden)

	assertCinderPolicyRefusal(t, body, "volume_extension:quotas:show")
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_actions.py#L205-L253
func TestVolumeAdminPassesPublicUploadPolicyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.adminProject + "/volumes"
	var created struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodPost, collection, `{"volume":{"size":1}}`, f.admin, http.StatusAccepted), &created))
	status, _, data := request(t, f.instance, http.MethodPut,
		"/_sandstack/volume/volumes/"+created.Volume.ID+"/complete-create", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	headers := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.1"}

	body := f.send(t, http.MethodPost, collection+"/"+created.Volume.ID+"/action",
		`{"os-volume_upload_image":{"image_name":"public-upload","visibility":"public"}}`, headers, http.StatusAccepted)

	var uploaded struct {
		Upload struct {
			Visibility string `json:"visibility"`
		} `json:"os-volume_upload_image"`
	}
	require.NoError(t, json.Unmarshal(body, &uploaded))
	assert.Equal(t, "public", uploaded.Upload.Visibility)
}

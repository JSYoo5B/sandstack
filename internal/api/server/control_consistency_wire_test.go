package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f volumePolicyWireFixture) control(t *testing.T, method, path string) (int, string) {
	t.Helper()
	status, _, body := request(t, f.instance, method, "/_sandstack"+path, "", adminHeaders)
	return status, string(body)
}

func TestTopologyReadLeavesServerDetailFailurePendingWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	token := f.owner["X-Auth-Token"]
	server := "/servers/" + fixtureServerID
	status, body := f.control(t, http.MethodPut, "/compute"+server+"/unavailable-detail")
	require.Equal(t, http.StatusNoContent, status, body)

	topologyStatus, _, topology := computeVersionCall(
		t, f.instance, token, "2.78", http.MethodGet, server+"/topology", "")
	detailStatus, _, detail := computeVersionCall(t, f.instance, token, "2.78", http.MethodGet, server, "")

	assert.Equal(t, http.StatusOK, topologyStatus, "%s", topology)
	assert.Equal(t, http.StatusServiceUnavailable, detailStatus, "%s", detail)
}

func TestRefusedDetailReadsLeaveFailuresPendingWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	owner := f.owner["X-Auth-Token"]
	projectPath := volumePath + "/" + f.project
	roleStatus, role := keystoneRequest(t, f.instance, f.admin["X-Auth-Token"], http.MethodPost, "/roles",
		`{"role":{"name":"nobody"}}`)
	require.Equal(t, http.StatusCreated, roleStatus, "%s", role)
	nobody := map[string]string{"X-Auth-Token": computeRoleToken(t, f.instance, f.project, "nobody")}
	var created struct {
		Snapshot struct {
			ID string `json:"id"`
		} `json:"snapshot"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, projectPath+"/snapshots",
		`{"snapshot":{"volume_id":"`+fixtureVolumeID+`"}}`, f.owner, http.StatusAccepted), &created))
	floatingIP := createPolicyNetworkResource(t, f.instance, floatingIPsPath,
		fmt.Sprintf(`{"floatingip":{"floating_network_id":%q}}`, externalNetworkID), owner)

	for _, test := range []struct {
		name, control, path string
		refusal             int
	}{
		{"volume", "/volume/volumes/" + fixtureVolumeID, projectPath + "/volumes/" + fixtureVolumeID,
			http.StatusNotFound},
		{"snapshot", "/volume/snapshots/" + created.Snapshot.ID, projectPath + "/snapshots/" + created.Snapshot.ID,
			http.StatusForbidden},
		{"network", "/network/networks/" + fixtureNetworkID, networksPath + "/" + fixtureNetworkID,
			http.StatusNotFound},
		{"floating IP", "/network/floatingips/" + floatingIP, floatingIPsPath + "/" + floatingIP,
			http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, body := f.control(t, http.MethodPut, test.control+"/unavailable-detail")
			require.Equal(t, http.StatusNoContent, status, body)

			f.send(t, http.MethodGet, test.path, "", nobody, test.refusal)
			f.send(t, http.MethodGet, test.path, "", f.owner, http.StatusServiceUnavailable)
			f.send(t, http.MethodGet, test.path, "", f.owner, http.StatusOK)
		})
	}
}

func TestVolumeFaultControlRefusesOperationsInProgressWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	volume := "/volumes/" + fixtureVolumeID
	fault := "/volume" + volume + "/fault"

	for state, want := range map[string]int{
		"reserved": http.StatusConflict, "maintenance": http.StatusConflict, "downloading": http.StatusConflict,
		"uploading": http.StatusConflict, "retyping": http.StatusConflict, "deleting": http.StatusConflict,
		"extending": http.StatusConflict, "error_restoring": http.StatusNoContent,
		"error_extending": http.StatusNoContent,
	} {
		t.Run(state, func(t *testing.T) {
			f.adminRequest(t, http.MethodPost, volume+"/action",
				`{"os-reset_status":{"status":"`+state+`"}}`, http.StatusAccepted)

			status, body := f.control(t, http.MethodPut, fault)
			shown := f.send(t, http.MethodGet, volumePath+"/"+f.project+volume, "", f.owner, http.StatusOK)

			assert.Equal(t, want, status, body)
			assert.Contains(t, string(shown), `"status":"`+state+`"`)
		})
	}
}

func TestManagedVolumeOverQuotaCompletionConflictsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	var managed struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.adminRequest(t, http.MethodPost, "/os-volume-manage",
		`{"volume":{"host":"sandstack@sandstack","ref":{"source-name":"lv"}}}`, http.StatusAccepted), &managed))
	f.adminRequest(t, http.MethodPut, "/os-quota-sets/"+f.adminProject,
		`{"quota_set":{"gigabytes":0}}`, http.StatusOK)

	status, body := f.control(t, http.MethodPut, "/volume/volumes/"+managed.Volume.ID+"/complete-create")

	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "Volume creation cannot be completed in its current state\n", body)
	shown := f.adminRequest(t, http.MethodGet, "/volumes/"+managed.Volume.ID, "", http.StatusOK)
	assert.Contains(t, string(shown), `"status":"error"`)
}

func TestControlsRefuseUndocumentedBodiesWire(t *testing.T) {
	instance := startServer(t, "")
	const share = "/_sandstack/shares/0b6f6a51-6c4e-4f43-9f0a-1f2a3b4c5d01"

	for _, test := range []struct {
		method, path, body string
	}{
		{http.MethodPost, adminTokenControlPath, `null`},
		{http.MethodPost, adminTokenControlPath, `{}`},
		{http.MethodPost, adminTokenControlPath, `{"scope":null}`},
		{http.MethodPut, share, `null`},
		{http.MethodPut, share, `{}}`},
		{http.MethodPut, share, `{}]`},
		{http.MethodPut, share, `{}{}`},
	} {
		status, _, body := request(t, instance, test.method, test.path, test.body, adminHeaders)
		assert.Equal(t, http.StatusBadRequest, status, "%s %s: %s", test.path, test.body, body)
	}
	missing, _, _ := request(t, instance, http.MethodGet, share, "", adminHeaders)
	created, _, body := request(t, instance, http.MethodPut, share, " {}\n", adminHeaders)
	shown, headers, _ := request(t, instance, http.MethodGet, share, "", adminHeaders)

	assert.Equal(t, http.StatusNotFound, missing)
	assert.Equal(t, http.StatusNoContent, created, "%s", body)
	assert.Equal(t, http.StatusOK, shown)
	assert.Equal(t, "no-store", headers.Get("Cache-Control"))
}

func TestVolumeSummaryListConsumesListFailureWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	list := volumePath + "/" + f.project + "/volumes"
	status, body := f.control(t, http.MethodPut, "/volume/projects/"+f.project+"/unavailable-list")
	require.Equal(t, http.StatusNoContent, status, body)

	f.send(t, http.MethodGet, list, "", f.owner, http.StatusServiceUnavailable)
	f.send(t, http.MethodGet, list+"/detail", "", f.owner, http.StatusOK)
}

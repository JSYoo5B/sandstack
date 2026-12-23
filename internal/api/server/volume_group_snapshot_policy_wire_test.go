package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1073-L1115
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py#L844-L881
func TestVolumeGroupSnapshotChecksEveryVolumePolicyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	admin := issueAdminToken(t, f.instance, "")
	user := createGrantUser(t, f.instance, admin.ID, "volume-group-member", "default")
	status, data := keystoneRequest(t, f.instance, admin.ID, http.MethodPut,
		"/projects/"+f.project+"/users/"+user+"/roles/"+memberRoleID, "")
	require.Equal(t, http.StatusNoContent, status, "%s", data)
	status, token, data := scopedUserToken(t, f.instance, user, fmt.Sprintf(`{"project":{"id":%q}}`, f.project))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	member := map[string]string{"X-Auth-Token": token}
	v3 := func(headers map[string]string) map[string]string {
		return map[string]string{"X-Auth-Token": headers["X-Auth-Token"], "OpenStack-API-Version": "volume 3.14"}
	}
	var created struct {
		GroupType struct {
			ID string `json:"id"`
		} `json:"group_type"`
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/group_types",
		`{"group_type":{"name":"policy-groups"}}`, v3(f.admin), http.StatusAccepted), &created))
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, projectPath+"/groups",
		fmt.Sprintf(`{"group":{"group_type":%q,"volume_types":["__DEFAULT__"]}}`, created.GroupType.ID),
		v3(f.owner), http.StatusAccepted), &created))
	group := created.Group.ID
	var volume struct {
		Volume struct {
			ID string `json:"id"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, projectPath+"/volumes",
		fmt.Sprintf(`{"volume":{"size":1,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group),
		v3(f.owner), http.StatusAccepted), &volume))
	f.send(t, http.MethodPut, volumeCompleteCreatePath(volume.Volume.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken}, http.StatusNoContent)
	var transfer struct {
		Transfer struct {
			ID      string `json:"id"`
			AuthKey string `json:"auth_key"`
		} `json:"transfer"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, projectPath+"/os-volume-transfer",
		fmt.Sprintf(`{"transfer":{"volume_id":%q}}`, volume.Volume.ID), f.owner, http.StatusAccepted), &transfer))
	f.send(t, http.MethodPost,
		volumePath+"/"+f.adminProject+"/os-volume-transfer/"+transfer.Transfer.ID+"/accept",
		fmt.Sprintf(`{"accept":{"auth_key":%q}}`, transfer.Transfer.AuthKey), f.admin, http.StatusAccepted)
	body := fmt.Sprintf(`{"group_snapshot":{"group_id":%q}}`, group)

	refused := f.send(t, http.MethodPost, projectPath+"/group_snapshots", body, v3(member), http.StatusForbidden)
	groupSnapshots := f.send(t, http.MethodGet, projectPath+"/group_snapshots", "", v3(member), http.StatusOK)
	snapshots := f.send(t, http.MethodGet, projectPath+"/snapshots", "", member, http.StatusOK)

	assertCinderPolicyRefusal(t, refused, "volume:create_snapshot")
	assert.JSONEq(t, `{"group_snapshots":[]}`, string(groupSnapshots))
	assert.JSONEq(t, `{"snapshots":[]}`, string(snapshots))
}

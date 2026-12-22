package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type genericGroupWire struct {
	f volumePolicyWireFixture
}

func (w genericGroupWire) member(t *testing.T, method, path, body string, want int) []byte {
	t.Helper()
	return w.f.send(t, method, volumePath+"/"+w.f.project+path, body, map[string]string{
		"X-Auth-Token": w.f.owner["X-Auth-Token"], "OpenStack-API-Version": "volume 3.64",
	}, want)
}

func (w genericGroupWire) admin(t *testing.T, method, path, body string, want int) []byte {
	t.Helper()
	return w.f.send(t, method, volumePath+"/"+w.f.adminProject+path, body, map[string]string{
		"X-Auth-Token": w.f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.64",
	}, want)
}

func createdResourceID(t *testing.T, key string, data []byte) string {
	t.Helper()
	var envelope map[string]struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(data, &envelope))
	require.NotEmpty(t, envelope[key].ID, "%s", data)
	return envelope[key].ID
}

func (w genericGroupWire) groupType(t *testing.T, name string) string {
	t.Helper()
	data := w.admin(t, http.MethodPost, "/group_types",
		fmt.Sprintf(`{"group_type":{"name":%q}}`, name), http.StatusAccepted)
	return createdResourceID(t, "group_type", data)
}

func (w genericGroupWire) group(t *testing.T, typeID string) string {
	t.Helper()
	data := w.member(t, http.MethodPost, "/groups", fmt.Sprintf(
		`{"group":{"name":" g ","group_type":%q,"volume_types":["__DEFAULT__"]}}`, typeID), http.StatusAccepted)
	return createdResourceID(t, "group", data)
}

func (w genericGroupWire) volume(t *testing.T, body string) string {
	t.Helper()
	return createdResourceID(t, "volume", w.member(t, http.MethodPost, "/volumes", body, http.StatusAccepted))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/group_types.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/group_specs.py
func TestVolumeGroupTypeManagementWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	id := wire.groupType(t, "ordinary")
	path := "/group_types/" + id

	conflict := wire.admin(t, http.MethodPost, "/group_types", `{"group_type":{"name":"ordinary"}}`, http.StatusConflict)
	wire.admin(t, http.MethodPost, path+"/group_specs", `{"group_specs":{"a":"1"}}`, http.StatusAccepted)
	wire.admin(t, http.MethodPut, path+"/group_specs/a", `{"a":"2"}`, http.StatusOK)
	mismatch := wire.admin(t, http.MethodPut, path+"/group_specs/b", `{"a":"2"}`, http.StatusBadRequest)
	shown := wire.admin(t, http.MethodGet, path+"/group_specs/a", "", http.StatusOK)
	specs := wire.admin(t, http.MethodGet, path+"/group_specs", "", http.StatusOK)
	wire.admin(t, http.MethodDelete, path+"/group_specs/a", "", http.StatusAccepted)
	wire.admin(t, http.MethodDelete, path+"/group_specs/a", "", http.StatusNotFound)
	updated := wire.admin(t, http.MethodPut, path,
		`{"group_type":{"description":"d","is_public":"no"}}`, http.StatusOK)
	hidden := wire.member(t, http.MethodGet, path, "", http.StatusNotFound)
	privateList := wire.admin(t, http.MethodGet, "/group_types?is_public=false", "", http.StatusOK)
	wire.admin(t, http.MethodPut, path, `{"group_type":{"is_public":true}}`, http.StatusOK)
	member := wire.member(t, http.MethodGet, path, "", http.StatusOK)

	group := wire.group(t, id)
	inUse := wire.admin(t, http.MethodDelete, path, "", http.StatusBadRequest)
	wire.member(t, http.MethodPost, "/groups/"+group+"/action", `{"delete":{}}`, http.StatusAccepted)
	wire.admin(t, http.MethodDelete, path, "", http.StatusAccepted)

	assert.Contains(t, string(conflict), "Group Type ordinary already exists.")
	assert.Contains(t, string(mismatch), "Request body and URI mismatch")
	assert.JSONEq(t, `{"a":"2"}`, string(shown))
	assert.JSONEq(t, `{"group_specs":{"a":"2"}}`, string(specs))
	assert.JSONEq(t, fmt.Sprintf(`{"group_type":{"id":%q,"name":"ordinary","description":"d",`+
		`"is_public":false,"group_specs":{}}}`, id), string(updated))
	assert.Contains(t, string(hidden), "Group type "+id+" could not be found.")
	assert.Contains(t, string(privateList), id)
	assert.NotContains(t, string(member), "group_specs")
	assert.Contains(t, string(inUse), "Target group type is still in use. Group Type "+id)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/groups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/group/api.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py
func TestVolumeGenericGroupLifecycleWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	typeID := wire.groupType(t, "ordinary")
	group := wire.group(t, typeID)
	path := "/groups/" + group

	untyped := wire.member(t, http.MethodPost, "/volumes",
		fmt.Sprintf(`{"volume":{"size":1,"group_id":%q}}`, group), http.StatusBadRequest)
	inside := wire.volume(t, fmt.Sprintf(`{"volume":{"size":1,"group_id":%q,"volume_type":"__DEFAULT__"}}`, group))
	outside := wire.volume(t, `{"volume":{"size":1,"volume_type":"__DEFAULT__"}}`)
	wire.admin(t, http.MethodPost, "/volumes/"+outside+"/action",
		`{"os-reset_status":{"status":"available"}}`, http.StatusAccepted)
	wire.admin(t, http.MethodPost, "/volumes/"+inside+"/action",
		`{"os-reset_status":{"status":"available"}}`, http.StatusAccepted)
	held := wire.member(t, http.MethodDelete, "/volumes/"+inside, "", http.StatusBadRequest)

	wire.member(t, http.MethodPut, path,
		fmt.Sprintf(`{"group":{"name":"renamed","add_volumes":%q}}`, outside), http.StatusAccepted)
	full := wire.member(t, http.MethodGet, path+"?list_volume=true", "", http.StatusOK)
	wire.member(t, http.MethodPut, path,
		fmt.Sprintf(`{"group":{"remove_volumes":%q}}`, outside), http.StatusAccepted)
	snapshot := wire.member(t, http.MethodPost, "/group_snapshots",
		fmt.Sprintf(`{"group_snapshot":{"group_id":%q}}`, group), http.StatusBadRequest)
	copied := wire.member(t, http.MethodPost, "/groups/action",
		fmt.Sprintf(`{"create-from-src":{"source_group_id":%q}}`, group), http.StatusBadRequest)
	absent := wire.member(t, http.MethodPut, path,
		fmt.Sprintf(`{"group":{"remove_volumes":%q}}`, outside), http.StatusBadRequest)
	listed := wire.member(t, http.MethodGet, "/groups?limit=1", "", http.StatusOK)
	refused := wire.member(t, http.MethodPost, path+"/action", `{"delete":{}}`, http.StatusBadRequest)
	wire.member(t, http.MethodPost, path+"/action", `{"delete":{"delete-volumes":true}}`, http.StatusAccepted)
	wire.member(t, http.MethodGet, path, "", http.StatusNotFound)
	wire.member(t, http.MethodGet, "/volumes/"+inside, "", http.StatusNotFound)

	assert.Contains(t, string(untyped), "volume_type must be provided when creating a volume in a group.")
	assert.Contains(t, string(held), "belong to a group")
	assert.Contains(t, string(snapshot), "SandStack does not support group snapshots")
	assert.Contains(t, string(copied), "SandStack does not support group snapshots")
	var shown struct {
		Group struct {
			Name    string   `json:"name"`
			Status  string   `json:"status"`
			Type    string   `json:"group_type"`
			Volumes []string `json:"volumes"`
		} `json:"group"`
	}
	require.NoError(t, json.Unmarshal(full, &shown))
	assert.Equal(t, "renamed", shown.Group.Name)
	assert.Equal(t, "available", shown.Group.Status)
	assert.Equal(t, typeID, shown.Group.Type)
	assert.ElementsMatch(t, []string{inside, outside}, shown.Group.Volumes)
	assert.Contains(t, string(absent), "because it is not in the group.")
	assert.Contains(t, string(listed), `"group_links":[{"href":`)
	assert.Contains(t, string(refused), "The delete-volumes flag is required to delete it.")
}

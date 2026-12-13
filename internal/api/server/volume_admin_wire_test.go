package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const standardVolumeTypeID = "3190e22a-9606-4cf7-b9bd-4eb5af3dc601"

func cinderBadRequest(message string) string {
	return fmt.Sprintf(`{"badRequest":{"code":400,"message":%q}}`, message)
}

func faultBody(kind string, code int, message string) string {
	return fmt.Sprintf(`{%q:{"code":%d,"message":%q}}`, kind, code, message)
}

func createWireVolumeType(t *testing.T, f volumePolicyWireFixture, body string) string {
	t.Helper()
	data := f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/types", body, f.admin, http.StatusOK)
	var created struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(data, &created))
	return created.VolumeType.ID
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_type.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/type_extra_specs.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/volume_access.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/quotas.py
func TestVolumeAdministrationRefusesMembersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	projectPath := volumePath + "/" + f.project
	standard := projectPath + "/types/" + standardVolumeTypeID

	for _, test := range []struct {
		name, method, path, body, rule string
	}{
		{"create type", http.MethodPost, projectPath + "/types", `{"volume_type":{"name":"x"}}`,
			"volume_extension:type_create"},
		{"update type", http.MethodPut, standard, `{"volume_type":{"name":"x"}}`, "volume_extension:type_update"},
		{"delete type", http.MethodDelete, standard, "", "volume_extension:type_delete"},
		{"create extra specs", http.MethodPost, standard + "/extra_specs", `{"extra_specs":{"k":"v"}}`,
			"volume_extension:types_extra_specs:create"},
		{"update extra spec", http.MethodPut, standard + "/extra_specs/k", `{"k":"v"}`,
			"volume_extension:types_extra_specs:update"},
		{"delete extra spec", http.MethodDelete, standard + "/extra_specs/k", "",
			"volume_extension:types_extra_specs:delete"},
		{"list access", http.MethodGet, standard + "/os-volume-type-access", "",
			"volume_extension:volume_type_access:get_all_for_type"},
		{"add access", http.MethodPost, standard + "/action", `{"addProjectAccess":{"project":"p"}}`,
			"volume_extension:volume_type_access:addProjectAccess"},
		{"remove access", http.MethodPost, standard + "/action", `{"removeProjectAccess":{"project":"p"}}`,
			"volume_extension:volume_type_access:removeProjectAccess"},
		{"update quotas", http.MethodPut, projectPath + "/os-quota-sets/" + f.project,
			`{"quota_set":{"volumes":5}}`, "volume_extension:quotas:update"},
		{"delete quotas", http.MethodDelete, projectPath + "/os-quota-sets/" + f.project, "",
			"volume_extension:quotas:delete"},
		{"show other quotas", http.MethodGet, projectPath + "/os-quota-sets/" + f.adminProject, "",
			"volume_extension:quotas:show"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := f.send(t, test.method, test.path, test.body, f.owner, http.StatusForbidden)

			assertCinderPolicyRefusal(t, body, test.rule)
		})
	}
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_manage.py#L54-L181
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/types.py#L21-L34
func TestVolumeTypeManagementBodiesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	types := volumePath + "/" + f.adminProject + "/types"

	created := f.send(t, http.MethodPost, types,
		`{"volume_type":{"name":"gold","description":"fast","extra_specs":{"k":"v","n":null},`+
			`"os-volume-type-access:is_public":"false"}}`, f.admin, http.StatusOK)
	var view struct {
		VolumeType map[string]any `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(created, &view))
	id, _ := view.VolumeType["id"].(string)
	typePath := types + "/" + id
	duplicate := f.send(t, http.MethodPost, types, `{"volume_type":{"name":"gold"}}`, f.admin, http.StatusConflict)
	updated := f.send(t, http.MethodPut, typePath, `{"volume_type":{"description":"faster"}}`,
		f.admin, http.StatusOK)
	blank := f.send(t, http.MethodPut, typePath, `{"volume_type":{"name":"  "}}`, f.admin, http.StatusBadRequest)
	empty := f.send(t, http.MethodPut, typePath, `{"volume_type":{}}`, f.admin, http.StatusBadRequest)
	defaultType := f.send(t, http.MethodDelete, types+"/"+standardVolumeTypeID, "", f.admin, http.StatusBadRequest)
	status, headers, deleted := request(t, f.instance, http.MethodDelete, typePath, "", f.admin)
	missing := f.send(t, http.MethodDelete, typePath, "", f.admin, http.StatusNotFound)

	assert.JSONEq(t, fmt.Sprintf(`{"volume_type":{"id":%q,"name":"gold","is_public":false,"description":"fast",`+
		`"extra_specs":{"k":"v","n":null},"os-volume-type-access:is_public":false}}`, id), string(created))
	assert.JSONEq(t, `{"conflictingRequest":{"code":409,"message":"Volume Type gold already exists."}}`,
		string(duplicate))
	assert.JSONEq(t, fmt.Sprintf(`{"volume_type":{"id":%q,"name":"gold","is_public":false,`+
		`"description":"faster","extra_specs":{"k":"v","n":null}}}`, id), string(updated))
	assert.JSONEq(t, cinderBadRequest("Volume type name can not be empty."), string(blank))
	assert.JSONEq(t, cinderBadRequest("Specify volume type name, description, is_public or a combination thereof."),
		string(empty))
	assert.JSONEq(t, cinderBadRequest("The volume type "+standardVolumeTypeID+
		" is a default volume type and cannot be deleted."), string(defaultType))
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Empty(t, deleted)
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume type "+id+" could not be found."), string(missing))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/volume_type_access.py#L38-L122
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/types.py#L41-L127
func TestPrivateVolumeTypeAccessWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminTypes := volumePath + "/" + f.adminProject + "/types"
	memberTypes := volumePath + "/" + f.project + "/types"
	id := createWireVolumeType(t, f, `{"volume_type":{"name":"private","os-volume-type-access:is_public":false}}`)
	action := adminTypes + "/" + id + "/action"
	grant := fmt.Sprintf(`{"addProjectAccess":{"project":%q}}`, f.project)

	hidden := f.send(t, http.MethodGet, memberTypes+"/"+id, "", f.owner, http.StatusNotFound)
	f.send(t, http.MethodPost, action, grant, f.admin, http.StatusAccepted)
	duplicate := f.send(t, http.MethodPost, action, grant, f.admin, http.StatusConflict)
	access := f.send(t, http.MethodGet, adminTypes+"/"+id+"/os-volume-type-access", "", f.admin, http.StatusOK)
	memberList := f.send(t, http.MethodGet, memberTypes, "", f.owner, http.StatusOK)
	adminPrivate := f.send(t, http.MethodGet, adminTypes+"?is_public=false", "", f.admin, http.StatusOK)
	invalidFilter := f.send(t, http.MethodGet, adminTypes+"?is_public=maybe", "", f.admin, http.StatusBadRequest)
	publicAccess := f.send(t, http.MethodGet, adminTypes+"/"+standardVolumeTypeID+"/os-volume-type-access", "",
		f.admin, http.StatusNotFound)
	publicChange := f.send(t, http.MethodPost, adminTypes+"/"+standardVolumeTypeID+"/action", grant,
		f.admin, http.StatusBadRequest)
	f.send(t, http.MethodPost, action, fmt.Sprintf(`{"removeProjectAccess":{"project":%q}}`, f.project),
		f.admin, http.StatusAccepted)
	notGranted := f.send(t, http.MethodPost, action, fmt.Sprintf(`{"removeProjectAccess":{"project":%q}}`, f.project),
		f.admin, http.StatusNotFound)

	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume type "+id+" could not be found."), string(hidden))
	assert.JSONEq(t, faultBody("conflictingRequest", 409, "Volume type access for "+id+" / "+f.project+
		" combination already exists."), string(duplicate))
	assert.JSONEq(t, fmt.Sprintf(`{"volume_type_access":[{"volume_type_id":%q,"project_id":%q}]}`, id, f.project),
		string(access))
	assert.Contains(t, string(memberList), id)
	assert.Contains(t, string(adminPrivate), id)
	assert.NotContains(t, string(adminPrivate), standardVolumeTypeID)
	assert.JSONEq(t, cinderBadRequest("Invalid is_public filter [maybe]"), string(invalidFilter))
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Access list not available for public volume types."),
		string(publicAccess))
	assert.JSONEq(t, cinderBadRequest("Invalid volume type: Type access modification is not applicable to "+
		"public volume type."), string(publicChange))
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume type access not found for "+id+" / "+f.project+
		" combination."), string(notGranted))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/types_extra_specs.py#L62-L181
func TestVolumeTypeExtraSpecChangesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	types := volumePath + "/" + f.adminProject + "/types"
	id := createWireVolumeType(t, f, `{"volume_type":{"name":"specs"}}`)
	specs := types + "/" + id + "/extra_specs"

	created := f.send(t, http.MethodPost, specs, `{"extra_specs":{"a":"1","b":null}}`, f.admin, http.StatusOK)
	updated := f.send(t, http.MethodPut, specs+"/a", `{"a":"2"}`, f.admin, http.StatusOK)
	mismatch := f.send(t, http.MethodPut, specs+"/a", `{"c":"2"}`, f.admin, http.StatusBadRequest)
	conflict := f.send(t, http.MethodPost, specs,
		`{"extra_specs":{"cacheable":"<is> True","multiattach":"<is> True"}}`, f.admin, http.StatusBadRequest)
	f.send(t, http.MethodDelete, specs+"/a", "", f.admin, http.StatusAccepted)
	missingKey := f.send(t, http.MethodDelete, specs+"/a", "", f.admin, http.StatusNotFound)
	listed := f.send(t, http.MethodGet, specs, "", f.admin, http.StatusOK)
	inUse := f.send(t, http.MethodPost, types+"/"+standardVolumeTypeID+"/extra_specs",
		`{"extra_specs":{"k":"v"}}`, f.admin, http.StatusBadRequest)
	deleteInUse := f.send(t, http.MethodDelete, types+"/"+standardVolumeTypeID, "", f.admin, http.StatusBadRequest)

	assert.JSONEq(t, `{"extra_specs":{"a":"1","b":null}}`, string(created))
	assert.JSONEq(t, `{"a":"2"}`, string(updated))
	assert.JSONEq(t, cinderBadRequest("Request body and URI mismatch"), string(mismatch))
	assert.JSONEq(t, cinderBadRequest("cacheable cannot be set with multiattach."), string(conflict))
	assert.JSONEq(t, faultBody("itemNotFound", 404, "Volume Type "+id+" has no extra specs with key a."),
		string(missingKey))
	assert.JSONEq(t, `{"extra_specs":{"b":null}}`, string(listed))
	assert.JSONEq(t, cinderBadRequest("Volume Type is currently in use."), string(inUse))
	assert.JSONEq(t, cinderBadRequest("The volume type "+standardVolumeTypeID+
		" is a default volume type and cannot be deleted."), string(deleteInUse))
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quotas.py#L90-L160
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/openstack/wsgi.py
func TestVolumeQuotaSetAdministrationWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminQuota := volumePath + "/" + f.adminProject + "/os-quota-sets/" + f.project
	memberVolumes := volumePath + "/" + f.project + "/volumes"

	updated := f.send(t, http.MethodPut, adminQuota, `{"quota_set":{"volumes":1,"gigabytes_standard":20}}`,
		f.admin, http.StatusOK)
	belowUsage := f.send(t, http.MethodPut, adminQuota, `{"quota_set":{"volumes":0}}`, f.admin, http.StatusBadRequest)
	unknown := f.send(t, http.MethodPut, adminQuota, `{"quota_set":{"bogus":1}}`, f.admin, http.StatusBadRequest)
	shown := f.send(t, http.MethodGet, adminQuota, "", f.admin, http.StatusOK)
	status, headers, overLimit := request(t, f.instance, http.MethodPost, memberVolumes, `{"volume":{"size":1}}`,
		f.owner)
	deleted := f.send(t, http.MethodDelete, adminQuota, "", f.admin, http.StatusOK)
	f.send(t, http.MethodPost, memberVolumes, `{"volume":{"size":1}}`, f.owner, http.StatusAccepted)

	var quotas struct {
		QuotaSet map[string]any `json:"quota_set"`
	}
	require.NoError(t, json.Unmarshal(updated, &quotas))
	assert.NotContains(t, quotas.QuotaSet, "id")
	assert.EqualValues(t, 1, quotas.QuotaSet["volumes"])
	assert.EqualValues(t, 20, quotas.QuotaSet["gigabytes_standard"])
	assert.JSONEq(t, cinderBadRequest("Quota volumes limit must be equal or greater than existing resources. "+
		"Current usage is 1 and the requested limit is 0."), string(belowUsage))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Bad key(s) in quota set: bogus"), string(unknown))
	assert.Contains(t, string(shown), fmt.Sprintf(`"id":%q`, f.project))
	assert.Equal(t, http.StatusRequestEntityTooLarge, status)
	assert.Equal(t, "0", headers.Get("Retry-After"))
	assert.JSONEq(t, `{"overLimit":{"code":413,"message":"VolumeLimitExceeded: Maximum number of volumes `+
		`allowed (1) exceeded for quota 'volumes'.","retryAfter":"0"}}`, string(overLimit))
	assert.Empty(t, deleted)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/volumes.py#L154-L221
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L101-L140
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/v3/snapshots.py#L122-L181
func TestVolumeAllTenantsListsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	adminPath := volumePath + "/" + f.adminProject
	f.send(t, http.MethodPost, volumePath+"/"+f.project+"/backups",
		fmt.Sprintf(`{"backup":{"volume_id":%q}}`, fixtureVolumeID), f.owner, http.StatusAccepted)
	versioned := map[string]string{"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.18"}

	all := f.send(t, http.MethodGet, adminPath+"/volumes?all_tenants=1", "", f.admin, http.StatusOK)
	byProject := f.send(t, http.MethodGet, adminPath+"/volumes?all_tenants=1&project_id="+f.adminProject, "",
		f.admin, http.StatusOK)
	invalidVolume := f.send(t, http.MethodGet, adminPath+"/volumes?all_tenants=maybe", "", f.admin,
		http.StatusBadRequest)
	invalidBackup := f.send(t, http.MethodGet, adminPath+"/backups?all_tenants=maybe", "", f.admin,
		http.StatusBadRequest)
	invalidSnapshot := f.send(t, http.MethodGet, adminPath+"/snapshots?all_tenants=maybe", "", f.admin,
		http.StatusOK)
	backupDetail := f.send(t, http.MethodGet, adminPath+"/backups/detail?all_tenants=true", "", versioned,
		http.StatusOK)
	memberAll := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/volumes?all_tenants=1", "", f.owner,
		http.StatusOK)

	assert.Contains(t, string(all), fixtureVolumeID)
	assert.JSONEq(t, `{"volumes":[]}`, string(byProject))
	assert.JSONEq(t, cinderBadRequest("Value 'maybe' for 'all_tenants' is not a boolean."), string(invalidVolume))
	assert.JSONEq(t, cinderBadRequest("all_tenants must be a boolean, got 'maybe'."), string(invalidBackup))
	assert.JSONEq(t, `{"snapshots":[]}`, string(invalidSnapshot))
	assert.Contains(t, string(backupDetail), fmt.Sprintf(`"os-backup-project-attr:project_id":%q`, f.project))
	assert.Contains(t, string(memberAll), fixtureVolumeID)
}

func TestVolumeAdministrationResetWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	types := volumePath + "/" + f.adminProject + "/types"
	id := createWireVolumeType(t, f, `{"volume_type":{"name":"runtime"}}`)
	quota := volumePath + "/" + f.adminProject + "/os-quota-sets/" + f.project
	f.send(t, http.MethodPut, quota, `{"quota_set":{"volumes":3}}`, f.admin, http.StatusOK)

	status, _, body := request(t, f.instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	admin := map[string]string{"X-Auth-Token": issueAdminToken(t, f.instance, "").ID}

	f.send(t, http.MethodGet, types+"/"+id, "", admin, http.StatusNotFound)
	assert.Contains(t, string(f.send(t, http.MethodGet, quota, "", admin, http.StatusOK)), `"volumes":10`)
}

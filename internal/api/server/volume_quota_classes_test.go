package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type quotaClassSet struct {
	Set map[string]any `json:"quota_class_set"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/quota_classes.py#L37-L76
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L107-L163
func TestBlockStorageQuotaClassWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/os-quota-class-sets/"
	send := func(method, class, body string) quotaClassSet {
		var set quotaClassSet
		require.NoError(t, json.Unmarshal(f.send(t, method, base+class, body, f.admin, http.StatusOK), &set))
		return set
	}

	initial := send(http.MethodGet, "default", "")
	updated := send(http.MethodPut, "default", `{"quota_class_set":{"volumes":"3","gigabytes":-1}}`)
	other := send(http.MethodPut, "gold", `{"quota_class_set":{"volumes_standard":7}}`)

	assert.Equal(t, "default", initial.Set["id"])
	assert.EqualValues(t, 10, initial.Set["volumes"])
	assert.EqualValues(t, -1, initial.Set["per_volume_gigabytes"])
	assert.EqualValues(t, 10, initial.Set["groups"])
	assert.EqualValues(t, 3, updated.Set["volumes"])
	assert.EqualValues(t, -1, updated.Set["gigabytes"])
	assert.NotContains(t, updated.Set, "id")
	assert.EqualValues(t, 3, other.Set["volumes"])
	assert.EqualValues(t, 7, other.Set["volumes_standard"])
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/quota.py#L165-L232
func TestGophercloudDefaultQuotaClassAppliesToProjectsWithoutQuotas(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	limit := 1
	_, err := quotasets.Update(t.Context(), client, f.adminProject, quotasets.UpdateOpts{Snapshots: &limit}).Extract()
	require.NoError(t, err)

	f.send(t, http.MethodPut, volumePath+"/"+f.adminProject+"/os-quota-class-sets/default",
		`{"quota_class_set":{"volumes":0,"snapshots":4}}`, f.admin, http.StatusOK)

	quota, err := quotasets.Get(t.Context(), client, f.project).Extract()
	require.NoError(t, err)
	defaults, err := quotasets.GetDefaults(t.Context(), client, f.adminProject).Extract()
	require.NoError(t, err)
	stored, err := quotasets.Get(t.Context(), client, f.adminProject).Extract()
	require.NoError(t, err)
	assert.Equal(t, 0, quota.Volumes)
	assert.Equal(t, 4, defaults.Snapshots)
	assert.Equal(t, 1, stored.Snapshots)
	f.send(t, http.MethodPost, volumePath+"/"+f.project+"/volumes", `{"volume":{"size":1}}`,
		f.owner, http.StatusRequestEntityTooLarge)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/quota_classes.py#L18-L27
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/validation/validators.py#L264-L275
func TestBlockStorageQuotaClassRefusalsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.adminProject + "/os-quota-class-sets/default"

	assert.JSONEq(t, cinderBadRequest("Invalid input received: Bad key(s) in quota class set: power"),
		string(f.send(t, http.MethodPut, path, `{"quota_class_set":{"power":1}}`, f.admin, http.StatusBadRequest)))
	for _, body := range []string{
		`{}`, `{"quota_class_set":{"volumes":-2}}`, `{"quota_class_set":{"volumes":"-1"}}`,
		`{"quota_class_set":{"volumes":true}}`, `{"quota_class_set":{},"extra":1}`,
	} {
		f.send(t, http.MethodPut, path, body, f.admin, http.StatusBadRequest)
	}
	member := volumePath + "/" + f.project + "/os-quota-class-sets/default"
	assertCinderPolicyRefusal(t, f.send(t, http.MethodGet, member, "", f.owner, http.StatusForbidden),
		"volume_extension:quota_classes:get")
	assertCinderPolicyRefusal(t,
		f.send(t, http.MethodPut, member, `{"quota_class_set":{}}`, f.owner, http.StatusForbidden),
		"volume_extension:quota_classes:update")
}

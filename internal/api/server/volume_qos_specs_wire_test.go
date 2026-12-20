package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/qos"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const invalidQoSConsumer = "Invalid qos specs: Valid consumer of QoS specs are: QoSConsumerValues(" +
	"default=<class 'oslo_versionedobjects.fields.UnspecifiedDefault'>,nullable=False," +
	"valid_values=('back-end', 'front-end', 'both'))"

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/qos_specs_manage.py#L59-L227
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/qos_specs.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/qos_specs.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/policies/qos_specs.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/utils.py#L733-L746
func TestVolumeQoSSpecsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.adminProject + "/qos-specs"
	var created struct {
		QoSSpecs struct {
			ID string `json:"id"`
		} `json:"qos_specs"`
	}

	member := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/qos-specs", "", f.owner, http.StatusForbidden)
	createdBody := f.send(t, http.MethodPost, collection,
		`{"qos_specs":{"name":" gold ","consumer":"front-end","total_iops_sec":"500","note":null}}`,
		f.admin, http.StatusOK)
	require.NoError(t, json.Unmarshal(createdBody, &created))
	id := created.QoSSpecs.ID
	item := collection + "/" + id
	duplicate := f.send(t, http.MethodPost, collection, `{"qos_specs":{"name":"gold"}}`, f.admin, http.StatusConflict)
	nonString := f.send(t, http.MethodPost, collection, `{"qos_specs":{"name":"x","iops":5}}`,
		f.admin, http.StatusBadRequest)
	longValue := f.send(t, http.MethodPost, collection,
		`{"qos_specs":{"name":"x","iops":"`+strings.Repeat("a", 256)+`"}}`, f.admin, http.StatusBadRequest)
	badConsumer := f.send(t, http.MethodPost, collection, `{"qos_specs":{"name":"x","consumer":""}}`,
		f.admin, http.StatusBadRequest)
	missingName := f.send(t, http.MethodPost, collection, `{"qos_specs":{}}`, f.admin, http.StatusBadRequest)
	updated := f.send(t, http.MethodPut, item, `{"qos_specs":{"consumer":"both","read_iops_sec":"100"}}`,
		f.admin, http.StatusOK)
	badKey := f.send(t, http.MethodPut, item, `{"qos_specs":{"bad*key":"1"}}`, f.admin, http.StatusBadRequest)
	missingKey := f.send(t, http.MethodPut, item+"/delete_keys", `{"keys":["absent"]}`, f.admin, http.StatusNotFound)
	status, headers, keysBody := request(t, f.instance, http.MethodPut, item+"/delete_keys",
		`{"keys":["total_iops_sec"]}`, f.admin)
	shown := f.send(t, http.MethodGet, item, "", f.admin, http.StatusOK)
	listed := f.send(t, http.MethodGet, collection+"?limit=1", "", f.admin, http.StatusOK)
	byName := f.send(t, http.MethodGet, collection+"?name=gold", "", f.admin, http.StatusOK)
	badMarker := f.send(t, http.MethodGet, collection+"?marker="+missingSourceID, "", f.admin, http.StatusNotFound)
	badForce := f.send(t, http.MethodDelete, item+"?force=maybe", "", f.admin, http.StatusBadRequest)
	deleteStatus, _, deleteBody := request(t, f.instance, http.MethodDelete, item, "", f.admin)
	missing := f.send(t, http.MethodGet, item, "", f.admin, http.StatusNotFound)

	assertCinderPolicyRefusal(t, member, "volume_extension:qos_specs_manage:get_all")
	assert.JSONEq(t, `{"qos_specs":{"id":"`+id+`","name":"gold","consumer":"front-end",`+
		`"specs":{"total_iops_sec":"500","note":null}},"links":[`+
		`{"href":"`+f.instance.URL+volumePath+"/"+f.adminProject+"/qos-specs/"+id+`","rel":"self"},`+
		`{"href":"`+f.instance.URL+"/volume/"+f.adminProject+"/qos-specs/"+id+`","rel":"bookmark"}]}`,
		string(createdBody))
	assert.Contains(t, string(duplicate), "QoS Specs gold already exists.")
	assert.Contains(t, string(nonString), `Invalid input received: Value for key \"iops\" is not a string or unicode`)
	assert.Contains(t, string(longValue), `Invalid input received: Value for key \"iops\" has 256 characters, more than 255.`)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":`+jsonString(t, invalidQoSConsumer)+`}}`, string(badConsumer))
	assert.Contains(t, string(missingName), "'name' is a required property")
	assert.JSONEq(t, `{"qos_specs":{"consumer":"both","read_iops_sec":"100"}}`, string(updated))
	assert.Contains(t, string(badKey), "'bad*key' does not match any of the regexes: '^[a-zA-Z0-9-_:. /]{1,255}$'")
	assert.Contains(t, string(missingKey), "QoS spec "+id+" has no spec with key absent.")
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Empty(t, keysBody)
	assert.Contains(t, string(shown), `"consumer":"both"`)
	assert.Contains(t, string(shown), `"specs":{"note":null,"read_iops_sec":"100"}`)
	assert.Contains(t, string(listed), `"qos_specs_links":[{"href":"`)
	assert.JSONEq(t, `{"qos_specs":[]}`, string(byName))
	assert.Contains(t, string(badMarker), "No such QoS spec "+missingSourceID+".")
	assert.Contains(t, string(badForce), "Value 'maybe' for 'force' is not a boolean.")
	assert.Equal(t, http.StatusAccepted, deleteStatus, "%s", deleteBody)
	assert.Contains(t, string(missing), "No such QoS spec "+id+".")
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/qos/requests.go#L21-L243
func TestGophercloudManagesQoSSpecs(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)

	created, err := qos.Create(t.Context(), client, qos.CreateOpts{
		Name: "gold", Consumer: qos.ConsumerFront, Specs: map[string]string{"total_iops_sec": "500"},
	}).Extract()
	require.NoError(t, err)
	updated, err := qos.Update(t.Context(), client, created.ID, qos.UpdateOpts{
		Consumer: qos.ConsumerBoth, Specs: map[string]string{"read_iops_sec": "100"},
	}).Extract()
	require.NoError(t, err)
	require.NoError(t, qos.DeleteKeys(t.Context(), client, created.ID, qos.DeleteKeysOpts{"total_iops_sec"}).ExtractErr())
	shown, err := qos.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	pages, err := qos.List(client, qos.ListOpts{}).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := qos.ExtractQoS(pages)
	require.NoError(t, err)
	deleteErr := qos.Delete(t.Context(), client, created.ID, qos.DeleteOpts{Force: true}).ExtractErr()
	_, missingErr := qos.Get(t.Context(), client, created.ID).Extract()

	assert.Equal(t, "front-end", created.Consumer)
	assert.Equal(t, map[string]string{"total_iops_sec": "500"}, created.Specs)
	assert.Equal(t, map[string]string{"consumer": "both", "read_iops_sec": "100"}, updated)
	assert.Equal(t, qos.QoS{ID: created.ID, Name: "gold", Consumer: "both",
		Specs: map[string]string{"read_iops_sec": "100"}}, *shown)
	assert.Equal(t, []qos.QoS{*shown}, listed)
	assert.NoError(t, deleteErr)
	assert.Error(t, missingErr)
}

package server_test

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/qos"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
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

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/qos_specs_manage.py#L158-L408
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/views/qos_specs.py#L50-L54
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/qos_specs.py#L97-L240
func TestVolumeQoSSpecsAssociationsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.adminProject + "/qos-specs"
	gold := createQoSSpecsWire(t, f, collection, "gold")
	silver := createQoSSpecsWire(t, f, collection, "silver")
	typeBody := f.send(t, http.MethodPost, volumePath+"/"+f.adminProject+"/types",
		`{"volume_type":{"name":"fast"}}`, f.admin, http.StatusOK)
	var volumeType struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(typeBody, &volumeType))
	typeID := volumeType.VolumeType.ID
	associate := collection + "/" + gold + "/associate?vol_type_id=" + typeID

	member := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/qos-specs/"+gold+"/associate?vol_type_id="+typeID,
		"", f.owner, http.StatusForbidden)
	memberList := f.send(t, http.MethodGet, volumePath+"/"+f.project+"/qos-specs/"+gold+"/associations",
		"", f.owner, http.StatusForbidden)
	noType := f.send(t, http.MethodGet, collection+"/"+gold+"/associate", "", f.admin, http.StatusBadRequest)
	emptyType := f.send(t, http.MethodGet, collection+"/"+gold+"/disassociate?vol_type_id=",
		"", f.admin, http.StatusBadRequest)
	missingSpecs := f.send(t, http.MethodGet, collection+"/"+missingSourceID+"/associate?vol_type_id="+typeID,
		"", f.admin, http.StatusNotFound)
	missingType := f.send(t, http.MethodGet, collection+"/"+gold+"/associate?vol_type_id="+missingSourceID,
		"", f.admin, http.StatusNotFound)
	status, headers, associated := request(t, f.instance, http.MethodGet, associate, "", f.admin)
	f.send(t, http.MethodGet, associate, "", f.admin, http.StatusAccepted)
	other := f.send(t, http.MethodGet, collection+"/"+silver+"/associate?vol_type_id="+typeID,
		"", f.admin, http.StatusBadRequest)
	listed := f.send(t, http.MethodGet, collection+"/"+gold+"/associations", "", f.admin, http.StatusOK)
	empty := f.send(t, http.MethodGet, collection+"/"+silver+"/associations", "", f.admin, http.StatusOK)
	shownType := f.send(t, http.MethodGet, volumePath+"/"+f.adminProject+"/types/"+typeID, "", f.admin, http.StatusOK)
	inUse := f.send(t, http.MethodDelete, collection+"/"+gold, "", f.admin, http.StatusBadRequest)
	f.send(t, http.MethodGet, collection+"/"+silver+"/disassociate?vol_type_id="+typeID, "", f.admin, http.StatusAccepted)
	stillListed := f.send(t, http.MethodGet, collection+"/"+gold+"/associations", "", f.admin, http.StatusOK)
	f.send(t, http.MethodGet, collection+"/"+gold+"/disassociate_all", "", f.admin, http.StatusAccepted)
	cleared := f.send(t, http.MethodGet, collection+"/"+gold+"/associations", "", f.admin, http.StatusOK)
	f.send(t, http.MethodGet, associate, "", f.admin, http.StatusAccepted)
	f.send(t, http.MethodDelete, collection+"/"+gold+"?force=true", "", f.admin, http.StatusAccepted)
	f.send(t, http.MethodGet, collection+"/"+gold, "", f.admin, http.StatusNotFound)
	forcedType := f.send(t, http.MethodGet, volumePath+"/"+f.adminProject+"/types/"+typeID, "", f.admin, http.StatusOK)
	missingAll := f.send(t, http.MethodGet, collection+"/"+gold+"/disassociate_all", "", f.admin, http.StatusNotFound)

	assertCinderPolicyRefusal(t, member, "volume_extension:qos_specs_manage:update")
	assertCinderPolicyRefusal(t, memberList, "volume_extension:qos_specs_manage:get_all")
	assert.Contains(t, string(noType), "Volume Type id must not be None.")
	assert.Contains(t, string(emptyType), "Volume Type id must not be None.")
	assert.Contains(t, string(missingSpecs), "No such QoS spec "+missingSourceID+".")
	assert.Contains(t, string(missingType), "Volume type "+missingSourceID+" could not be found.")
	assert.Equal(t, http.StatusAccepted, status)
	assert.Equal(t, "text/html; charset=UTF-8", headers.Get("Content-Type"))
	assert.Empty(t, associated)
	assert.Contains(t, string(other), "Invalid volume type: Type "+typeID+
		" is already associated with another qos specs: "+gold)
	assert.JSONEq(t, `{"qos_associations":[{"association_type":"volume_type","name":"fast","id":"`+typeID+`"}]}`,
		string(listed))
	assert.JSONEq(t, `{"qos_associations":[]}`, string(empty))
	assert.Contains(t, string(shownType), `"qos_specs_id":"`+gold+`"`)
	assert.Contains(t, string(inUse), "Qos specs still in use.")
	assert.Contains(t, string(stillListed), typeID)
	assert.JSONEq(t, `{"qos_associations":[]}`, string(cleared))
	assert.Contains(t, string(forcedType), `"qos_specs_id":null`)
	assert.Contains(t, string(missingAll), "No such QoS spec "+gold+".")
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1850-L1883
func TestVolumeConnectionCarriesFrontEndQoSSpecsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.adminProject + "/qos-specs"
	action := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID + "/action"
	initialize := func() string {
		return string(f.send(t, http.MethodPost, action,
			`{"os-initialize_connection":{"connector":{}}}`, f.owner, http.StatusOK))
	}
	var shown struct {
		Volume struct {
			Size int `json:"size"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet,
		volumePath+"/"+f.project+"/volumes/"+fixtureVolumeID, "", f.owner, http.StatusOK), &shown))
	size := shown.Volume.Size
	var created struct {
		QoSSpecs struct {
			ID string `json:"id"`
		} `json:"qos_specs"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, collection,
		`{"qos_specs":{"name":"gold","consumer":"back-end","total_iops_sec":"500"}}`, f.admin, http.StatusOK), &created))
	id := created.QoSSpecs.ID
	associate := collection + "/" + id + "/associate?vol_type_id=" + standardVolumeTypeID

	f.send(t, http.MethodGet, associate, "", f.admin, http.StatusAccepted)
	backEnd := initialize()
	f.send(t, http.MethodPut, collection+"/"+id,
		`{"qos_specs":{"consumer":"front-end","total_iops_sec_per_gb":"10","total_iops_sec_per_gb_min":"1",`+
			`"total_iops_sec_max":"15","read_bytes_sec":"100"}}`, f.admin, http.StatusOK)
	front := initialize()
	f.send(t, http.MethodPut, collection+"/"+id, `{"qos_specs":{"consumer":"both"}}`, f.admin, http.StatusOK)
	both := initialize()
	f.send(t, http.MethodGet, collection+"/"+id+"/disassociate_all", "", f.admin, http.StatusAccepted)
	detached := initialize()

	expectedIOPS := min(max(1, 10*size), 15)
	assert.Contains(t, backEnd, `"qos_specs":null`)
	assert.Contains(t, front, `"qos_specs":{"read_bytes_sec":"100","total_iops_sec":`+strconv.Itoa(expectedIOPS)+`}`)
	assert.Contains(t, both, `"total_iops_sec":`+strconv.Itoa(expectedIOPS)+`}`)
	assert.Contains(t, detached, `"qos_specs":null`)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1849-L1879
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L4965-L4973
func TestVolumeConnectionParsesPerGBQoSSpecsAsPythonIntegersWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	collection := volumePath + "/" + f.adminProject + "/qos-specs"
	volume := volumePath + "/" + f.project + "/volumes/" + fixtureVolumeID
	action := volume + "/action"
	attachments := volumePath + "/" + f.project + "/attachments"
	attachmentHeaders := map[string]string{}
	for key, value := range f.owner {
		attachmentHeaders[key] = value
	}
	attachmentHeaders["OpenStack-API-Version"] = "volume 3.44"
	internalError := `{"computeFault":{"code":500,"message":"The server has either erred or is incapable of ` +
		`performing the requested operation."}}`
	var shown struct {
		Volume struct {
			Size int `json:"size"`
		} `json:"volume"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodGet, volume, "", f.owner, http.StatusOK), &shown))
	var created struct {
		QoSSpecs struct {
			ID string `json:"id"`
		} `json:"qos_specs"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, collection,
		`{"qos_specs":{"name":"gold","consumer":"front-end","total_iops_sec_per_gb":" 5 ",`+
			`"total_iops_sec_per_gb_min":"+1","total_iops_sec_max":"1_000"}}`, f.admin, http.StatusOK), &created))
	id := created.QoSSpecs.ID
	f.send(t, http.MethodGet, collection+"/"+id+"/associate?vol_type_id="+standardVolumeTypeID,
		"", f.admin, http.StatusAccepted)
	initialize := `{"os-initialize_connection":{"connector":{}}}`

	valid := f.send(t, http.MethodPost, action, initialize, f.owner, http.StatusOK)
	f.send(t, http.MethodPut, collection+"/"+id, `{"qos_specs":{"total_iops_sec_per_gb":"5.0"}}`, f.admin, http.StatusOK)
	invalid := f.send(t, http.MethodPost, action, initialize, f.owner, http.StatusInternalServerError)
	reserved := f.send(t, http.MethodPost, attachments,
		`{"attachment":{"volume_uuid":"`+fixtureVolumeID+`"}}`, attachmentHeaders, http.StatusOK)
	var reservation struct {
		Attachment struct {
			ID string `json:"id"`
		} `json:"attachment"`
	}
	require.NoError(t, json.Unmarshal(reserved, &reservation))
	rejectedUpdate := f.send(t, http.MethodPut, attachments+"/"+reservation.Attachment.ID,
		`{"attachment":{"connector":{"host":"compute"}}}`, attachmentHeaders, http.StatusInternalServerError)
	detail := f.send(t, http.MethodGet, attachments+"/"+reservation.Attachment.ID, "", attachmentHeaders, http.StatusOK)
	f.send(t, http.MethodDelete, attachments+"/"+reservation.Attachment.ID, "", attachmentHeaders, http.StatusOK)
	rejectedCreate := f.send(t, http.MethodPost, attachments,
		`{"attachment":{"volume_uuid":"`+fixtureVolumeID+`","connector":{"host":"compute"}}}`,
		attachmentHeaders, http.StatusInternalServerError)

	assert.Contains(t, string(valid), `"total_iops_sec":`+strconv.Itoa(min(max(1, 5*shown.Volume.Size), 1000)))
	assert.JSONEq(t, internalError, string(invalid))
	assert.JSONEq(t, faultBody("computeFault", 500, "Unable to create attachment for volume."), string(rejectedCreate))
	assert.JSONEq(t, faultBody("computeFault", 500, "Unable to update the attachment."), string(rejectedUpdate))
	assert.Contains(t, string(detail), `"status":"error_attaching"`)
}

func createQoSSpecsWire(t *testing.T, f volumePolicyWireFixture, collection, name string) string {
	t.Helper()
	var created struct {
		QoSSpecs struct {
			ID string `json:"id"`
		} `json:"qos_specs"`
	}
	body := f.send(t, http.MethodPost, collection, `{"qos_specs":{"name":"`+name+`"}}`, f.admin, http.StatusOK)
	require.NoError(t, json.Unmarshal(body, &created))
	return created.QoSSpecs.ID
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

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/blockstorage/v3/qos/requests.go#L245-L326
func TestGophercloudAssociatesQoSSpecs(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()

	created, err := qos.Create(ctx, client, qos.CreateOpts{Name: "gold"}).Extract()
	require.NoError(t, err)
	volumeType, err := volumetypes.Create(ctx, client, volumetypes.CreateOpts{Name: "fast"}).Extract()
	require.NoError(t, err)
	associateErr := qos.Associate(ctx, client, created.ID, qos.AssociateOpts{VolumeTypeID: volumeType.ID}).ExtractErr()
	pages, err := qos.ListAssociations(client, created.ID).AllPages(ctx)
	require.NoError(t, err)
	associations, err := qos.ExtractAssociations(pages)
	require.NoError(t, err)
	disassociateErr := qos.Disassociate(ctx, client, created.ID,
		qos.DisassociateOpts{VolumeTypeID: volumeType.ID}).ExtractErr()
	allErr := qos.DisassociateAll(ctx, client, created.ID).ExtractErr()
	pages, err = qos.ListAssociations(client, created.ID).AllPages(ctx)
	require.NoError(t, err)
	cleared, err := qos.ExtractAssociations(pages)
	require.NoError(t, err)

	assert.NoError(t, associateErr)
	assert.Equal(t, []qos.QosAssociation{{Name: "fast", ID: volumeType.ID, AssociationType: "volume_type"}}, associations)
	assert.NoError(t, disassociateErr)
	assert.NoError(t, allErr)
	assert.Empty(t, cleared)
}

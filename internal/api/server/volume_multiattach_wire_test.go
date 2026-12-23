package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type multiattachVolume struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Multiattach bool   `json:"multiattach"`
	Attachments []struct {
		AttachmentID string `json:"attachment_id"`
		ServerID     string `json:"server_id"`
	} `json:"attachments"`
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L1883-L2002
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/api.py#L2416-L2477
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L2202-L2229
func TestMultiattachVolumeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject
	headers := map[string]string{
		"X-Auth-Token":          f.admin["X-Auth-Token"],
		"OpenStack-API-Version": "volume 3.54",
	}
	decode := func(data []byte, into any) {
		require.NoError(t, json.Unmarshal(data, into))
	}
	for _, body := range []string{
		`{"volume_type":{"name":"shared","extra_specs":{"multiattach":"<is> True"}}}`,
		`{"volume_type":{"name":"single"}}`,
	} {
		f.send(t, http.MethodPost, base+"/types", body, headers, http.StatusOK)
	}
	var created struct {
		Volume multiattachVolume `json:"volume"`
	}
	decode(f.send(t, http.MethodPost, base+"/volumes", `{"volume":{"size":1,"volume_type":"shared"}}`,
		headers, http.StatusAccepted), &created)
	volumeURL := base + "/volumes/" + created.Volume.ID
	f.send(t, http.MethodPost, volumeURL+"/action", `{"os-reset_status":{"status":"available"}}`,
		headers, http.StatusAccepted)
	show := func() multiattachVolume {
		var shown struct {
			Volume multiattachVolume `json:"volume"`
		}
		decode(f.send(t, http.MethodGet, volumeURL, "", headers, http.StatusOK), &shown)
		return shown.Volume
	}
	attach := func(server string) string {
		var attachment struct {
			Attachment struct {
				ID string `json:"id"`
			} `json:"attachment"`
		}
		decode(f.send(t, http.MethodPost, base+"/attachments", `{"attachment":{"volume_uuid":"`+
			created.Volume.ID+`","instance_uuid":"`+server+`","connector":{"host":"h"}}}`,
			headers, http.StatusOK), &attachment)
		f.send(t, http.MethodPost, base+"/attachments/"+attachment.Attachment.ID+"/action",
			`{"os-complete":null}`, headers, http.StatusNoContent)
		return attachment.Attachment.ID
	}

	first := attach("11111111-1111-4111-8111-111111111111")
	attach("22222222-2222-4222-8222-222222222222")
	shared := show()
	retyped := f.send(t, http.MethodPost, volumeURL+"/action",
		`{"os-retype":{"new_type":"single"}}`, headers, http.StatusBadRequest)
	f.send(t, http.MethodDelete, volumeURL, "", headers, http.StatusBadRequest)
	remaining := f.send(t, http.MethodDelete, base+"/attachments/"+first, "", headers, http.StatusOK)
	partly := show()
	f.send(t, http.MethodDelete, base+"/attachments/"+partly.Attachments[0].AttachmentID, "",
		headers, http.StatusOK)
	detached := show()
	f.send(t, http.MethodPost, volumeURL+"/action", `{"os-retype":{"new_type":"single"}}`,
		headers, http.StatusAccepted)

	assert.True(t, created.Volume.Multiattach)
	assert.Equal(t, "in-use", shared.Status)
	assert.Len(t, shared.Attachments, 2)
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Invalid volume_type passed, retypes affecting "+
		"multiattach are only allowed on available volumes, the specified volume however currently has "+
		"a status of: in-use."), string(retyped))
	assert.Contains(t, string(remaining), "22222222-2222-4222-8222-222222222222")
	assert.Equal(t, "in-use", partly.Status)
	assert.Len(t, partly.Attachments, 1)
	assert.Equal(t, "available", detached.Status)
	assert.Empty(t, detached.Attachments)
	assert.False(t, show().Multiattach)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/db/api.py#L4452-L4499
func TestVolumeTypeColumnFilterWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/types"
	var created struct {
		VolumeType struct {
			ID string `json:"id"`
		} `json:"volume_type"`
	}
	require.NoError(t, json.Unmarshal(f.send(t, http.MethodPost, base, `{"volume_type":{"name":"column"}}`,
		f.admin, http.StatusOK), &created))
	var listed struct {
		VolumeTypes []struct {
			Name string `json:"name"`
		} `json:"volume_types"`
	}

	data := f.send(t, http.MethodGet, base+"?id="+created.VolumeType.ID, "", f.admin, http.StatusOK)

	require.NoError(t, json.Unmarshal(data, &listed))
	require.Len(t, listed.VolumeTypes, 1)
	assert.Equal(t, "column", listed.VolumeTypes[0].Name)
}

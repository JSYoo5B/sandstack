package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/volume/manager.py#L1402-L1488
func TestAttachByAnotherInstanceOnReservedVolumeWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	id := w.create(`"size":1`)
	action := w.project + "/volumes/" + id + "/action"
	w.send(w.token, http.MethodPost, w.project+"/attachments",
		`{"attachment":{"instance_uuid":"6f1d3f5c-8f47-4c4e-9c79-4f5c1f0d8a21","volume_uuid":"`+id+`"}}`,
		http.StatusOK)

	w.send(w.token, http.MethodPost, action,
		`{"os-attach":{"instance_uuid":"0b8f2a9e-52f4-4c1b-9a55-3f0f6d3c6b10","mountpoint":"/dev/vdb"}}`,
		http.StatusAccepted)
	volume := w.volume(id)
	w.send(w.token, http.MethodPost, action, `{"os-begin_detaching":{}}`, http.StatusAccepted)

	assert.Equal(t, "in-use", volume["status"])
	assert.Len(t, volume["attachments"], 1)
	assert.Equal(t, "detaching", w.volume(id)["status"])
}

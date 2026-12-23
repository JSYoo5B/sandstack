package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVolumeMetadataRefusedInBusyStatusWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	volume := wire.volume(t, `{"volume":{"size":1,"metadata":{"a":"1"}}}`)
	path := "/volumes/" + volume

	for _, status := range []string{"maintenance", "uploading"} {
		t.Run(status, func(t *testing.T) {
			code, _, body := request(t, wire.f.instance, http.MethodPost,
				volumePath+"/"+wire.f.adminProject+path+"/action",
				`{"os-reset_status":{"status":"`+status+`"}}`, wire.f.admin)
			require.Equal(t, http.StatusAccepted, code, "%s", body)

			replaced := wire.member(t, http.MethodPut, path+"/metadata", `{"metadata":{}}`, http.StatusBadRequest)
			merged := wire.member(t, http.MethodPost, path+"/metadata", `{"metadata":{}}`, http.StatusBadRequest)
			item := wire.member(t, http.MethodPut, path+"/metadata/a", `{"meta":{"a":"2"}}`, http.StatusBadRequest)
			removed := wire.member(t, http.MethodDelete, path+"/metadata/a", "", http.StatusBadRequest)
			wire.member(t, http.MethodDelete, path+"/metadata/missing", "", http.StatusNotFound)
			_, _, read := request(t, wire.f.instance, http.MethodGet,
				volumePath+"/"+wire.f.project+path+"/metadata", "", wire.f.owner)

			updating := `{"badRequest":{"code":400,"message":"Invalid volume: ` +
				`Updating volume metadata is not allowed for volumes in ` + status + ` status."}}`
			assert.JSONEq(t, updating, string(replaced))
			assert.JSONEq(t, updating, string(merged))
			assert.JSONEq(t, updating, string(item))
			assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Invalid volume: `+
				`Deleting volume metadata is not allowed for volumes in `+status+` status."}}`, string(removed))
			assert.JSONEq(t, `{"metadata":{"a":"1"}}`, string(read))
		})
	}
}

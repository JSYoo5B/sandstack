package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/db/api.py#L2399-L2413
func TestServerAttachmentSortsByUpdateTimeWire(t *testing.T) {
	w := newCompletedOperationsWire(t)
	reserved, attached := w.create(`"size":1`), w.create(`"size":1`)
	w.send(w.token, http.MethodPost, w.project+"/attachments",
		`{"attachment":{"volume_uuid":"`+reserved+`"}}`, http.StatusOK)
	status, _, body := request(t, w.instance, http.MethodPost,
		computePath+"/servers/"+fixtureServerID+"/os-volume_attachments",
		`{"volumeAttachment":{"volumeId":"`+attached+`"}}`, map[string]string{"X-Auth-Token": w.token})
	assert.Equal(t, http.StatusOK, status, "%s", body)

	listed := w.send(w.token, http.MethodGet, w.project+"/attachments?sort_key=updated_at&sort_dir=asc", "",
		http.StatusOK)

	var volumes []string
	for _, item := range listed["attachments"].([]any) {
		volume := item.(map[string]any)["volume_id"].(string)
		if volume == reserved || volume == attached {
			volumes = append(volumes, volume)
		}
	}
	assert.Equal(t, []string{reserved, attached}, volumes)
}

package server_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/base.py#L269-L275
func TestBackupRecordNeedsAReadableUpdateTimeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/backups"

	for id, test := range map[string]struct{ updatedAt, status string }{
		"read":   {`"2020-02-03T04:05:06Z"`, "available"},
		"absent": {`null`, "available"},
		"unread": {`"last week"`, "creating"},
	} {
		record := base64.StdEncoding.EncodeToString([]byte(`{"id":"` + id + `","size":1,"container":null,` +
			`"display_name":null,"display_description":null,"service_metadata":null,"object_count":0,` +
			`"updated_at":` + test.updatedAt + `}`))
		f.send(t, http.MethodPost, base+"/import_record",
			`{"backup-record":{"backup_service":"","backup_url":"`+record+`"}}`, f.admin, http.StatusCreated)
		var shown struct {
			Backup struct {
				Status string `json:"status"`
			} `json:"backup"`
		}
		require.NoError(t, json.Unmarshal(
			f.send(t, http.MethodGet, base+"/"+id, "", f.admin, http.StatusOK), &shown))

		assert.Equal(t, test.status, shown.Backup.Status, id)
	}
}

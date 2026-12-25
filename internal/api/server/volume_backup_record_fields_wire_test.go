package server_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each row changes one field of a readable record. A field that Cinder's backup
// object cannot take leaves the backup creating.
//
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/objects/backup.py#L51-L90
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L1106-L1124
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/fields.py#L339-L598
func TestBackupRecordFieldsAreReadAsCinderReadsThemWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/backups"
	f.send(t, http.MethodPut, volumePath+"/"+f.adminProject+"/os-quota-sets/"+f.adminProject,
		`{"quota_set":{"backups":-1,"backup_gigabytes":-1}}`, f.admin, http.StatusOK)

	for i, test := range []struct{ field, given, shownAs, want string }{
		{"display_name", `"text"`, "name", `"text"`},
		{"display_name", `null`, "name", `null`},
		{"display_name", `7`, "name", `"7"`},
		{"display_name", `1.50`, "name", `"1.5"`},
		{"display_name", `true`, "name", `"True"`},
		{"display_name", `["text"]`, "", ""},
		{"display_description", `7`, "description", `"7"`},
		{"display_description", `{}`, "", ""},
		{"container", `7`, "container", `"7"`},
		{"container", `[]`, "", ""},
		{"snapshot_id", `7`, "snapshot_id", `"7"`},
		{"snapshot_id", `[]`, "", ""},
		{"parent_id", `7`, "is_incremental", `true`},
		{"parent_id", `null`, "is_incremental", `false`},
		{"parent_id", `[]`, "", ""},
		{"service_metadata", `7`, "status", `"available"`},
		{"service_metadata", `{}`, "", ""},
		{"restore_volume_id", `[]`, "", ""},
		{"temp_volume_id", `7`, "status", `"available"`},
		{"temp_volume_id", `[]`, "", ""},
		{"temp_snapshot_id", `[]`, "", ""},
		{"encryption_key_id", `null`, "status", `"available"`},
		{"encryption_key_id", `[]`, "", ""},
		{"volume_id", `7`, "volume_id", `"7"`},
		{"volume_id", `["a"]`, "volume_id", `"['a']"`},
		{"volume_id", `null`, "", ""},
		{"size", `2.9`, "size", `2`},
		{"size", `true`, "size", `1`},
		{"object_count", `5`, "object_count", `5`},
		{"object_count", `" 1_0 "`, "object_count", `10`},
		{"object_count", `2.9`, "object_count", `2`},
		{"object_count", `null`, "object_count", `0`},
		{"object_count", `"2.9"`, "", ""},
		{"object_count", `[]`, "", ""},
		{"num_dependent_backups", `"1"`, "has_dependent_backups", `true`},
		{"num_dependent_backups", `"one"`, "", ""},
		{"data_timestamp", `"2020-02-03T04:05:06Z"`, "data_timestamp", `"2020-02-03T04:05:06.000000"`},
		{"data_timestamp", `null`, "data_timestamp", `null`},
		{"data_timestamp", `1580702706`, "", ""},
		{"created_at", `null`, "created_at", `null`},
		{"created_at", `1580702706`, "", ""},
		{"updated_at", `1580702706`, "", ""},
		{"metadata", `{"a":1,"b":true}`, "metadata", `{"a":"1","b":"True"}`},
		{"metadata", `{"a":null}`, "", ""},
		{"metadata", `null`, "", ""},
		{"metadata", `[]`, "", ""},
		{"parent", `null`, "status", `"available"`},
		{"parent", `{}`, "", ""},
		{"is_incremental", `true`, "", ""},
		{"has_dependent_backups", `false`, "", ""},
		// Cinder drops or replaces these before the object sees them.
		{"status", `[]`, "status", `"available"`},
		{"fail_reason", `[]`, "fail_reason", `null`},
		{"user_id", `[]`, "status", `"available"`},
		{"project_id", `[]`, "status", `"available"`},
		{"deleted", `[]`, "status", `"available"`},
		{"deleted_at", `7`, "status", `"available"`},
		{"host", `[]`, "status", `"available"`},
		{"service", `[]`, "status", `"available"`},
		{"availability_zone", `[]`, "status", `"available"`},
		{"Display_Name", `[]`, "name", `null`},
	} {
		id := "record-" + strconv.Itoa(i)
		status, body := importBackupRecordFields(t, f, id, test.field, test.given)
		require.Equal(t, http.StatusCreated, status, "%s %s: %s", test.field, test.given, body)

		var shown struct {
			Backup map[string]json.RawMessage `json:"backup"`
		}
		showStatus, _, shownBody := request(t, f.instance, http.MethodGet, base+"/"+id, "", map[string]string{
			"X-Auth-Token": f.admin["X-Auth-Token"], "OpenStack-API-Version": "volume 3.43",
		})
		require.Equal(t, http.StatusOK, showStatus, "%s", shownBody)
		require.NoError(t, json.Unmarshal(shownBody, &shown))

		if test.shownAs == "" {
			assert.Equal(t, `"creating"`, string(shown.Backup["status"]), "%s %s", test.field, test.given)
			continue
		}
		assert.Equal(t, `"available"`, string(shown.Backup["status"]), "%s %s", test.field, test.given)
		assert.JSONEq(t, test.want, string(shown.Backup[test.shownAs]), "%s %s", test.field, test.given)
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L606-L608
func TestBackupRecordNeedsANumericSizeWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	malformed := cinderBadRequest("The server could not comply with the request since it is either malformed or " +
		"otherwise incorrect.")

	for _, size := range []string{`"1"`, `null`, `[]`, `{}`} {
		status, body := importBackupRecordFields(t, f, "refused", "size", size)
		assert.Equal(t, http.StatusBadRequest, status, size)
		assert.JSONEq(t, malformed, string(body), size)
	}
	for _, record := range []string{`7`, `null`, `["id","size"]`, `"id and size"`} {
		status, body := importBackupRecordText(t, f, record)
		assert.Equal(t, http.StatusBadRequest, status, record)
		assert.JSONEq(t, malformed, string(body), record)
	}
}

func importBackupRecordFields(t *testing.T, f volumePolicyWireFixture, id, field, value string) (int, []byte) {
	t.Helper()
	fields := map[string]json.RawMessage{
		"id": json.RawMessage(strconv.Quote(id)), "size": json.RawMessage(`1`), "object_count": json.RawMessage(`0`),
	}
	for _, name := range []string{"container", "display_name", "display_description", "service_metadata"} {
		fields[name] = json.RawMessage(`null`)
	}
	fields[field] = json.RawMessage(value)
	record, err := json.Marshal(fields)
	require.NoError(t, err)
	return importBackupRecordText(t, f, string(record))
}

func importBackupRecordText(t *testing.T, f volumePolicyWireFixture, record string) (int, []byte) {
	t.Helper()
	status, _, body := request(t, f.instance, http.MethodPost, volumePath+"/"+f.adminProject+"/backups/import_record",
		`{"backup-record":{"backup_service":"","backup_url":"`+
			base64.StdEncoding.EncodeToString([]byte(record))+`"}}`, f.admin)
	return status, body
}

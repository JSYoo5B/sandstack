package server_test

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/backups"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/contrib/backups.py#L239-L280
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L477-L640
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/manager.py#L976-L1124
func TestGophercloudExportsAndImportsBackupRecord(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	client := adminVolumeClient(t, f)
	ctx := t.Context()
	volume, err := volumes.Create(ctx, client, volumes.CreateOpts{Size: 1}, nil).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/volumes/"+volume.ID+"/complete-create")
	created, err := backups.Create(ctx, client, backups.CreateOpts{VolumeID: volume.ID, Name: "kept"}).Extract()
	require.NoError(t, err)
	completeVolumeControl(t, f, "/_sandstack/volume/backups/"+created.ID+"/complete-create")

	record, err := backups.Export(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	_, err = backups.Import(ctx, client, backups.ImportOpts(*record)).Extract()
	require.ErrorContains(t, err, "Backup already exists in database.")
	require.NoError(t, backups.Delete(ctx, client, created.ID).ExtractErr())
	imported, err := backups.Import(ctx, client, backups.ImportOpts(*record)).Extract()
	require.NoError(t, err)
	shown, err := backups.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)

	assert.Equal(t, created.ID, imported.ID)
	assert.Equal(t, "cinder.backup.drivers.sandstack.SandStackBackupDriver", record.BackupService)
	assert.Contains(t, string(record.BackupURL), `"display_name":"kept"`)
	assert.Equal(t, "available", shown.Status)
	assert.Equal(t, "kept", shown.Name)
	assert.Equal(t, volume.ID, shown.VolumeID)
}

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/backups.py
// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/backup/api.py#L510-L640
func TestBackupRecordImportOutcomesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/backups"
	body := func(service, record string) string {
		data, err := json.Marshal(map[string]any{"backup-record": map[string]string{
			"backup_service": service, "backup_url": base64.StdEncoding.EncodeToString([]byte(record)),
		}})
		require.NoError(t, err)
		return string(data)
	}
	post := func(body string, status int) string {
		return string(f.send(t, http.MethodPost, base+"/import_record", body, f.admin, status))
	}
	failure := func(id string) string {
		return string(f.send(t, http.MethodGet, base+"/"+id, "", f.admin, http.StatusOK))
	}

	assert.JSONEq(t, cinderBadRequest("Invalid input received: Can't parse backup record."),
		post(body("", "nope"), http.StatusBadRequest))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Provided backup record is missing an id"),
		post(body("", `{"size":1}`), http.StatusBadRequest))
	assert.JSONEq(t, cinderBadRequest("Invalid input received: Provided backup record is missing size attribute"),
		post(body("", `{"id":"a"}`), http.StatusBadRequest))
	post(`{"backup-record":{"backup_service":""}}`, http.StatusBadRequest)
	post(`{"backup-record":{"backup_service":"","backup_url":"abc"}}`, http.StatusInternalServerError)
	post(body("", `{"id":"big","size":100000}`), http.StatusRequestEntityTooLarge)

	post(body("other.Driver", `{"id":"foreign","size":1}`), http.StatusCreated)
	post(body("", `{"id":"partial","size":1,"container":null}`), http.StatusCreated)

	assert.Contains(t, failure("foreign"), "cannot find backup service to perform the import. "+
		"Request service other.Driver.")
	assert.Contains(t, failure("partial"), "there are missing fields (display_description, display_name, "+
		"object_count, service_metadata).")
	assert.JSONEq(t, cinderBadRequest("Invalid backup: Backup status must be available and not error."),
		string(f.send(t, http.MethodGet, base+"/foreign/export_record", "", f.admin, http.StatusBadRequest)))

	f.send(t, http.MethodPut, volumePath+"/"+f.adminProject+"/os-services/disable-log-reason",
		`{"host":"sandstack","binary":"cinder-backup"}`, f.admin, http.StatusOK)
	assert.Contains(t, post(body("x", `{}`), http.StatusServiceUnavailable), "Service x could not be found.")
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/backup/manager.py#L1106-L1124
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/fields.py#L573-L579
func TestBackupRecordTimesWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/backups"

	for id, test := range map[string]struct{ createdAt, status, shown string }{
		"date":     {"2020-02-03", "available", "2020-02-03T00:00:00.000000"},
		"zoneless": {"2020-02-03T04:05:06", "available", "2020-02-03T04:05:06.000000"},
		"offset":   {"2020-02-03T04:05:06+0900", "available", "2020-02-02T19:05:06.000000"},
		"unread":   {"last week", "creating", ""},
	} {
		record := base64.StdEncoding.EncodeToString([]byte(`{"id":"` + id + `","size":1,"container":null,` +
			`"display_name":null,"display_description":null,"service_metadata":null,"object_count":0,` +
			`"created_at":"` + test.createdAt + `"}`))
		f.send(t, http.MethodPost, base+"/import_record",
			`{"backup-record":{"backup_service":"","backup_url":"`+record+`"}}`, f.admin, http.StatusCreated)
		var shown struct {
			Backup struct {
				Status    string `json:"status"`
				CreatedAt string `json:"created_at"`
			} `json:"backup"`
		}
		require.NoError(t, json.Unmarshal(
			f.send(t, http.MethodGet, base+"/"+id, "", f.admin, http.StatusOK), &shown))

		assert.Equal(t, test.status, shown.Backup.Status, id)
		if test.shown != "" {
			assert.Equal(t, test.shown, shown.Backup.CreatedAt, id)
		}
	}
}

func TestBackupRecordsAreAdminOnlyWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.project + "/backups"

	assertCinderPolicyRefusal(t, f.send(t, http.MethodPost, base+"/import_record",
		`{"backup-record":{"backup_service":"","backup_url":"e30="}}`, f.owner, http.StatusForbidden),
		"backup:backup-import")
}

func TestImportRecordPathReadsAsBackupID(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	path := volumePath + "/" + f.adminProject + "/backups/import_record"

	assert.Contains(t, string(f.send(t, http.MethodGet, path, "", f.admin, http.StatusNotFound)),
		"Backup import_record could not be found.")
}

func TestDisabledBackupServiceRefusesBackupOperationsWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	project := volumePath + "/" + f.adminProject
	created := f.send(t, http.MethodPost, project+"/volumes", `{"volume":{"size":1}}`, f.admin, http.StatusAccepted)
	var volume struct{ Volume struct{ ID string } }
	require.NoError(t, json.Unmarshal(created, &volume))
	f.send(t, http.MethodPost, project+"/volumes/"+volume.Volume.ID+"/action",
		`{"os-reset_status":{"status":"available"}}`, f.admin, http.StatusAccepted)
	request := `{"backup":{"volume_id":"` + volume.Volume.ID + `"}}`
	var backup struct{ Backup struct{ ID string } }
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodPost, project+"/backups", request, f.admin, http.StatusAccepted), &backup))
	path := project + "/backups/" + backup.Backup.ID
	reset := `{"os-reset_status":{"status":"available"}}`
	f.send(t, http.MethodPost, path+"/action", reset, f.admin, http.StatusAccepted)
	f.send(t, http.MethodPost, project+"/volumes/"+volume.Volume.ID+"/action",
		`{"os-reset_status":{"status":"available"}}`, f.admin, http.StatusAccepted)
	f.send(t, http.MethodPut, project+"/os-services/disable-log-reason",
		`{"host":"sandstack","binary":"cinder-backup"}`, f.admin, http.StatusOK)

	missing := `{"itemNotFound":{"code":404,"message":"Service cinder-backup could not be found."}}`
	for _, call := range []struct{ method, path, body string }{
		{http.MethodPost, path + "/restore", `{"restore":{"volume_id":"` + volume.Volume.ID + `"}}`},
		{http.MethodPost, path + "/action", reset},
		{http.MethodPost, path + "/action", `{"os-force_delete":{}}`},
		{http.MethodDelete, path, ""},
	} {
		assert.JSONEq(t, missing,
			string(f.send(t, call.method, call.path, call.body, f.admin, http.StatusNotFound)))
	}
	var scheduled struct{ Backup struct{ ID string } }
	require.NoError(t, json.Unmarshal(
		f.send(t, http.MethodPost, project+"/backups", request, f.admin, http.StatusAccepted), &scheduled))
	assert.Contains(t,
		string(f.send(t, http.MethodGet, project+"/backups/"+scheduled.Backup.ID, "", f.admin, http.StatusOK)),
		`"status":"error"`)
}

func TestResetStatusLeavesForeignBackupWire(t *testing.T) {
	f := newVolumePolicyWireFixture(t)
	base := volumePath + "/" + f.adminProject + "/backups"
	record := base64.StdEncoding.EncodeToString([]byte(`{"id":"foreign","size":1}`))
	f.send(t, http.MethodPost, base+"/import_record",
		`{"backup-record":{"backup_service":"other.Driver","backup_url":"`+record+`"}}`, f.admin, http.StatusCreated)

	f.send(t, http.MethodPost, base+"/foreign/action",
		`{"os-reset_status":{"status":"available"}}`, f.admin, http.StatusAccepted)

	assert.Contains(t, string(f.send(t, http.MethodGet, base+"/foreign", "", f.admin, http.StatusOK)),
		`"status":"error"`)
}

package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/cinder/blob/a04d1ae208d2fb1273064cce13d83e2756fc598f/cinder/api/schemas/backups.py
func TestVolumeBackupSchemaWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	project := volumePath + "/" + volumeProjectID(t, provider)
	const prefix = `{"badRequest":{"code":400,"message":"`

	for _, test := range []struct{ path, body, message string }{
		{"/backups", `{}`, `'backup' is a required property`},
		{"/backups", `{"backup":{}}`,
			`Invalid input for field/attribute backup. Value: {}. 'volume_id' is a required property`},
		{"/backups", `{"backup":{"volume_id":"x"}}`,
			`Invalid input for field/attribute volume_id. Value: x. 'x' is not a 'uuid'`},
		{"/backups", `{"backup":{"volume_id":"` + fixtureVolumeID + `","bogus":1}}`,
			`Invalid input for field/attribute backup. Value: {'volume_id': '` + fixtureVolumeID +
				`', 'bogus': 1}. Additional properties are not allowed ('bogus' was unexpected)`},
		{"/backups/missing/restore", `{}`, `'restore' is a required property`},
		{"/backups/missing/restore", `{"restore":{"volume_id":1}}`,
			`Invalid input for field/attribute volume_id. Value: 1. 1 is not valid under any of the given schemas`},
	} {
		status, _, body := request(t, instance, http.MethodPost, project+test.path, test.body,
			map[string]string{"X-Auth-Token": provider.Token()})

		assert.Equal(t, http.StatusBadRequest, status, "%s %s", test.path, test.body)
		assert.JSONEq(t, prefix+test.message+`"}}`, string(body), "%s %s", test.path, test.body)
	}

	status, _, body := request(t, instance, http.MethodPost, project+"/backups/missing/restore",
		`{"restore":null}`, map[string]string{"X-Auth-Token": provider.Token()})

	assert.Equal(t, http.StatusInternalServerError, status, "%s", body)
}

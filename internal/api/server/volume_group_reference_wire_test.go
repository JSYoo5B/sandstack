package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/v3/volumes.py#L423-L446
func TestVolumeCreateFailsOnAListOfResourceIDsWire(t *testing.T) {
	wire := newGroupWire(t)

	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"volume":{"size":1,"group_id":["a","b"]}}`, http.StatusInternalServerError},
		{`{"volume":{"size":1,"group_id":[1,null]}}`, http.StatusInternalServerError},
		{`{"volume":{"size":1,"backup_id":["a","b"]}}`, http.StatusInternalServerError},
		{`{"volume":{"size":1,"volume_type":"missing","group_id":["a","b"]}}`, http.StatusNotFound},
		{`{"volume":{"size":1,"group_id":"g1","backup_id":["a","b"]}}`, http.StatusNotFound},
		{`{"volume":{"size":1,"group_id":["a"]}}`, http.StatusBadRequest},
		{`{"volume":{"size":1,"group_id":{"a":"b"}}}`, http.StatusBadRequest},
	} {
		status, _, body := wire.call(http.MethodPost, "/volumes", "3.12", test.body)

		assert.Equal(t, test.status, status, "%s: %s", test.body, body)
		if test.status == http.StatusInternalServerError {
			assert.Contains(t, string(body), "The server has either erred or is incapable of performing the requested operation.")
		}
	}
}

// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/volume/api.py#L286-L296
// https://github.com/openstack/oslo.versionedobjects/blob/903ba23765c8024caa81766fe6965263c90bd09a/oslo_versionedobjects/base.py#L490-L509
func TestVolumeCreatePrintsTheTypeAGroupRefusesWire(t *testing.T) {
	wire := genericGroupWire{newVolumePolicyWireFixture(t)}
	group := wire.group(t, wire.groupType(t, "ordinary"))
	typeID := createdResourceID(t, "volume_type", wire.admin(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"fast","description":"d","extra_specs":{"b":"2","a":"1"}}}`, http.StatusOK))
	privateID := createdResourceID(t, "volume_type", wire.admin(t, http.MethodPost, "/types",
		`{"volume_type":{"name":"private","os-volume-type-access:is_public":false}}`, http.StatusOK))
	wire.admin(t, http.MethodPost, "/types/"+privateID+"/action",
		fmt.Sprintf(`{"addProjectAccess":{"project":%q}}`, wire.f.project), http.StatusAccepted)

	for name, fields := range map[string]string{
		"fast": `description='d',extra_specs=\{a='1',b='2'\},id=` + typeID + `,is_public=True,name='fast'`,
		"private": `description=None,extra_specs=\{\},id=` + privateID +
			`,is_public=False,name='private'`,
	} {
		data := wire.member(t, http.MethodPost, "/volumes",
			fmt.Sprintf(`{"volume":{"size":1,"volume_type":%q,"group_id":%q}}`, name, group), http.StatusBadRequest)

		var fault struct {
			BadRequest struct {
				Message string `json:"message"`
			} `json:"badRequest"`
		}
		require.NoError(t, json.Unmarshal(data, &fault))
		assert.Regexp(t, `^Invalid input received: Invalid volume_type provided: VolumeType\(`+
			`created_at=[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z,deleted=False,deleted_at=None,`+fields+
			`,projects=\[\],qos_specs=<\?>,qos_specs_id=None,updated_at=None\) `+
			`\(requested type must be supported by this group\)\.$`, fault.BadRequest.Message)
	}
}

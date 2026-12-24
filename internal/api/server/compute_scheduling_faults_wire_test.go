package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type schedulingFault struct {
	Status string `json:"status"`
	Fault  struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"fault"`
}

func (f flavorConstraintFixture) fault(t *testing.T, serverID string) schedulingFault {
	t.Helper()
	status, _, body := computeVersionCall(t, f.instance, f.token, "2.1", http.MethodGet, "/servers/"+serverID, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var shown struct {
		Server schedulingFault `json:"server"`
	}
	require.NoError(t, json.Unmarshal(body, &shown))
	return shown.Server
}

// eventDetails returns the details of each event of the server's newest action.
func (f flavorConstraintFixture) eventDetails(t *testing.T, serverID string) map[string]string {
	t.Helper()
	path := "/servers/" + serverID + "/os-instance-actions"
	_, _, body := computeVersionCall(t, f.instance, f.admin, "2.84", http.MethodGet, path, "")
	var listed struct {
		Actions []struct {
			RequestID string `json:"request_id"`
		} `json:"instanceActions"`
	}
	require.NoError(t, json.Unmarshal(body, &listed), "%s", body)
	require.NotEmpty(t, listed.Actions, "%s", body)
	_, _, body = computeVersionCall(t, f.instance, f.admin, "2.84", http.MethodGet,
		path+"/"+listed.Actions[0].RequestID, "")
	var shown struct {
		Action struct {
			Events []struct{ Event, Details string } `json:"events"`
		} `json:"instanceAction"`
	}
	require.NoError(t, json.Unmarshal(body, &shown), "%s", body)
	details := map[string]string{}
	for _, event := range shown.Action.Events {
		details[event.Event] = event.Details
	}
	return details
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/scheduler/utils.py#L185-L203
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L1703-L1712
func TestNovaSchedulerRefusesGuestSettingsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	for _, test := range []struct {
		name          string
		flavor, image specs
		code          int
		message       string
	}{
		{"tpm-version", specs{"hw:tpm_version": "3.0"}, nil, 400,
			"Invalid TPM version '3.0'. Allowed values: 1.2, 2.0."},
		{"tpm-model", specs{"hw:tpm_version": "2.0", "hw:tpm_model": "tpm-x"}, nil, 400,
			"Invalid TPM model 'tpm-x'. Allowed values: tpm-tis, tpm-crb."},
		{"tpm-crb", specs{"hw:tpm_version": "1.2", "hw:tpm_model": "tpm-crb"}, nil, 400,
			"TPM model CRB is only valid with TPM version 2.0."},
		{"tpm-conflict", specs{"hw:tpm_version": "2.0"}, specs{"hw_tpm_version": "1.2"}, 500,
			"Flavor tpm-conflict-name has hw:tpm_version extra spec explicitly set to 2.0, conflicting with image " +
				"guest which has hw_tpm_version explicitly set to 1.2."},
		{"secure-boot", specs{"os:secure_boot": "maybe"}, nil, 400,
			"Invalid secure boot policy 'maybe'. Allowed values: required, disabled, optional."},
		{"secure-boot-conflict", specs{"os:secure_boot": "required"}, specs{"os_secure_boot": "disabled"}, 500,
			"Flavor secure-boot-conflict-name has os:secure_boot extra spec explicitly set to required, conflicting " +
				"with image guest which has os_secure_boot explicitly set to disabled."},
		{"address-mode", specs{"hw:maxphysaddr_mode": "wide"}, nil, 400,
			"Invalid Maxphyaddr mode 'wide'. Allowed values: passthrough, emulate."},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture.flavor(t, test.name, test.flavor)
			imageID := fixture.image(t, "guest", test.image)

			serverID := fixture.bootImage(t, test.name, imageID)

			server := fixture.fault(t, serverID)
			assert.Equal(t, "ERROR", server.Status)
			assert.Equal(t, test.code, server.Fault.Code)
			assert.Equal(t, test.message, server.Fault.Message)
			assert.Equal(t, map[string]string{"conductor_schedule_and_build_instances": test.message},
				fixture.eventDetails(t, serverID))
			fixture.deleteServer(t, serverID)
		})
	}
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/conductor/manager.py#L441-L459
func TestNovaSchedulerRefusesResizeSettingsWire(t *testing.T) {
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "plain", nil)
	fixture.flavor(t, "sound", specs{"hw:sound_model": "usb"})
	serverID := fixture.bootImage(t, "plain", fixture.image(t, "guest", specs{"hw_sound_model": "virtio"}))
	const message = "Flavor sound-name has hw:sound_model extra spec explicitly set to usb, conflicting with image " +
		"guest which has hw_sound_model explicitly set to virtio."

	status, _, body := fixture.act(t, serverID, `{"resize":{"flavorRef":"sound"}}`)

	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Equal(t, "ACTIVE", fixture.fault(t, serverID).Status)
	assert.Equal(t, map[string]string{"cold_migrate": message, "conductor_migrate_server": message},
		fixture.eventDetails(t, serverID))
	status, _, body = fixture.adminAct(t, serverID, `{"os-resetState":{"state":"error"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	assert.Equal(t, message, fixture.fault(t, serverID).Fault.Message)
	assert.Equal(t, 500, fixture.fault(t, serverID).Fault.Code)
}

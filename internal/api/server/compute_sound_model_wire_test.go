package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/virt/hardware.py#L3191-L3212
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/compute/api.py#L1074-L1091
func TestNovaSoundModelConflictWire(t *testing.T) {
	const conflict = "Flavor sound-name has hw:sound_model extra spec explicitly set to usb, conflicting with image " +
		"virtio which has hw_sound_model explicitly set to virtio."
	fixture := newFlavorConstraintFixture(t)
	fixture.flavor(t, "sound", specs{"hw:sound_model": "usb"})
	fixture.flavor(t, "unknown-sound", specs{"hw:sound_model": "gramophone"})
	matching := fixture.image(t, "usb", specs{"hw_sound_model": "usb"})
	conflicting := fixture.image(t, "virtio", specs{"hw_sound_model": "virtio"})
	create := func(flavorID, imageID string) (int, http.Header, []byte) {
		t.Helper()
		return computeVersionCall(t, fixture.instance, fixture.token, "2.1", http.MethodPost, "/servers",
			`{"server":{"name":"web","flavorRef":"`+flavorID+`","imageRef":"`+imageID+`"}}`)
	}

	status, headers, body := create("sound", conflicting)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", conflict, status, headers, body)

	serverID := fixture.bootImage(t, "sound", matching)
	status, headers, body = fixture.act(t, serverID, `{"rebuild":{"imageRef":"`+conflicting+`"}}`)
	requireNovaMessage(t, http.StatusBadRequest, "badRequest", conflict, status, headers, body)

	status, _, body = create("unknown-sound", fixtureImageID)
	require.Equal(t, http.StatusInternalServerError, status, "%s", body)
	assert.Contains(t, novaFaultMessage(t, body, "computeFault"), "<class 'nova.exception.Invalid'>")
}

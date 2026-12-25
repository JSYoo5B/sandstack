package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A flavor has no update time until its description changes.
//
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/flavor.py#L504-L513
// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/objects/flavor.py#L640-L653
func TestNovaFlavorsSortByUpdateTimeWire(t *testing.T) {
	instance := startServer(t, "")
	keepTwoFlavors(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	first := func() string {
		t.Helper()
		status, _, body := computeVersionCall(t, instance, admin, "2.55", http.MethodGet,
			"/flavors?sort_key=updated_at&sort_dir=desc&limit=1", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		listed := decodeComputeList(t, body, "flavors")
		require.Len(t, listed, 1)
		var id string
		require.NoError(t, json.Unmarshal(listed[0]["id"], &id))
		return id
	}
	require.Equal(t, "2", first())

	status, _, body := computeVersionCall(t, instance, admin, "2.55", http.MethodPut, "/flavors/1",
		`{"flavor":{"description":"changed"}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)

	assert.Equal(t, "1", first())
}

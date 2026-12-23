package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/servers.py#L1000-L1034
func TestNovaPinnedZoneUpdateWire(t *testing.T) {
	instance := startServer(t, "")
	token, _ := primaryComputeToken(t, instance)
	path := "/servers/" + fixtureServerID
	update := func(version, fields string) (int, http.Header, []byte) {
		return computeVersionCall(t, instance, token, version, http.MethodPut, path, `{"server":{`+fields+`}}`)
	}
	read := func(body []byte, field string) string {
		return string(decodeComputeObject(t, body, "server")[field])
	}
	_, _, original := computeVersionCall(t, instance, token, "2.104", http.MethodGet, path, "")
	var zone string
	require.NoError(t, json.Unmarshal(decodeComputeObject(t, original, "server")["OS-EXT-AZ:availability_zone"], &zone))
	require.NotEmpty(t, zone)

	earlyStatus, _, early := update("2.103", `"pinned_availability_zone":null`)
	emptyStatus, _, empty := update("2.104", `"pinned_availability_zone":""`)
	wrongStatus, wrongHeaders, wrong := update("2.104", `"pinned_availability_zone":"other","name":"ignored"`)
	pinStatus, _, pinned := update("2.104", `"pinned_availability_zone":"`+zone+`"`)
	againStatus, _, again := update("2.104", `"pinned_availability_zone":"`+zone+`"`)
	changeStatus, changeHeaders, changed := update("2.104", `"pinned_availability_zone":"other"`)
	unpinStatus, _, unpinned := update("2.104", `"pinned_availability_zone":null`)

	assert.Equal(t, http.StatusBadRequest, earlyStatus, "%s", early)
	assert.Equal(t, http.StatusBadRequest, emptyStatus, "%s", empty)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Server can only be pinned to its current availability zone '"+zone+"', but 'other' was requested.",
		wrongStatus, wrongHeaders, wrong)
	require.Equal(t, http.StatusOK, pinStatus, "%s", pinned)
	assert.Equal(t, `"`+zone+`"`, read(pinned, "pinned_availability_zone"))
	assert.Equal(t, read(original, "name"), read(pinned, "name"))
	assert.Equal(t, read(original, "updated"), read(pinned, "updated"))
	require.Equal(t, http.StatusOK, againStatus, "%s", again)
	requireNovaMessage(t, http.StatusConflict, "conflictingRequest",
		"Cannot change pinned availability zone directly. Unpin first by setting pinned_availability_zone to null.",
		changeStatus, changeHeaders, changed)
	require.Equal(t, http.StatusOK, unpinStatus, "%s", unpinned)
	assert.Equal(t, `null`, read(unpinned, "pinned_availability_zone"))
}

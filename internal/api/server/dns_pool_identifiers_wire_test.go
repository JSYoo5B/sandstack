package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Designate's zone takes an integer as a pool ID. Its policy is checked next,
// and only the database refuses the value.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/tests/functional/api/v2/test_zones.py#L628-L657
func TestDNSIntegerPoolReachesTheDatabaseWire(t *testing.T) {
	w := newDNSWire(t)
	zone := "/zones/" + w.createZone("example.com.")
	move := zone + "/tasks/pool_move"
	before, _ := w.send(http.MethodGet, zone, "", http.StatusOK)

	for _, pool := range []string{`"12345"`, "12345"} {
		body := `{"pool_id":` + pool + `}`
		denied, _ := w.send(http.MethodPost, move, body, http.StatusForbidden)
		moved, _ := w.admin().send(http.MethodPost, move, body, http.StatusInternalServerError,
			"X-Auth-All-Projects", "true")
		updated, _ := w.send(http.MethodPatch, zone, body, http.StatusInternalServerError)

		assert.Equal(t, "forbidden", denied["type"], pool)
		assert.Equal(t, "unknown", moved["type"], pool)
		assert.Equal(t, "unknown", updated["type"], pool)
	}
	malformed, _ := w.send(http.MethodPost, move, `{"pool_id":"poolA"}`, http.StatusBadRequest)
	after, _ := w.send(http.MethodGet, zone, "", http.StatusOK)

	assert.Equal(t, "invalid_object", malformed["type"])
	assert.Equal(t, before, after)
}

// The names below /zones are controllers. Those that create something need a
// zone ID, so POST finds nothing there, while other changes have no operation.
//
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/tests/functional/api/v2/test_zone_recordsets.py#L307-L321
func TestDNSZoneControllersWithoutAZoneWire(t *testing.T) {
	w := newDNSWire(t)

	for path, post := range map[string]int{
		"/zones/recordsets":  http.StatusNotFound,
		"/zones/shares":      http.StatusNotFound,
		"/zones/nameservers": http.StatusMethodNotAllowed,
	} {
		w.send(http.MethodGet, path, "", http.StatusNotFound)
		w.send(http.MethodPost, path, "{}", post)
		w.send(http.MethodPut, path, "{}", http.StatusMethodNotAllowed)
		w.send(http.MethodPatch, path, "{}", http.StatusMethodNotAllowed)
		w.send(http.MethodDelete, path, "", http.StatusMethodNotAllowed)
	}
}

package server_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L237-L252
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/secrets.py#L361-L391
func TestSecretTimesOutsideTheCalendarWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", `{"name":"kept"}`)

	for _, value := range []string{"0001-01-01T00:00:00+01:00", "9999-12-31T23:59:59-01:00"} {
		k.send(t, http.MethodPost, "/secrets", `{"expiration":"`+value+`"}`, http.StatusInternalServerError)
	}
	after := k.read(t, "/secrets?created="+url.QueryEscape("gt:0001-01-01T00:00:00+01:00"))
	before := k.read(t, "/secrets?created="+url.QueryEscape("gt:9999-12-31T23:59:59-01:00"))

	assert.Len(t, after["secrets"], 1, secret)
	assert.Empty(t, before["secrets"])
}

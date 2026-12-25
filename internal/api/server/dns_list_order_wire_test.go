package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/adapters/api_v2/base.py#L32-L50
func TestDNSListsNameTheirItemsBeforeTheLinksWire(t *testing.T) {
	w := newDNSWire(t)
	admin := w.admin()
	admin.send(http.MethodPost, "/tlds", `{"name":"com","description":"a <b> & c"}`, http.StatusCreated)

	for path, prefix := range map[string]string{
		"/tlds":                `{"tlds":[{`,
		"/tsigkeys":            `{"tsigkeys":[],"links":{"self":`,
		"/zones/tasks/imports": `{"imports":[],"links":{"self":`,
	} {
		status, _, body := request(t, w.instance, http.MethodGet, dnsPath+path, "",
			map[string]string{"X-Auth-Token": admin.token})
		require.Equal(t, http.StatusOK, status, "%s", body)
		assert.Contains(t, string(body[:len(prefix)]), prefix)
		assert.NotContains(t, string(body), `\u003c`)
	}
}

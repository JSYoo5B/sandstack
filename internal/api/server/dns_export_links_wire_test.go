package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Designate links an import to its zone, but an export only to itself and,
// once it is complete, to its file.
// https://github.com/openstack/designate/blob/3efefa27fd3840492730a4e8d0381f155eeb305a/designate/objects/adapters/api_v2/zone_export.py#L46-L66
func TestDNSExportLinksWire(t *testing.T) {
	w := newDNSWire(t)
	zone := "/zones/" + w.createZone("example.com.")

	accepted, _ := w.send(http.MethodPost, zone+"/tasks/export", "", http.StatusAccepted)
	path := dnsExports + "/" + accepted["id"].(string)
	complete, _ := w.send(http.MethodGet, path, "", http.StatusOK)
	list, _ := w.send(http.MethodGet, dnsExports, "", http.StatusOK)

	self := w.instance.URL + dnsPath + path
	links := map[string]any{"self": self, "export": self + "/export"}
	assert.Equal(t, map[string]any{"self": self}, accepted["links"])
	assert.Equal(t, links, complete["links"])
	assert.Equal(t, links, list["exports"].([]any)[0].(map[string]any)["links"])
}

package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServicesFailOnValuesTheirColumnsCannotHold(t *testing.T) {
	instance := startServer(t, "")
	admin := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	const networks = "/network/v2.0/"
	host := strings.Repeat("h", 255)
	port := func(host string) string {
		return `{"port":{"network_id":"` + fixtureNetworkID + `","binding:host_id":"` + host + `"}}`
	}
	pool := func(quota string) string {
		return `{"subnetpool":{"name":"pool","prefixes":["10.0.0.0/8"],"default_quota":` + quota + `}}`
	}
	tunnel := func(id string) string {
		return `{"network":{"provider:network_type":"geneve","provider:segmentation_id":` + id + `}}`
	}
	profile := func(length int) string {
		return `{"service_profile":{"metainfo":"` + strings.Repeat("m", length) + `"}}`
	}
	credential := func(user, kind string) string {
		return `{"credential":{"blob":"b","user_id":"` + user + `","type":"` + kind + `"}}`
	}
	property := func(length int) string { return `{"note":"` + strings.Repeat("n", length) + `"}` }

	for name, test := range map[string]struct{ path, held, refused string }{
		"port host":       {networks + "ports", port(host), port(host + "h")},
		"pool quota":      {networks + "subnetpools", pool("2147483647"), pool("2147483648")},
		"tunnel":          {networks + "networks", tunnel("2147483647"), tunnel("2147483648")},
		"profile":         {networks + "service_profiles", profile(4096), profile(4097)},
		"credential user": {identityPath + "/credentials", credential(host[:64], "a"), credential(host[:65], "a")},
		"credential type": {identityPath + "/credentials", credential("u", host), credential("u", host+"h")},
		"image property":  {imagesPath, property(65535), property(65536)},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, data := request(t, instance, http.MethodPost, test.path, test.held, admin)
			require.Equal(t, http.StatusCreated, status, "%.300s", data)

			status, _, data = request(t, instance, http.MethodPost, test.path, test.refused, admin)

			assert.Equal(t, http.StatusInternalServerError, status, "%.300s", data)
		})
	}
}

func TestBarbicanFailsOnQuotaItsColumnCannotHold(t *testing.T) {
	wire := newKeyManagerWire(t)
	admin := wire.as(issueAdminToken(t, wire.instance, "").ID)
	content := map[string]string{"Content-Type": "application/json"}

	admin.send(t, http.MethodPut, "/project-quotas/p", `{"project_quotas":{"secrets":2147483647}}`,
		http.StatusNoContent, content)
	_, data := admin.send(t, http.MethodPut, "/project-quotas/p", `{"project_quotas":{"secrets":2147483648}}`,
		http.StatusInternalServerError, content)

	assert.Contains(t, string(data), "Project Quotas failure seen - please contact site administrator.")
}

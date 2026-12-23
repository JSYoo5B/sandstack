package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJournalAndFaultControlsFollowTheServedPathOfEverySpelling(t *testing.T) {
	instance := startServer(t, "")
	scoped := authenticate(t, instance)
	projectID := tokenProjectID(t, scoped)
	admin := map[string]string{"X-SandStack-Admin-Token": adminToken}

	for _, scenario := range []struct {
		control, path, route string
	}{
		{"/network/projects/", "/network/v2.0/qos/networks.json", "/network/v2.0/networks"},
		{"/network/projects/", "/network/v2.0/qos/ports", "/network/v2.0/ports"},
		{"/network/projects/", "/network/v2.0/subnets.json", "/network/v2.0/subnets"},
		{"/image/projects/", "/image/v2.9/images", "/image/v2/images"},
		{"/volume/projects/", "/volume/v3/" + projectID + "/volumes", "/volume/v3/{projectID}/volumes"},
	} {
		control := "/_sandstack" + scenario.control + projectID + "/unavailable-list"
		switch scenario.route {
		case "/network/v2.0/ports":
			control = "/_sandstack" + scenario.control + projectID + "/ports/unavailable-list"
		case "/network/v2.0/subnets":
			control = "/_sandstack" + scenario.control + projectID + "/subnets/unavailable-list"
		}
		status, _, body := request(t, instance, http.MethodPut, control, "", admin)
		require.Equal(t, http.StatusNoContent, status, "%s", body)

		status, _ = networkPolicySend(t, instance, http.MethodGet, scenario.path, "", scoped.Token())

		assert.Equal(t, http.StatusServiceUnavailable, status, scenario.path)
		_, _, body = request(t, instance, http.MethodGet, "/_sandstack/requests", "", admin)
		var journal struct {
			Requests []struct {
				Route  string `json:"route"`
				Status int    `json:"status"`
			} `json:"requests"`
		}
		require.NoError(t, json.Unmarshal(body, &journal))
		require.NotEmpty(t, journal.Requests)
		last := journal.Requests[len(journal.Requests)-1]
		assert.Equal(t, scenario.route, last.Route, scenario.path)
		assert.Equal(t, http.StatusServiceUnavailable, last.Status, scenario.path)
	}
}

package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/common/utils.py#L418-L460
func TestKeystoneEndpointURLConversionsWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	service := createGrantResource(t, instance, admin, "service", `{"service":{"type":"formatted"}}`)
	create := func(url string) (int, []byte) {
		return keystoneRequest(t, instance, admin, http.MethodPost, "/endpoints",
			fmt.Sprintf(`{"endpoint":{"service_id":%q,"interface":"public","url":%q}}`, service, url))
	}

	for _, url := range []string{"http://host/$(project_id)d", "http://host/$(project_id)c"} {
		status, data := create(url)
		assert.Equal(t, http.StatusBadRequest, status, "%s: %s", url, data)
	}
	status, data := create("http://host/$(project_id).4s/$(user_id)r/$(project_id)34s")
	require.Equal(t, http.StatusCreated, status, "%s", data)

	status, data = keystoneRequest(t, instance, admin, http.MethodGet, "/auth/catalog", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	var body struct {
		Catalog []struct {
			ID        string `json:"id"`
			Endpoints []struct {
				URL string `json:"url"`
			} `json:"endpoints"`
		} `json:"catalog"`
	}
	require.NoError(t, json.Unmarshal(data, &body))
	var urls []string
	for _, listed := range body.Catalog {
		if listed.ID == service {
			for _, endpoint := range listed.Endpoints {
				urls = append(urls, endpoint.URL)
			}
		}
	}
	assert.Equal(t, []string{fmt.Sprintf("http://host/%s/'%s'/%34s",
		bootstrapProjectID[:4], bootstrapAdminUserID, bootstrapProjectID)}, urls)
}

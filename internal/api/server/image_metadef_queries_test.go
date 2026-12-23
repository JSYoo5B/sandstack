package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageMetadefQueriesAndFailuresWire(t *testing.T) {
	instance := startServerWithSecondFixture(t, "")
	auth := map[string]string{"X-Auth-Token": issueAdminToken(t, instance, "").ID}
	create := map[string]string{"X-Auth-Token": auth["X-Auth-Token"], "Content-Type": "application/json"}
	namespaces := "/image/v2/metadefs/namespaces"
	status, _, body := request(t, instance, http.MethodPost, namespaces, `{"namespace":"queried"}`, create)
	require.Equal(t, http.StatusCreated, status, "%s", body)

	for _, path := range []string{
		namespaces + "?resource_types=%zz;x", namespaces + "/queried?resource_type=%zz",
		namespaces + "/queried/objects?marker=%zz", namespaces + "/queried/tags?visibility=%",
	} {
		status, _, body = request(t, instance, http.MethodGet, path, "", auth)

		if path == namespaces+"/queried/tags?visibility=%" {
			assert.Equal(t, "Invalid visibility value: %", glanceErrorMessage(t, body))
			continue
		}
		assert.Equal(t, http.StatusOK, status, "%s: %s", path, body)
	}

	for _, path := range []string{
		namespaces + "?limit=x", namespaces + "?sort_key=size", namespaces + "/queried?verbose=1",
		namespaces + "/queried/tags?sort_key=size",
	} {
		status, _, body = request(t, instance, http.MethodGet, path, "", auth)

		assert.Equal(t, http.StatusInternalServerError, status, "%s: %s", path, body)
		assert.Equal(t, "The server has either erred or is incapable of performing the requested operation.",
			glanceErrorMessage(t, body), path)
	}
}

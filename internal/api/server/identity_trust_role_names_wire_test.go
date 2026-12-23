package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrustRoleSelectionAndAdminAccess(t *testing.T) {
	instance := startServer(t, "")
	parties := wireTrustSetup(t, instance)
	admin := issueAdminToken(t, instance, "").ID

	t.Run("project administrator", func(t *testing.T) {
		status, data := keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath, parties.body(""))
		require.Equal(t, http.StatusCreated, status, "%s", data)
		var created struct {
			Trust struct {
				ID string `json:"id"`
			} `json:"trust"`
		}
		require.NoError(t, json.Unmarshal(data, &created))

		read, _ := keystoneRequest(t, instance, admin, http.MethodGet, trustsPath+"/"+created.Trust.ID, "")
		deleted, _ := keystoneRequest(t, instance, admin, http.MethodDelete, trustsPath+"/"+created.Trust.ID, "")

		assert.Equal(t, http.StatusOK, read)
		assert.Equal(t, http.StatusNoContent, deleted)
	})

	t.Run("repeated role", func(t *testing.T) {
		status, data := keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath,
			parties.body(`,"roles":[{"name":"member"},{"name":"member"}]`))

		assert.Equal(t, http.StatusConflict, status, "%s", data)
		assert.Contains(t, string(data), "Conflict occurred attempting to store trust - Duplicate entry found with ID ")
	})

	t.Run("name shared with a domain role", func(t *testing.T) {
		status, data := keystoneRequest(t, instance, admin, http.MethodPost, "/roles",
			`{"role":{"name":"member","domain_id":"default"}}`)
		require.Equal(t, http.StatusCreated, status, "%s", data)

		status, data = keystoneRequest(t, instance, parties.member, http.MethodPost, trustsPath,
			parties.body(`,"roles":[{"name":"member"}]`))

		assert.Equal(t, http.StatusBadRequest, status, "%s", data)
		assert.Contains(t, string(data), "There are multiple role entities named 'member'. "+
			"Please use ID instead of names to resolve the ambiguity.")
	})
}

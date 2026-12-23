package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/common.py#L972-L1004
func TestApplicationCredentialAndAccessRuleListLimits(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	user := "/identity/v3/users/" + tokenUserID(t, provider)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	for _, name := range []string{"first", "second"} {
		status, _, body := request(t, instance, http.MethodPost, user+"/application_credentials",
			`{"application_credential":{"name":"`+name+`","access_rules":`+
				`[{"service":"compute","method":"GET","path":"/v2.1/`+name+`"}]}}`, auth)
		require.Equal(t, http.StatusCreated, status, string(body))
	}

	for collection, path := range map[string]string{
		"application_credentials": user + "/application_credentials",
		"access_rules":            user + "/access_rules",
	} {
		t.Run(collection, func(t *testing.T) {
			if collection == "application_credentials" {
				status, _, body := request(t, instance, http.MethodGet, path+"?limit=1", "", auth)
				assert.Equal(t, http.StatusInternalServerError, status, string(body))

				status, _, body = request(t, instance, http.MethodGet, path+"?limit=2", "", auth)
				assert.Equal(t, http.StatusOK, status, string(body))
				assert.NotContains(t, string(body), "truncated")

				return
			}

			status, _, body := request(t, instance, http.MethodGet, path+"?limit=1", "", auth)

			require.Equal(t, http.StatusOK, status, string(body))
			var page map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &page))
			var items []struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(page[collection], &items))
			require.Len(t, items, 1)
			assert.JSONEq(t, `true`, string(page["truncated"]))
			assert.Contains(t, string(page["links"]), "limit=1")
			assert.Contains(t, string(page["links"]), "marker="+items[0].ID)

			status, _, body = request(t, instance, http.MethodGet, path+"?limit=two", "", auth)

			assert.Equal(t, http.StatusInternalServerError, status, string(body))
		})
	}
}

func TestApplicationCredentialRepeatedRoleAndNameConflicts(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	path := "/identity/v3/users/" + tokenUserID(t, provider) + "/application_credentials"
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	status, _, body := request(t, instance, http.MethodPost, path,
		`{"application_credential":{"name":"ci","roles":[{"name":"member"},{"name":"member"}]}}`, auth)

	assert.Equal(t, http.StatusConflict, status, string(body))
	assert.Contains(t, string(body),
		"Conflict occurred attempting to store application_credential - Duplicate entry found with name ci.")
}

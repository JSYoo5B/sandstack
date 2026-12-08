package conformance

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Domain configurations are stored documents; this scenario does not apply an
// identity driver or contact the directory described by a document.
func identityDomainConfig(t *testing.T, env *Env) {
	identity := env.Admin().Identity()
	member := env.Primary().Identity()
	domain := env.AdminDomain("domain-config")
	path := []string{"domains", domain.ID, "config"}
	url := identity.ServiceURL(path...)
	env.Cleanup("domain configuration", func(ctx context.Context) error {
		_, err := identity.Delete(ctx, url, &gophercloud.RequestOpts{OkCodes: []int{http.StatusNoContent}})
		return err
	})

	request := func(client *gophercloud.ServiceClient, method string, suffix []string, config map[string]any, status int) map[string]any {
		t.Helper()
		parts := append(append([]string{}, path...), suffix...)
		opts := &gophercloud.RequestOpts{OkCodes: []int{status}}
		if config != nil {
			opts.JSONBody = map[string]any{"config": config}
		}
		var response struct {
			Config map[string]any `json:"config"`
		}
		if status == http.StatusOK || status == http.StatusCreated {
			if method != http.MethodHead {
				opts.JSONResponse = &response
			}
		}
		_, err := client.Request(env.Ctx(), method, client.ServiceURL(parts...), opts)
		require.NoError(t, err, "%s domain configuration %v", method, suffix)
		return response.Config
	}

	request(identity, http.MethodGet, nil, nil, http.StatusNotFound)
	initial := map[string]any{
		"identity": map[string]any{"list_limit": 17},
		"ldap": map[string]any{
			"url": "ldap://directory.example.test", "password": "conformance-directory-secret",
		},
	}
	created := request(identity, http.MethodPut, nil, initial, http.StatusCreated)
	expected := map[string]any{
		"identity": map[string]any{"list_limit": json.Number("17")},
		"ldap":     map[string]any{"url": "ldap://directory.example.test"},
	}
	assert.Equal(t, expected, created)
	assert.Equal(t, expected, request(identity, http.MethodGet, nil, nil, http.StatusOK))
	assert.Equal(t, map[string]any{"ldap": expected["ldap"]},
		request(identity, http.MethodGet, []string{"ldap"}, nil, http.StatusOK))
	assert.Equal(t, expected["ldap"],
		request(identity, http.MethodGet, []string{"ldap", "url"}, nil, http.StatusOK))
	request(identity, http.MethodGet, []string{"ldap", "password"}, nil, http.StatusNotFound)
	request(identity, http.MethodHead, []string{"ldap", "url"}, nil, http.StatusOK)
	request(identity, http.MethodHead, []string{"ldap", "password"}, nil, http.StatusNotFound)

	updated := request(identity, http.MethodPatch, nil,
		map[string]any{"ldap": map[string]any{"page_size": 23}}, http.StatusOK)
	expected["ldap"].(map[string]any)["page_size"] = json.Number("23")
	assert.Equal(t, expected, updated)
	updated = request(identity, http.MethodPatch, []string{"ldap"},
		map[string]any{"ldap": map[string]any{"user_filter": "(objectClass=person)"}}, http.StatusOK)
	expected["ldap"].(map[string]any)["user_filter"] = "(objectClass=person)"
	assert.Equal(t, expected, updated)
	updated = request(identity, http.MethodPatch, []string{"identity", "list_limit"},
		map[string]any{"list_limit": 29}, http.StatusOK)
	expected["identity"].(map[string]any)["list_limit"] = json.Number("29")
	assert.Equal(t, expected, updated, "option updates return the whole readable configuration")

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		var body map[string]any
		if method == http.MethodPut || method == http.MethodPatch {
			body = map[string]any{"identity": map[string]any{"list_limit": 31}}
		}
		request(member, method, nil, body, http.StatusForbidden)
	}
	request(identity, http.MethodPatch, nil, map[string]any{}, http.StatusForbidden)
	request(identity, http.MethodGet, []string{"unsupported"}, nil, http.StatusForbidden)

	request(identity, http.MethodDelete, []string{"ldap", "password"}, nil, http.StatusNoContent)
	assert.Equal(t, expected, request(identity, http.MethodGet, nil, nil, http.StatusOK))
	request(identity, http.MethodDelete, []string{"ldap", "user_filter"}, nil, http.StatusNoContent)
	delete(expected["ldap"].(map[string]any), "user_filter")
	assert.Equal(t, expected, request(identity, http.MethodGet, nil, nil, http.StatusOK))
	request(identity, http.MethodDelete, []string{"ldap"}, nil, http.StatusNoContent)
	delete(expected, "ldap")
	assert.Equal(t, expected, request(identity, http.MethodGet, nil, nil, http.StatusOK))
	request(identity, http.MethodGet, []string{"ldap"}, nil, http.StatusNotFound)
	request(identity, http.MethodPatch, []string{"ldap"},
		map[string]any{"ldap": map[string]any{"url": "ldap://replacement.example.test"}}, http.StatusNotFound)

	replacement := map[string]any{"ldap": map[string]any{"url": "ldap://replacement.example.test"}}
	assert.Equal(t, replacement, request(identity, http.MethodPut, nil, replacement, http.StatusOK))
	request(identity, http.MethodGet, []string{"identity"}, nil, http.StatusNotFound)
	request(identity, http.MethodDelete, nil, nil, http.StatusNoContent)
	request(identity, http.MethodDelete, nil, nil, http.StatusNoContent)
	request(identity, http.MethodGet, nil, nil, http.StatusNotFound)
}

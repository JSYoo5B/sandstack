package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone's service-provider list uses the same SQL filter/limit machinery
// as identity providers; the handler must retain those hints in collection links.
func TestIdentityFederationServiceProviderListLimits(t *testing.T) {
	instance := startServer(t, "")
	admin := domainAdminClient(t, instance, false)
	const path = "/OS-FEDERATION/service_providers"
	for _, id := range []string{"limit-first", "limit-second"} {
		status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodPut, path+"/"+id,
			`{"service_provider":{"auth_url":"test:auth","sp_url":"test:sp","enabled":true}}`)
		require.Equal(t, http.StatusCreated, status, "%s", body)
	}

	for _, test := range []struct {
		query     string
		count     int
		truncated bool
		next      bool
	}{
		{"?limit=1&limit=0&marker=unknown&enabled=true&enabled=unknown", 1, true, true},
		{"?limit=2", 2, false, false},
		{"?limit=0", 0, true, false},
		{"?enabled=false&limit=0", 0, false, false},
		{"?enabled=true&enabled=false", 0, false, false},
	} {
		t.Run(test.query, func(t *testing.T) {
			status, body := keystoneRequest(t, instance, admin.TokenID, http.MethodGet, path+test.query, "")
			require.Equal(t, http.StatusOK, status, "%s", body)
			var page struct {
				Providers []map[string]any `json:"service_providers"`
				Truncated *bool            `json:"truncated"`
				Links     struct {
					Self string  `json:"self"`
					Next *string `json:"next"`
				} `json:"links"`
			}
			require.NoError(t, json.Unmarshal(body, &page))
			require.NotNil(t, page.Providers)
			assert.Len(t, page.Providers, test.count)
			assert.Equal(t, instance.URL+identityPath+path+test.query, page.Links.Self)
			if test.truncated {
				require.NotNil(t, page.Truncated)
				assert.True(t, *page.Truncated)
			} else {
				assert.Nil(t, page.Truncated)
			}
			if test.next {
				require.NotNil(t, page.Links.Next)
				next, err := url.Parse(*page.Links.Next)
				require.NoError(t, err)
				assert.Equal(t, url.Values{"limit": {"1"}, "marker": {"limit-first"}, "enabled": {"true"}}, next.Query())
			} else {
				assert.Nil(t, page.Links.Next)
			}
		})
	}
}

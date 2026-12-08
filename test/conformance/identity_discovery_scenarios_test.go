package conformance

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/identity/v3/tokens"
	"github.com/gophercloud/gophercloud/v2/openstack/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type identityDiscoveryVersion struct {
	ID         string              `json:"id"`
	Status     string              `json:"status"`
	Updated    string              `json:"updated"`
	Links      []map[string]string `json:"links"`
	MediaTypes []map[string]string `json:"media-types"`
}

func identityVersionDiscovery(t *testing.T, env *Env) {
	primary := env.Primary()
	identity := primary.Identity()
	endpoint, err := url.Parse(identity.IdentityEndpoint)
	require.NoError(t, err)
	endpoint.Path = strings.TrimRight(endpoint.Path, "/")
	require.True(t, strings.HasSuffix(endpoint.Path, "/v3"))
	endpoint.RawPath, endpoint.RawQuery, endpoint.Fragment = "", "", ""
	versionURL := endpoint.String()
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/v3") + "/"
	baseURL := endpoint.String()
	selfURL := versionURL + "/"
	unsigned := identityClientWithToken(identity, "")
	expected := identityDiscoveryVersion{
		ID: "v3.14", Status: "stable", Updated: "2020-04-07T00:00:00Z",
		Links: []map[string]string{{"rel": "self", "href": selfURL}},
		MediaTypes: []map[string]string{{
			"base": "application/json", "type": "application/vnd.openstack.identity-v3+json",
		}},
	}
	request := func(method, path string, status int) (http.Header, *identityDiscoveryVersion) {
		t.Helper()
		var body struct {
			Versions struct {
				Values []identityDiscoveryVersion `json:"values"`
			} `json:"versions"`
			Version *identityDiscoveryVersion `json:"version"`
		}
		opts := &gophercloud.RequestOpts{
			OkCodes: []int{status}, MoreHeaders: map[string]string{"X-Auth-Token": "invalid-discovery-auth"},
		}
		if method == http.MethodHead {
			opts.KeepResponseBody = true
		} else {
			opts.JSONResponse = &body
		}
		response, err := unsigned.Request(env.Ctx(), method, path, opts)
		require.NoError(t, err)
		assert.Equal(t, "application/json", response.Header.Get("Content-Type"))
		if method == http.MethodHead {
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			assert.Empty(t, data)
			return response.Header, nil
		}
		if status == http.StatusMultipleChoices {
			require.Len(t, body.Versions.Values, 1)
			assert.Nil(t, body.Version)
			return response.Header, &body.Versions.Values[0]
		}
		require.NotNil(t, body.Version)
		return response.Header, body.Version
	}
	headers, rootVersion := request(http.MethodGet, baseURL, http.StatusMultipleChoices)
	assert.Equal(t, selfURL, headers.Get("Location"))
	assert.Equal(t, expected, *rootVersion)
	for _, path := range []string{versionURL, selfURL} {
		headers, version := request(http.MethodGet, path, http.StatusOK)
		assert.Empty(t, headers.Get("Location"))
		assert.Equal(t, expected, *version)
		headers, _ = request(http.MethodHead, path, http.StatusOK)
		assert.Empty(t, headers.Get("Location"))
	}
	headers, _ = request(http.MethodHead, baseURL, http.StatusMultipleChoices)
	assert.Equal(t, selfURL, headers.Get("Location"))

	// Force the SDK to discover the version from the unversioned endpoint.
	provider, err := openstack.NewClient(baseURL)
	require.NoError(t, err)
	provider.HTTPClient = identity.HTTPClient
	version, selected, err := utils.ChooseVersion(env.Ctx(), provider, []*utils.Version{
		{ID: "v3", Suffix: "/v3/", Priority: 30},
	})
	require.NoError(t, err)
	assert.Equal(t, "v3", version.ID)
	assert.Equal(t, selfURL, selected)
	auth := primary.Credentials().Auth
	auth.IdentityEndpoint = baseURL
	require.NoError(t, openstack.Authenticate(env.Ctx(), provider, auth))
	discoveredToken := provider.Token()
	require.NotEmpty(t, discoveredToken)
	env.Alias(discoveredToken, "discovered-identity-token")
	env.Cleanup("discovered Identity token", func(ctx context.Context) error {
		return tokens.Revoke(ctx, identity, discoveredToken).Err
	})
	result, ok := provider.GetAuthResult().(authResult)
	require.True(t, ok)
	user, err := result.ExtractUser()
	require.NoError(t, err)
	assert.Equal(t, primary.UserID(), user.ID)
	project, err := result.ExtractProject()
	require.NoError(t, err)
	require.NotNil(t, project)
	assert.Equal(t, primary.ProjectID(), project.ID)
}

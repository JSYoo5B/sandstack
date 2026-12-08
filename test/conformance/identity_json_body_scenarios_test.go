package conformance

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Keystone checks every nonempty Identity body before resource policy or route
// dispatch, except for the separately handled OAuth2 form endpoints.
// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/server/flask/request_processing/json_body.py
func identityJSONBodyValidation(t *testing.T, env *Env) {
	admin := env.Admin().Identity()
	primary := env.Primary()
	member := primary.Identity()
	unsigned := identityClientWithToken(admin, "")
	suffix := " The server could not comply with the request since it is either malformed or " +
		"otherwise incorrect. The client is assumed to be in error."
	invalidJSON := "Expecting to find valid JSON in request body." + suffix
	invalidMedia := "Expecting to find application/json in Content-Type header." + suffix

	request := func(client *gophercloud.ServiceClient, method, path, body, media string, status int) map[string]any {
		t.Helper()
		var responseBody map[string]any
		opts := &gophercloud.RequestOpts{
			RawBody: strings.NewReader(body), MoreHeaders: map[string]string{"Content-Type": media},
			OkCodes: []int{status},
		}
		if method == http.MethodHead {
			opts.KeepResponseBody = true
		} else {
			opts.JSONResponse = &responseBody
		}
		response, err := client.Request(env.Ctx(), method, path, opts)
		require.NoError(t, err, "%s Identity request with %s body", method, media)
		if method == http.MethodHead {
			defer response.Body.Close()
			data, err := io.ReadAll(response.Body)
			require.NoError(t, err)
			assert.Empty(t, data, "HEAD responses have no body even when prechecking rejects the request")
		}
		if status == http.StatusBadRequest {
			assert.Empty(t, response.Header.Get("WWW-Authenticate"))
			assert.Empty(t, response.Header.Get("X-Subject-Token"))
		}
		return responseBody
	}
	paths := []struct {
		method string
		parts  []string
	}{
		{method: http.MethodGet, parts: []string{"users"}},
		{method: http.MethodPost, parts: []string{"auth", "tokens"}},
		{method: http.MethodGet, parts: []string{"OS-OAUTH1", "consumers"}},
		{method: http.MethodGet, parts: []string{"OS-FEDERATION", "mappings"}},
		{method: http.MethodPatch, parts: []string{env.Name("unknown-identity-route")}},
	}
	for _, client := range []*gophercloud.ServiceClient{admin, member, unsigned} {
		for _, path := range paths {
			for _, invalid := range []struct {
				body, media, message string
			}{
				{body: "null", media: "application/json", message: invalidJSON},
				{body: `{"unfinished":`, media: "application/json", message: invalidJSON},
				{body: `{}`, media: "text/plain", message: invalidMedia},
			} {
				body := request(client, path.method, client.ServiceURL(path.parts...),
					invalid.body, invalid.media, http.StatusBadRequest)
				detail, ok := body["error"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, json.Number("400"), detail["code"])
				assert.Equal(t, "Bad Request", detail["title"])
				assert.Equal(t, invalid.message, detail["message"])
			}
		}
	}

	selfURL := member.ServiceURL("users", primary.UserID())
	valid := request(member, http.MethodGet, selfURL, `{}`,
		"application/vnd.sandstack.conformance+json", http.StatusOK)
	self, ok := valid["user"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, primary.UserID(), self["id"])
	request(member, http.MethodGet, member.ServiceURL("OS-FEDERATION", "mappings"), `{}`,
		"application/vnd.sandstack.conformance+json", http.StatusForbidden)
	request(unsigned, http.MethodGet, unsigned.ServiceURL("OS-OAUTH1", "consumers"), `{}`,
		"application/vnd.sandstack.conformance+json", http.StatusUnauthorized)

	// An empty body bypasses JSON and media checks, preserving ordinary reads.
	valid = request(member, http.MethodGet, selfURL, "", "text/plain", http.StatusOK)
	assert.Equal(t, primary.UserID(), valid["user"].(map[string]any)["id"])
	request(member, http.MethodHead, selfURL, "", "text/plain", http.StatusOK)
	request(unsigned, http.MethodHead, unsigned.ServiceURL("OS-OAUTH1", "consumers"),
		"null", "application/json", http.StatusBadRequest)
	request(unsigned, http.MethodHead, unsigned.ServiceURL(env.Name("unknown-identity-route")),
		`{"unfinished":`, "application/json", http.StatusBadRequest)
}

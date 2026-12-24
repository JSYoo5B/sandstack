package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const bodyLimitExplanation = "Request is too large. Larger than max_request_body_size (114688)."

// https://github.com/openstack/oslo.middleware/blob/a5251b660b48d01dbcf7bcdf6c596296834dc666/oslo_middleware/sizelimit.py#L92-L107
func TestDeclaredBodyLimitPrecedesAuthentication(t *testing.T) {
	instance := startServer(t, "")
	oversized := strings.Repeat(" ", 114689)

	for _, test := range []struct {
		name, path string
		requestIDs []string
	}{
		{"compute", computePath + "/servers", []string{"X-Openstack-Request-Id", "X-Compute-Request-Id"}},
		{"block storage", volumePath + "/volumes", []string{"X-Openstack-Request-Id"}},
		{"identity", identityPath + "/auth/tokens", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, headers, body := request(t, instance, http.MethodPost, test.path, oversized,
				map[string]string{"Accept": "application/json"})

			require.Equal(t, http.StatusRequestEntityTooLarge, status, "%s", body)
			assert.JSONEq(t, fmt.Sprintf(`{"message":%q,"code":"413 Request Entity Too Large",`+
				`"title":"Request Entity Too Large"}`, bodyLimitExplanation+"<br /><br />\n\n\n"), string(body))
			assert.Empty(t, headers.Get("WWW-Authenticate"))
			for _, header := range []string{"X-Openstack-Request-Id", "X-Compute-Request-Id"} {
				assert.Equal(t, slices.Contains(test.requestIDs, header), headers.Get(header) != "", header)
			}
		})
	}

	imageStatus, _, _ := request(t, instance, http.MethodPost, imagesPath, oversized, nil)

	assert.Equal(t, http.StatusUnauthorized, imageStatus, "Glance loads no size limit")
}

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/wsgi.py#L564-L572
// https://github.com/openstack/cinder/blob/b6b0b13f4b7d62ca15f0464160c85976522270b8/cinder/api/openstack/wsgi.py#L897-L901
func TestMismatchedURLProjectMessages(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}

	computeStatus, _, computeBody := request(t, instance, http.MethodGet, computePath+"/other/servers", "", auth)
	volumeStatus, volumeHeaders, volumeBody := request(t, instance, http.MethodGet, volumePath+"/other/volumes", "", auth)

	assert.Equal(t, http.StatusBadRequest, computeStatus)
	assert.JSONEq(t, fmt.Sprintf(`{"badRequest":{"code":400,"message":%q}}`,
		"Malformed request URL: URL's project_id 'other' doesn't match Context's project_id '"+
			tokenProjectID(t, provider)+"'"), string(computeBody))
	assert.Equal(t, http.StatusBadRequest, volumeStatus)
	assert.JSONEq(t, `{"badRequest":{"code":400,"message":"Malformed request url"}}`, string(volumeBody))
	assert.NotEmpty(t, volumeHeaders.Get("X-Openstack-Request-Id"))
	assert.Equal(t, volumeHeaders.Get("X-Openstack-Request-Id"), volumeHeaders.Get("X-Compute-Request-Id"))
}

// https://github.com/openstack/glance/blob/6e785614000210615a12a50abf5b4879d06efd5c/glance/api/middleware/context.py
func TestImageResponseRepeatsTheRequestID(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()
	const global = "req-0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"

	for name, test := range map[string]struct{ path, sent, want string }{
		"prefixed":      {imagesPath, global, global},
		"unprefixed":    {imagesPath, "trace", "req-trace"},
		"unknown path":  {"/image/v2/unknown", global, global},
		"other service": {volumePath + "/volumes", global, ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, headers, _ := request(t, instance, http.MethodGet, test.path, "",
				map[string]string{"X-Auth-Token": token, "X-Openstack-Request-Id": test.sent})

			received := headers.Get("X-Openstack-Request-Id")
			if test.want == "" {
				require.NotEmpty(t, received)
				assert.NotEqual(t, test.sent, received)
				return
			}
			assert.Equal(t, test.want, received)
		})
	}
}

// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/server/flask/request_processing/middleware/url_normalize.py
func TestIdentityIgnoresTrailingSlashes(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	userID := tokenUserID(t, provider)
	path := identityPath + "/users/" + userID
	canonicalStatus, _, canonical := request(t, instance, http.MethodGet, path, "",
		map[string]string{"X-Auth-Token": provider.Token()})
	require.Equal(t, http.StatusOK, canonicalStatus)
	createdStatus, created := keystoneRequest(t, instance, provider.Token(), http.MethodPost,
		"/users/"+userID+"/application_credentials", fmt.Sprintf(`{"application_credential":{"name":"slashes",`+
			`"secret":"slash-secret","access_rules":[{"service":"identity","method":"GET","path":%q}]}}`, path))
	require.Equal(t, http.StatusCreated, createdStatus, "%s", created)
	var credential struct {
		Value struct{ ID string } `json:"application_credential"`
	}
	require.NoError(t, json.Unmarshal(created, &credential))
	ruled, _ := issueToken(t, instance, fmt.Sprintf(`{"auth":{"identity":{"methods":["application_credential"],`+
		`"application_credential":{"id":%q,"secret":"slash-secret"}}}}`, credential.Value.ID))

	for _, suffix := range []string{"/", "//", "%2F"} {
		for name, token := range map[string]string{"member": provider.Token(), "access rule": ruled} {
			t.Run(name+" "+suffix, func(t *testing.T) {
				status, _, body := request(t, instance, http.MethodGet, path+suffix, "",
					map[string]string{"X-Auth-Token": token})

				require.Equal(t, http.StatusOK, status, "%s", body)
				assert.JSONEq(t, string(canonical), string(body))
			})
		}
	}
}

// https://github.com/openstack/keystonemiddleware/blob/284b2e41f076bba1c776de4cc86d79d223bca824/keystonemiddleware/auth_token/_request.py#L134-L139
func TestStorageTokenAuthenticatesWithoutAnAuthToken(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	for _, path := range []string{
		computePath + "/servers", networksPath, imagesPath, volumePath + "/volumes", identityPath + "/auth/catalog",
	} {
		t.Run(path, func(t *testing.T) {
			accepted, _, body := request(t, instance, http.MethodGet, path, "",
				map[string]string{"X-Storage-Token": token})
			refused, _, _ := request(t, instance, http.MethodGet, path, "",
				map[string]string{"X-Storage-Token": token, "X-Auth-Token": "invalid"})

			assert.Equal(t, http.StatusOK, accepted, "%s", body)
			assert.Equal(t, http.StatusUnauthorized, refused)
		})
	}
}

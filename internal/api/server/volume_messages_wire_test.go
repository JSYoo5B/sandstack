package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const emptyMessageList = `{"messages":[]}`

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/router.py#L180-L182
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/messages.py#L52-L110
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/openstack/wsgi.py#L1000-L1010
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/exception.py#L339-L340
func TestVolumeMessagesByMicroversionWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	base := volumePath + "/" + volumeProjectID(t, provider) + "/messages"
	const generic = `{"itemNotFound":{"code":404,"message":"The resource could not be found."}}`

	for _, test := range []struct {
		header   string
		response string
		list     string
		listCode int
		missing  string
	}{
		{header: "", response: "volume 3.0", list: generic, listCode: http.StatusNotFound, missing: generic},
		{header: "volume 3.2", response: "volume 3.2", list: generic, listCode: http.StatusNotFound, missing: generic},
		{
			header: "volume 3.3", response: "volume 3.3", list: emptyMessageList, listCode: http.StatusOK,
			missing: `{"itemNotFound":{"code":404,"message":"Message missing-id could not be found."}}`,
		},
		{
			header: "volume latest", response: "volume 3.71", list: emptyMessageList, listCode: http.StatusOK,
			missing: `{"itemNotFound":{"code":404,"message":"Message missing-id could not be found."}}`,
		},
	} {
		t.Run(test.response, func(t *testing.T) {
			headers := map[string]string{"X-Auth-Token": provider.Token()}
			if test.header != "" {
				headers["OpenStack-API-Version"] = test.header
			}

			listCode, listHeaders, listed := request(t, instance, http.MethodGet, base, "", headers)
			showCode, showHeaders, shown := request(t, instance, http.MethodGet, base+"/missing-id", "", headers)
			deleteCode, deleteHeaders, deleted := request(t, instance, http.MethodDelete, base+"/missing-id", "", headers)

			assert.Equal(t, test.listCode, listCode)
			assert.JSONEq(t, test.list, string(listed))
			assert.Equal(t, http.StatusNotFound, showCode)
			assert.JSONEq(t, test.missing, string(shown))
			assert.Equal(t, http.StatusNotFound, deleteCode)
			assert.JSONEq(t, test.missing, string(deleted))
			for _, responseHeaders := range []http.Header{listHeaders, showHeaders, deleteHeaders} {
				requireJSON(t, responseHeaders)
				assert.Equal(t, test.response, responseHeaders.Get("OpenStack-API-Version"))
				assert.NotEmpty(t, responseHeaders.Get("X-Openstack-Request-Id"))
			}
		})
	}
}

func TestVolumeMessageIDDecodedOnceWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	headers := map[string]string{"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume 3.3"}
	base := volumePath + "/" + volumeProjectID(t, provider) + "/messages"

	status, _, body := request(t, instance, http.MethodGet, base+"/a%20b%2520c", "", headers)

	assert.Equal(t, http.StatusNotFound, status)
	assert.JSONEq(t, `{"itemNotFound":{"code":404,"message":"Message a b%20c could not be found."}}`, string(body))
}

// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/messages.py#L78-L110
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/v3/views/messages.py#L22-L69
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L63-L118
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L141-L188
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L297-L332
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/api/common.py#L455-L504
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L2960-L3016
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L3158-L3229
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L7807-L7830
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/db/api.py#L8303-L8377
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/cinder/common/sqlalchemyutils.py#L118-L128
// https://github.com/openstack/cinder/blob/e44a02bac805e89eacaf0cf0c0837396c1d94f75/etc/cinder/resource_filters.json#L12-L13
func TestVolumeMessageListQueryWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	base := volumePath + "/" + volumeProjectID(t, provider) + "/messages"
	badRequest := func(message string) string {
		return `{"badRequest":{"code":400,"message":"` + message + `"}}`
	}
	missingMarker := `{"itemNotFound":{"code":404,"message":"Message m1 could not be found."}}`
	const (
		limitInteger  = "limit param must be an integer"
		sortDirection = "Invalid input received: Unknown sort direction, must be 'desc' or 'asc'."
		sortKey       = "Invalid input received: Invalid sort key"
	)

	for _, test := range []struct {
		name    string
		version string
		query   string
		status  int
		body    string
	}{
		{"3.3 ignores pagination", "3.3", "marker=m1&sort=bogus:up&offset=x&foo=bar", http.StatusOK, emptyMessageList},
		{"3.3 view validates limit", "3.3", "limit=abc", http.StatusBadRequest, badRequest(limitInteger)},
		{"3.4 view rejects negative limit", "3.4", "limit=-1", http.StatusBadRequest,
			badRequest("limit param must be positive")},
		{"3.5 empty page", "3.5", "limit=5&offset=1&sort=created_at:asc,id", http.StatusOK, emptyMessageList},
		{"3.5 legacy sort parameters", "3.5", "sort_key=event_id&sort_dir=asc", http.StatusOK, emptyMessageList},
		{"3.5 limit", "3.5", "limit=1.5", http.StatusBadRequest, badRequest(limitInteger)},
		{"3.5 offset type", "3.5", "offset=x", http.StatusBadRequest, badRequest("offset must be an integer")},
		{"3.5 offset sign", "3.5", "offset=-1", http.StatusBadRequest, badRequest("offset must be >= 0")},
		{"3.5 offset bound", "3.5", "offset=2147483648", http.StatusBadRequest,
			badRequest("offset must be <= 2147483647")},
		{"3.5 sort with sort_key", "3.5", "sort=id&sort_key=id", http.StatusBadRequest, badRequest(
			"The 'sort_key' and 'sort_dir' parameters are deprecated and cannot be used with the 'sort' parameter.")},
		{"3.5 sort direction", "3.5", "sort=id:up&foo=bar", http.StatusBadRequest, badRequest(sortDirection)},
		{"3.5 unknown marker", "3.5", "marker=m1", http.StatusNotFound, missingMarker},
		{"3.5 unknown marker with column filter", "3.5", "marker=m1&event_id=e", http.StatusNotFound, missingMarker},
		{"3.5 unknown filter short-circuits marker", "3.5", "marker=m1&foo=bar", http.StatusOK, emptyMessageList},
		{"3.30 metadata filter short-circuits", "3.30", "marker=m1&metadata=x", http.StatusOK, emptyMessageList},
		{"3.5 sort key", "3.5", "sort=bogus", http.StatusBadRequest, badRequest(sortKey)},
		{"3.5 marker before sort key", "3.5", "sort=bogus&marker=m1", http.StatusNotFound, missingMarker},
		{"3.30 unknown filter short-circuits sort key", "3.30", "sort=bogus&foo=bar", http.StatusOK, emptyMessageList},
		{"3.31 unknown filter", "3.31", "foo=bar&marker=m1", http.StatusBadRequest,
			badRequest("Invalid filters foo are found in query options.")},
		{"3.31 filter before sort direction", "3.31", "sort=id:up&foo=bar", http.StatusBadRequest,
			badRequest("Invalid filters foo are found in query options.")},
		{"3.31 limit before filter", "3.31", "limit=abc&foo=bar", http.StatusBadRequest, badRequest(limitInteger)},
		{"3.31 all_tenants ignored", "3.31", "all_tenants=1", http.StatusOK, emptyMessageList},
		{"3.31 configured filters", "3.31",
			"resource_uuid=r&resource_type=VOLUME&event_id=e&request_id=q&message_level=ERROR",
			http.StatusOK, emptyMessageList},
		{"3.31 configured filter keeps marker", "3.31", "event_id=e&marker=m1", http.StatusNotFound, missingMarker},
		{"3.34 like filter", "3.34", "event_id~=e", http.StatusBadRequest,
			badRequest("Invalid filters event_id~ are found in query options.")},
		{"3.31 duplicate limit", "3.31", "limit=1&limit=2", http.StatusBadRequest,
			badRequest("Invalid filters limit are found in query options.")},
		{"3.31 non-ASCII key", "3.31", "%C3%A9=x", http.StatusBadRequest,
			badRequest("Filter keys can only contain ASCII characters.")},
		{"3.44 with_count", "3.44", "with_count=true", http.StatusBadRequest,
			badRequest("Invalid filters with_count are found in query options.")},
		{"3.47 with_count", "3.47", "with_count=true", http.StatusBadRequest,
			badRequest("Invalid filters with_count are found in query options.")},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := map[string]string{
				"X-Auth-Token": provider.Token(), "OpenStack-API-Version": "volume " + test.version,
			}

			status, responseHeaders, body := request(t, instance, http.MethodGet, base+"?"+test.query, "", headers)

			require.Equal(t, test.status, status, "%s", body)
			requireJSON(t, responseHeaders)
			assert.Equal(t, "volume "+test.version, responseHeaders.Get("OpenStack-API-Version"))
			assert.JSONEq(t, test.body, string(body))
		})
	}
}

func TestResetRemovesVolumeMessagesWire(t *testing.T) {
	instance := startServer(t, "")
	projectID := appidentity.AdminProjectID
	call := func(token, method, path, body string) (int, []byte) {
		status, _, response := request(t, instance, method, volumePath+"/"+projectID+path, body,
			map[string]string{
				"X-Auth-Token": token, "Content-Type": "application/json", "OpenStack-API-Version": "volume 3.3",
			})
		return status, response
	}
	admin := issueAdminToken(t, instance, "").ID
	status, body := call(admin, http.MethodPost, "/types",
		`{"volume_type":{"name":"nowhere","extra_specs":{"volume_backend_name":"missing"}}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	status, body = call(admin, http.MethodPost, "/volumes", `{"volume":{"size":1,"volume_type":"nowhere"}}`)
	require.Equal(t, http.StatusAccepted, status, "%s", body)
	status, body = call(admin, http.MethodGet, "/messages", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	require.NotEqual(t, emptyMessageList, strings.TrimSpace(string(body)))

	status, _, body = request(t, instance, http.MethodPost, "/_sandstack/reset", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)

	status, body = call(issueAdminToken(t, instance, "").ID, http.MethodGet, "/messages", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	assert.JSONEq(t, emptyMessageList, string(body))
}

package server_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

const keyManagerPath = "/key-manager/v1"

func startKeyManager(t *testing.T, now func() time.Time) *httptest.Server {
	t.Helper()
	config := testConfig("")
	config.KeyManager = true
	handler, err := server.NewWithClock(config, now)
	require.NoError(t, err)
	instance := httptest.NewServer(handler)
	t.Cleanup(instance.Close)
	return instance
}

type keyManagerWire struct {
	instance *httptest.Server
	token    string
}

func newKeyManagerWire(t *testing.T) keyManagerWire {
	t.Helper()
	instance := startKeyManager(t, time.Now)
	return keyManagerWire{instance: instance, token: authenticate(t, instance).Token()}
}

func (k keyManagerWire) as(token string) keyManagerWire {
	k.token = token
	return k
}

func (k keyManagerWire) send(
	t *testing.T, method, path, body string, want int, extra ...map[string]string,
) (http.Header, []byte) {
	t.Helper()
	headers := map[string]string{"X-Auth-Token": k.token}
	for _, more := range extra {
		maps.Copy(headers, more)
	}
	status, responseHeaders, data := request(t, k.instance, method, keyManagerPath+path, body, headers)
	require.Equal(t, want, status, "%s %s: %s", method, path, data)
	return responseHeaders, data
}

func (k keyManagerWire) read(t *testing.T, path string, extra ...map[string]string) map[string]any {
	t.Helper()
	_, data := k.send(t, http.MethodGet, path, "", http.StatusOK, extra...)
	var view map[string]any
	require.NoError(t, json.Unmarshal(data, &view))
	return view
}

// create returns the path of the new resource below the v1 root.
func (k keyManagerWire) create(t *testing.T, collection, body string) string {
	t.Helper()
	want := http.StatusCreated
	if collection == "/orders" {
		want = http.StatusAccepted
	}
	headers, data := k.send(t, http.MethodPost, collection, body, want)
	var created map[string]string
	require.NoError(t, json.Unmarshal(data, &created))
	location := headers.Get("Location")
	require.Equal(t, location, created[strings.TrimSuffix(collection[1:], "s")+"_ref"])
	require.True(t, strings.HasPrefix(location, k.instance.URL+keyManagerPath+collection+"/"), location)
	return strings.TrimPrefix(location, k.instance.URL+keyManagerPath)
}

func (k keyManagerWire) refuse(
	t *testing.T, method, path, body string, status int, description any, extra ...map[string]string,
) {
	t.Helper()
	headers, data := k.send(t, method, path, body, status, extra...)
	requireJSON(t, headers)
	expected, err := json.Marshal(map[string]any{
		"code": status, "title": http.StatusText(status), "description": description,
	})
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(data))
}

func control(t *testing.T, instance *httptest.Server, method, path string, want int) {
	t.Helper()
	status, _, data := request(t, instance, method, "/_sandstack"+path, "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, want, status, "%s", data)
}

const textSecret = `{"name":" example ","payload":"made-up","payload_content_type":"text/plain"}`

func TestKeyManagerIsOffByDefault(t *testing.T) {
	instance := startServer(t, "")
	headers := map[string]string{"X-Auth-Token": authenticate(t, instance).Token()}

	for _, path := range []string{"/key-manager", keyManagerPath, keyManagerPath + "/secrets"} {
		status, _, _ := request(t, instance, http.MethodGet, path, "", headers)
		assert.Equal(t, http.StatusNotFound, status, path)
	}
	status, _, _ := request(t, instance, http.MethodPut, "/_sandstack/key-manager/hold-orders", "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	assert.Equal(t, http.StatusNotFound, status)
}

func TestKeyManagerVersions(t *testing.T) {
	k := newKeyManagerWire(t)
	newest := map[string]string{"OpenStack-API-Version": "key-manager latest"}
	links := fmt.Sprintf(`[{"rel":"self","href":"%s/key-manager/v1/"},
		{"rel":"describedby","type":"text/html","href":"https://docs.openstack.org/"}]`, k.instance.URL)

	status, headers, body := request(t, k.instance, http.MethodGet, "/key-manager/", "", nil)
	require.Equal(t, http.StatusMultipleChoices, status)
	assert.Equal(t, "key-manager 1.0", headers.Get("OpenStack-API-Version"))
	assert.JSONEq(t, `{"versions":{"values":[{"id":"v1","status":"stable","links":`+links+`,"media-types":[
		{"base":"application/json","type":"application/vnd.openstack.key-manager-v1+json"}]}]}}`, string(body))

	headers, body = k.send(t, http.MethodGet, "", "", http.StatusOK, newest)
	assert.Equal(t, "key-manager 1.3", headers.Get("OpenStack-API-Version"))
	assert.JSONEq(t, `{"version":{"id":"v1","status":"CURRENT","min_version":"1.0","max_version":"1.3","links":`+
		links+`}}`, string(body))

}

func TestKeyManagerMicroversionErrors(t *testing.T) {
	k := newKeyManagerWire(t)
	const invalid = "Invalid microversion: invalid version string: "

	for version, detail := range map[string]string{
		"one":   invalid + "one; invalid literal for int() with base 10: 'one'",
		"1.2.3": invalid + "1.2.3; invalid literal for int() with base 10: '2.3'",
		"1":     invalid + "1; Version.__new__() missing 1 required positional argument: 'minor'",
	} {
		headers, body := k.send(t, http.MethodGet, "/secrets", "", http.StatusBadRequest, map[string]string{
			"Accept": "application/json", "OpenStack-API-Version": "key-manager " + version,
		})
		var refusal map[string]string
		require.NoError(t, json.Unmarshal(body, &refusal))
		assert.Equal(t, map[string]string{
			"code": "400 Bad Request", "title": "Bad Request",
			"message": "The server could not comply with the request since\r\n" +
				"it is either malformed or otherwise incorrect.\r\n<br /><br />\n" + detail + "\n\n",
		}, refusal)
		assert.Empty(t, headers.Get("OpenStack-API-Version"))
	}

	newer := map[string]string{"OpenStack-API-Version": "key-manager 1.4"}
	_, body := k.send(t, http.MethodGet, "", "", http.StatusNotAcceptable, newer)
	assert.Equal(t, "406 Not Acceptable\n\nThe resource could not be generated that was acceptable to your browser "+
		"(content of type ${HTTP_ACCEPT}. \n\n Invalid microversion: Unacceptable version header: 1.4", string(body))

	headers, _ := k.send(t, http.MethodGet, "", "", http.StatusOK,
		map[string]string{"OpenStack-API-Version": "key-manager 1.9, compute 2.1, Key-Manager 01.2"})
	assert.Equal(t, "key-manager 1.2", headers.Get("OpenStack-API-Version"))
	assert.Equal(t, "openstack-api-version", headers.Get("Vary"))
}

func TestKeyManagerRequiresAProjectToken(t *testing.T) {
	k := newKeyManagerWire(t)
	unscoped, _ := newUnscopedIdentityClient(t, k.instance.URL+identityPath)

	for name, test := range map[string]struct{ token, message string }{
		"unknown": {token: "unknown", message: `{"error":{"code":401,"title":"Unauthorized",
			"message":"The request you have made requires authentication."}}`},
		"no project": {token: unscoped.Token(), message: `{"code":"401 Unauthorized","title":"Unauthorized","message":` +
			`"This server could not verify that you are authorized to\r\naccess the document you requested.  ` +
			`Either you supplied the\r\nwrong credentials (e.g., bad password), or your browser\r\n` +
			`does not understand how to supply the credentials required.\r\n<br /><br />\n\n\n"}`},
	} {
		headers, body := k.as(test.token).send(t, http.MethodGet, "/secrets", "", http.StatusUnauthorized,
			map[string]string{"Accept": "application/json"})

		assert.JSONEq(t, test.message, string(body), name)
		assert.Contains(t, headers.Get("Www-Authenticate"), `Keystone uri="`+k.instance.URL, name)
		assert.True(t, strings.HasPrefix(headers.Get("X-Openstack-Request-Id"), "req-"), name)
		assert.Empty(t, headers.Get("OpenStack-API-Version"), name)
	}
}

func TestKeyManagerRefusesMethodsAndPaths(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	asJSON := map[string]string{"Accept": "application/json"}

	for path, allowed := range map[string]string{
		"/secrets": "GET, POST", secret: "DELETE, GET, PUT", secret + "/acl": "DELETE, GET, PATCH, PUT",
		"/containers": "GET, POST", "/orders": "GET, POST, PUT",
	} {
		method := http.MethodPatch
		if strings.HasSuffix(path, "/acl") {
			method = http.MethodPost
		}
		headers, _ := k.send(t, method, path, "", http.StatusMethodNotAllowed)
		assert.Equal(t, allowed, headers.Get("Allow"), path)
	}
	k.refuse(t, http.MethodPatch, "/containers", "", http.StatusMethodNotAllowed, "", asJSON)
	k.refuse(t, http.MethodPost, secret+"/metadata/key", "", http.StatusMethodNotAllowed, "", asJSON)
	k.refuse(t, http.MethodPost, secret+"/payload", "", http.StatusMethodNotAllowed, "", asJSON)
	k.refuse(t, http.MethodPatch, "/secrets", "", http.StatusNotAcceptable, nil, asJSON)

	k.refuse(t, http.MethodGet, "/example", "", http.StatusNotFound, "")
	k.refuse(t, http.MethodPost, "/example", "", http.StatusNotFound, nil)
	k.refuse(t, http.MethodPost, secret+"/example", "", http.StatusNotFound, "")

	status, headers, body := request(t, k.instance, http.MethodPost, "/key-manager/", "", nil)
	assert.Equal(t, http.StatusMethodNotAllowed, status)
	assert.Equal(t, "GET", headers.Get("Allow"))
	assert.Equal(t, "405 Method Not Allowed\n\nThe method POST is not allowed for this resource. \n\n ", string(body))
}

func TestKeyManagerAcceptWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	container := k.create(t, "/containers", `{"type":"generic","secret_refs":[]}`)

	for _, path := range []string{"/secrets", "/containers", container, "/orders", secret + "/acl", ""} {
		k.refuse(t, http.MethodGet, path, "", http.StatusNotAcceptable, nil, map[string]string{"Accept": "text/plain"})
		for _, accept := range []string{"application/json", "application/*;q=0.5, text/plain", "text/html, */*;q=0.1"} {
			headers, _ := k.send(t, http.MethodGet, path, "", http.StatusOK, map[string]string{"Accept": accept})
			assert.Equal(t, "application/json", headers.Get("Content-Type"), path)
		}
	}
	headers, body := k.send(t, http.MethodDelete, secret+"/acl", "", http.StatusOK)
	assert.Equal(t, "application/json", headers.Get("Content-Type"))
	assert.Equal(t, "null", string(body))
	k.send(t, http.MethodDelete, container, "", http.StatusNoContent, map[string]string{"Accept": "text/plain"})
}

func TestSecretWire(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 678901000, time.UTC)
	instance := startKeyManager(t, func() time.Time { return now })
	provider := authenticate(t, instance)
	k := keyManagerWire{instance: instance, token: provider.Token()}
	secret := k.create(t, "/secrets", textSecret)

	view := k.read(t, secret)
	creator, _ := view["creator_id"].(string)
	require.NotEmpty(t, creator)
	expected := map[string]any{
		"created": "2026-01-02T03:04:05.678901", "updated": "2026-01-02T03:04:05.678901", "status": "ACTIVE",
		"name": "example", "secret_type": "opaque", "expiration": nil, "algorithm": nil, "bit_length": nil,
		"mode": nil, "creator_id": creator, "secret_ref": instance.URL + keyManagerPath + secret,
		"content_types": map[string]any{"default": "text/plain"},
	}
	assert.Equal(t, expected, view)

	expected["consumers"] = []any{}
	assert.Equal(t, expected, k.read(t, secret, map[string]string{"OpenStack-API-Version": "key-manager 1.1"}))
	expected["secret_store_id"], expected["secret_store_ref"] = nil, nil
	assert.Equal(t, expected, k.read(t, secret, map[string]string{"OpenStack-API-Version": "key-manager 1.3"}))

	k.send(t, http.MethodDelete, secret, "", http.StatusNoContent)
	k.refuse(t, http.MethodGet, secret, "", http.StatusNotFound, "Secret not found.")
	k.refuse(t, http.MethodGet, "/secrets/example", "", http.StatusNotFound,
		"Not Found. Provided secret id is invalid.")
}

func TestSecretPayloadNegotiationWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", fmt.Sprintf(`{"payload":%q,"payload_content_type":"application/octet-stream",
		"payload_content_encoding":"base64"}`, base64.StdEncoding.EncodeToString([]byte{0xff, 0x00, 0x10})))
	const mismatch = "Secret payload retrieval issue seen - Wrong payload content-type."

	for accept, contentType := range map[string]string{
		"": "application/octet-stream", "*/*": "*/*", "application/pkcs8": "application/pkcs8",
	} {
		headers, body := k.send(t, http.MethodGet, secret+"/payload", "", http.StatusOK,
			map[string]string{"Accept": accept})
		assert.Equal(t, contentType, headers.Get("Content-Type"), accept)
		assert.Equal(t, []byte{0xff, 0x00, 0x10}, body, accept)
	}
	for _, accept := range []string{"text/plain", "application/json"} {
		k.refuse(t, http.MethodGet, secret+"/payload", "", http.StatusNotAcceptable, mismatch,
			map[string]string{"Accept": accept})
	}
	k.refuse(t, http.MethodPost, secret+"/payload", "", http.StatusMethodNotAllowed, "")

	_, body := k.send(t, http.MethodGet, secret, "", http.StatusOK,
		map[string]string{"Accept": "application/octet-stream"})
	assert.Equal(t, []byte{0xff, 0x00, 0x10}, body)
}

func TestTwoStepSecretWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", `{"name":"later"}`)
	text := map[string]string{"Content-Type": "text/plain"}
	encoded := map[string]string{"Content-Type": "application/octet-stream", "Content-Encoding": "base64"}

	assert.NotContains(t, k.read(t, secret), "content_types")
	k.refuse(t, http.MethodGet, secret+"/payload", "", http.StatusNotFound,
		"Not Found. Sorry but your secret has no payload.")
	k.refuse(t, http.MethodPut, secret, `{}`, http.StatusUnsupportedMediaType,
		"Unexpected content type. Expected content types are: ['application/octet-stream', 'text/plain']")
	k.refuse(t, http.MethodPut, secret, "", http.StatusBadRequest,
		"Secret update issue seen - No data supplied to process..", text)
	k.refuse(t, http.MethodPut, secret, strings.Repeat("x", 20001), http.StatusRequestEntityTooLarge,
		"Secret update issue seen - Provided information too large to process.", text)

	k.send(t, http.MethodPut, secret, "bWFkZS11cA==", http.StatusNoContent, encoded)
	headers, body := k.send(t, http.MethodGet, secret+"/payload", "", http.StatusOK,
		map[string]string{"Accept": "text/plain"})
	assert.Equal(t, "text/plain; charset=UTF-8", headers.Get("Content-Type"))
	assert.Equal(t, "made-up", string(body))
	k.refuse(t, http.MethodPut, secret, "again", http.StatusConflict,
		"Secret already has data, cannot modify it.", text)
}

func TestSecretValidationWire(t *testing.T) {
	k := newKeyManagerWire(t)
	const prefix = "Provided object does not match schema 'Secret': "

	for body, description := range map[string]string{
		`{`: "Malformed JSON",
		`{"payload":"a"}`: prefix + "If 'payload' is supplied, 'payload_content_type' must also be supplied.. " +
			"Invalid property: 'payload_content_type'",
		`{"payload":"a","payload_content_type":"image/png"}`: prefix + "payload_content_type is not one of " +
			"['text/plain', 'text/plain;charset=utf-8', 'text/plain; charset=utf-8', 'application/octet-stream', " +
			"'application/pkcs8']. Invalid property: 'payload_content_type'",
		`{"payload":" ","payload_content_type":"text/plain"}`: prefix +
			"If 'payload' specified, must be non empty. Invalid property: 'payload'",
		`{"payload":"a","payload_content_type":"application/octet-stream"}`: prefix +
			"payload_content_encoding is not one of ['base64', 'binary']. Invalid property: 'payload_content_encoding'",
		`{"payload_content_type":"text/plain"}`: prefix +
			"payload must be provided when payload_content_type is specified. Invalid property: 'payload'",
		`{"expiration":"2001-01-01"}`: prefix +
			"'expiration' is before current time. Invalid property: 'expiration'",
		`{"payload":{"nested":"made-up"}}`: prefix +
			"The value is not of type 'string'. Invalid property: 'payload'",
	} {
		k.refuse(t, http.MethodPost, "/secrets", body, http.StatusBadRequest, description)
	}
	k.refuse(t, http.MethodPost, "/secrets", "{}", http.StatusUnsupportedMediaType,
		"Unexpected content type. Expected content types are: ['application/json']",
		map[string]string{"Content-Type": "text/plain"})
	k.refuse(t, http.MethodPatch, "/secrets", "{}", http.StatusMethodNotAllowed, "")
	k.refuse(t, http.MethodGet, "/cas", "", http.StatusNotFound, "")
}

func TestSecretExpiresWire(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	instance := startKeyManager(t, func() time.Time { return now })
	k := keyManagerWire{instance: instance, token: authenticate(t, instance).Token()}
	secret := k.create(t, "/secrets", `{"expiration":"2026-01-02T03:14:05Z"}`)
	assert.Equal(t, "2026-01-02T03:14:05", k.read(t, secret)["expiration"])
	padded := k.create(t, "/secrets", `{"expiration":" 2026-01-02T12:14:05+09:00\n"}`)
	assert.Equal(t, "2026-01-02T03:14:05", k.read(t, padded)["expiration"])
	blank := k.create(t, "/secrets", `{"expiration":"  "}`)
	assert.Nil(t, k.read(t, blank)["expiration"])

	now = now.Add(10 * time.Minute)

	k.refuse(t, http.MethodGet, secret, "", http.StatusNotFound, "Secret not found.")
}

func TestSecretListPagingWire(t *testing.T) {
	k := newKeyManagerWire(t)
	for _, name := range []string{"b-one", "a-two", "c-three", "other"} {
		k.create(t, "/secrets", fmt.Sprintf(`{"name":%q,"algorithm":"aes"}`, name))
	}
	names := func(view map[string]any) []any {
		var listed []any
		for _, secret := range view["secrets"].([]any) {
			listed = append(listed, secret.(map[string]any)["name"])
		}
		return listed
	}

	page := k.read(t, "/secrets?limit=2&alg=AES&name=%25-%25&sort=name:desc")
	assert.Equal(t, []any{"c-three", "b-one"}, names(page))
	assert.Equal(t, float64(3), page["total"])
	assert.NotContains(t, page, "previous")
	require.Equal(t, k.instance.URL+keyManagerPath+
		"/secrets?limit=2&offset=2&alg=AES&name=%25-%25&sort=name%3Adesc", page["next"])

	last := k.read(t, strings.TrimPrefix(page["next"].(string), k.instance.URL+keyManagerPath))
	assert.Equal(t, []any{"a-two"}, names(last))
	assert.NotContains(t, last, "next")
	assert.Contains(t, last["previous"], "limit=2&offset=0")

	assert.Equal(t, map[string]any{"secrets": []any{}, "total": float64(4)}, k.read(t, "/secrets?offset=9"))
	for _, query := range []string{"sort=size", "sort=name,name", "created=soon"} {
		k.refuse(t, http.MethodGet, "/secrets?"+query, "", http.StatusBadRequest,
			"URI provided invalid query string parameters.")
	}
}

func TestSecretMetadataWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	metadata := secret + "/metadata"
	assert.Equal(t, map[string]any{"metadata": map[string]any{}}, k.read(t, metadata))

	_, body := k.send(t, http.MethodPut, metadata, `{"metadata":{"Owner":"team"}}`, http.StatusCreated)
	assert.JSONEq(t, fmt.Sprintf(`{"metadata_ref":%q}`, k.instance.URL+keyManagerPath+metadata), string(body))
	headers, body := k.send(t, http.MethodPost, metadata, `{"key":"Zone","value":"a"}`, http.StatusCreated)
	assert.Equal(t, k.instance.URL+keyManagerPath+metadata+"/zone", headers.Get("Location"))
	assert.JSONEq(t, `{"key":"zone","value":"a"}`, string(body))
	k.send(t, http.MethodPut, metadata+"/zone", `{"key":"zone","value":"b"}`, http.StatusOK)
	assert.Equal(t, map[string]any{"metadata": map[string]any{"owner": "team", "zone": "b"}}, k.read(t, metadata))

	k.refuse(t, http.MethodPost, metadata, `{"key":"zone","value":"c"}`, http.StatusConflict,
		"Conflict. Key in request is already in the secret metadata")
	k.refuse(t, http.MethodPost, metadata, `{"key":"a b","value":"c"}`, http.StatusBadRequest,
		"Invalid Key. Key must be URL safe.")
	k.refuse(t, http.MethodPut, metadata, `{"metadata":{"key":1}}`, http.StatusBadRequest,
		"Invalid Metadata. Keys and Values must be Strings.")
	k.refuse(t, http.MethodPut, metadata+"/zone", `{"key":"owner","value":"c"}`, http.StatusConflict,
		"Key in request data does not match key in the ")

	k.send(t, http.MethodDelete, metadata+"/zone", "", http.StatusNoContent)
	k.refuse(t, http.MethodGet, metadata+"/zone", "", http.StatusNotFound, "Secret metadata not found.")
}

func TestSecretAccessBetweenProjectsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	second := createControlFixture(t, k.instance, secondFixtureBody)
	other := k.as(authenticateSecond(t, k.instance).Token())
	secret := k.create(t, "/secrets", textSecret)
	refused := func(operation string) string {
		return operation + " attempt not allowed - please review your user/project privileges"
	}

	other.refuse(t, http.MethodGet, secret, "", http.StatusForbidden, refused("Secret retrieval"))
	other.refuse(t, http.MethodGet, secret+"/payload", "", http.StatusForbidden, refused("Secret payload retrieval"))
	other.refuse(t, http.MethodDelete, secret, "", http.StatusForbidden, refused("Secret deletion"))
	assert.Equal(t, float64(0), other.read(t, "/secrets")["total"])

	acl := secret + "/acl"
	assert.Equal(t, map[string]any{"read": map[string]any{"project-access": true}}, k.read(t, acl))
	_, body := k.send(t, http.MethodPut, acl, fmt.Sprintf(`{"read":{"users":[%q]}}`, second.UserID), http.StatusOK)
	assert.JSONEq(t, fmt.Sprintf(`{"acl_ref":%q}`, k.instance.URL+keyManagerPath+acl), string(body))

	_, body = other.send(t, http.MethodGet, secret+"/payload", "", http.StatusOK)
	assert.Equal(t, "made-up", string(body))
	assert.Equal(t, float64(1), other.read(t, "/secrets?acl_only=true")["total"])
	other.refuse(t, http.MethodGet, acl, "", http.StatusForbidden, refused("SecretACL(s) retrieval"))
	other.refuse(t, http.MethodDelete, secret, "", http.StatusForbidden, refused("Secret deletion"))

	k.send(t, http.MethodPatch, acl, `{"read":{"project-access":false}}`, http.StatusOK)
	read := k.read(t, acl)["read"].(map[string]any)
	assert.Equal(t, false, read["project-access"])
	assert.Equal(t, []any{second.UserID}, read["users"])
	member := k.as(computeRoleToken(t, k.instance, projectOf(t, k), "member"))
	member.refuse(t, http.MethodGet, secret, "", http.StatusForbidden, refused("Secret retrieval"))
	k.read(t, secret)

	k.send(t, http.MethodDelete, acl, "", http.StatusOK)
	other.refuse(t, http.MethodGet, secret, "", http.StatusForbidden, refused("Secret retrieval"))
	member.read(t, secret)
}

func projectOf(t *testing.T, k keyManagerWire) string {
	t.Helper()
	return volumeProjectID(t, authenticate(t, k.instance))
}

func TestReaderCannotUseSecretsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	reader := k.as(computeRoleToken(t, k.instance, projectOf(t, k), "reader"))

	reader.refuse(t, http.MethodGet, "/secrets", "", http.StatusForbidden,
		"Secret(s) retrieval attempt not allowed - please review your user/project privileges")
	// The policy decides before the content type does.
	reader.refuse(t, http.MethodPost, "/secrets", "{}", http.StatusForbidden,
		"Secret creation attempt not allowed - please review your user/project privileges",
		map[string]string{"Content-Type": "text/plain"})
}

func TestSecretConsumersWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	consumers := secret + "/consumers"
	newer := map[string]string{"OpenStack-API-Version": "key-manager 1.2"}
	const consumer = `{"service":"volume","resource_type":"volumes","resource_id":"example"}`

	headers, body := k.send(t, http.MethodPost, consumers, consumer, http.StatusOK, newer)
	assert.Equal(t, k.instance.URL+keyManagerPath+"/consumers/"+path.Base(secret)+"/consumers", headers.Get("Location"))
	var registered map[string]any
	require.NoError(t, json.Unmarshal(body, &registered))
	assert.Equal(t, []any{map[string]any{
		"service": "volume", "resource_type": "volumes", "resource_id": "example",
	}}, registered["consumers"])
	k.send(t, http.MethodPost, consumers, consumer, http.StatusOK)
	assert.Equal(t, float64(1), k.read(t, consumers)["total"])

	k.refuse(t, http.MethodDelete, secret, "", http.StatusBadRequest,
		"Secret deletion issue seen - Secret cannot be deleted as it has consumers..", newer)
	k.refuse(t, http.MethodDelete, secret+"?force=maybe", "", http.StatusBadRequest,
		"URI provided invalid query string parameters.", newer)
	k.send(t, http.MethodDelete, consumers, consumer, http.StatusOK)
	k.refuse(t, http.MethodDelete, consumers, consumer, http.StatusNotFound, "Consumer not found.")
	k.send(t, http.MethodPost, consumers, consumer, http.StatusOK)
	k.send(t, http.MethodDelete, secret+"?force=true", "", http.StatusNoContent, newer)
}

func TestContainersWire(t *testing.T) {
	k := newKeyManagerWire(t)
	origin := k.instance.URL + keyManagerPath
	certificate := origin + k.create(t, "/secrets", `{"name":"certificate"}`)
	key := origin + k.create(t, "/secrets", `{"name":"key"}`)
	const prefix = "Provided object does not match schema 'Container': "

	container := k.create(t, "/containers", fmt.Sprintf(
		`{"name":"tls","type":"certificate","secret_refs":[{"name":"certificate","secret_ref":%q}]}`, certificate))
	view := k.read(t, container)
	assert.Equal(t, "certificate", view["type"])
	assert.Equal(t, []any{map[string]any{"name": "certificate", "secret_ref": certificate}}, view["secret_refs"])
	assert.Equal(t, []any{}, view["consumers"])
	assert.Equal(t, float64(1), k.read(t, "/containers?type=certificate")["total"])
	assert.Equal(t, float64(0), k.read(t, "/containers?type=rsa")["total"])

	k.refuse(t, http.MethodPost, "/containers", fmt.Sprintf(
		`{"type":"certificate","secret_refs":[{"name":"private_key","secret_ref":%q}]}`, key), http.StatusBadRequest,
		prefix+"The minimum required reference name is 'certificate' for Certificate type. Invalid property: 'secret_refs'")
	k.refuse(t, http.MethodPost, "/containers", fmt.Sprintf(
		`{"type":"generic","secret_refs":[{"name":"a","secret_ref":%[1]q},{"name":"b","secret_ref":%[1]q}]}`, key),
		http.StatusBadRequest, prefix+"Duplicate secret ids are not allowed. Invalid property: 'secret_refs'")
	k.refuse(t, http.MethodPost, "/containers",
		`{"type":"generic","secret_refs":[{"name":"a","secret_ref":"https://other.example/v1/secrets/x"}]}`,
		http.StatusBadRequest, "Provided field value is not supported")
	k.refuse(t, http.MethodPost, "/containers", fmt.Sprintf(
		`{"type":"generic","secret_refs":[{"name":"a","secret_ref":%q}]}`, origin+"/secrets/absent"),
		http.StatusNotFound, "Secret provided for 'a' doesn't exist.")
	k.refuse(t, http.MethodPost, container+"/secrets", `{}`, http.StatusBadRequest,
		"Only 'generic' containers can be modified.")

	generic := k.create(t, "/containers", `{"type":"generic"}`)
	reference := fmt.Sprintf(`{"name":"key","secret_ref":%q}`, key)
	k.send(t, http.MethodPost, generic+"/secrets", reference, http.StatusCreated)
	k.send(t, http.MethodPost, generic+"/secrets", reference, http.StatusConflict)
	k.send(t, http.MethodDelete, generic+"/secrets", reference, http.StatusNoContent)
	k.refuse(t, http.MethodDelete, generic+"/secrets", reference, http.StatusNotFound,
		"Secret provided is not in the container")

	k.send(t, http.MethodDelete, container, "", http.StatusNoContent)
	k.refuse(t, http.MethodGet, container, "", http.StatusNotFound, "Secrets container not found.")
}

func TestContainerAccessBetweenProjectsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	second := createControlFixture(t, k.instance, secondFixtureBody)
	other := k.as(authenticateSecond(t, k.instance).Token())
	container := k.create(t, "/containers", `{"type":"generic"}`)
	const consumer = `{"name":"listener","URL":"https://example.test/listener"}`

	other.refuse(t, http.MethodGet, container, "", http.StatusForbidden,
		"Container retrieval attempt not allowed - please review your user/project privileges")
	k.send(t, http.MethodPut, container+"/acl", fmt.Sprintf(`{"read":{"users":[%q]}}`, second.UserID), http.StatusOK)
	other.read(t, container)
	k.send(t, http.MethodPost, container+"/consumers", consumer, http.StatusOK)

	other.refuse(t, http.MethodDelete, container+"/consumers", consumer, http.StatusForbidden,
		"Not Allowed. Sorry, only the creator of a consumer can delete it.")
	other.refuse(t, http.MethodDelete, container, "", http.StatusForbidden,
		"Container deletion attempt not allowed - please review your user/project privileges")
}

func TestOrdersWire(t *testing.T) {
	k := newKeyManagerWire(t)
	order := k.create(t, "/orders", `{"type":"key","meta":{"name":"volume key","algorithm":"aes","bit_length":256}}`)

	view := k.read(t, order)
	assert.Equal(t, "ACTIVE", view["status"])
	assert.Equal(t, "Unknown", view["sub_status"])
	assert.Equal(t, map[string]any{
		"name": "volume key", "algorithm": "aes", "bit_length": float64(256), "expiration": nil,
	}, view["meta"])
	secret := strings.TrimPrefix(view["secret_ref"].(string), k.instance.URL+keyManagerPath)
	_, payload := k.send(t, http.MethodGet, secret+"/payload", "", http.StatusOK)
	assert.Len(t, payload, 32)
	assert.Equal(t, "symmetric", k.read(t, secret)["secret_type"])

	createControlFixture(t, k.instance, secondFixtureBody)
	other := k.as(authenticateSecond(t, k.instance).Token())
	other.refuse(t, http.MethodGet, order, "", http.StatusNotFound, "Order not found.")

	const nested = "Provided object does not match schema 'Secret' within 'Order': "
	k.refuse(t, http.MethodPost, "/orders", `{"type":"key","meta":{"algorithm":7}}`, http.StatusBadRequest,
		nested+"7 is not of type 'string'. Invalid property: 'algorithm'")
	k.refuse(t, http.MethodPost, "/orders", `{"type":"key","meta":{"algorithm":"aes"}}`, http.StatusBadRequest,
		"Provided object does not match schema 'Order': 'bit_length' is required field for key type order. "+
			"Invalid property: 'meta'")
	k.refuse(t, http.MethodPost, "/orders", `{"type":"key","meta":{"algorithm":"aes","bit_length":7}}`,
		http.StatusBadRequest, "Provided field value is not supported")
	k.refuse(t, http.MethodPut, "/orders", `{}`, http.StatusMethodNotAllowed, "Order update is not supported.")

	failed := k.read(t, k.create(t, "/orders", `{"type":"asymmetric","meta":{"algorithm":"aes","bit_length":256}}`))
	assert.Equal(t, "ERROR", failed["status"])
	assert.Equal(t, "400", failed["error_status_code"])

	k.send(t, http.MethodDelete, order, "", http.StatusNoContent)
	k.read(t, secret)
}

func TestHeldOrdersWire(t *testing.T) {
	k := newKeyManagerWire(t)
	const body = `{"type":"key","meta":{"algorithm":"aes","bit_length":128}}`
	control(t, k.instance, http.MethodPut, "/key-manager/hold-orders", http.StatusNoContent)
	completed, failed := k.create(t, "/orders", body), k.create(t, "/orders", body)
	require.Equal(t, "PENDING", k.read(t, completed)["status"])

	control(t, k.instance, http.MethodPut, "/key-manager"+completed+"/complete-create", http.StatusNoContent)
	control(t, k.instance, http.MethodPut, "/key-manager"+failed+"/fail-create", http.StatusNoContent)
	control(t, k.instance, http.MethodPut, "/key-manager"+failed+"/fail-create", http.StatusConflict)
	control(t, k.instance, http.MethodPut, "/key-manager/orders/absent/fail-create", http.StatusNotFound)
	control(t, k.instance, http.MethodDelete, "/key-manager/hold-orders", http.StatusNoContent)

	assert.Equal(t, "ACTIVE", k.read(t, completed)["status"])
	assert.Equal(t, "500", k.read(t, failed)["error_status_code"])
	assert.Equal(t, "ACTIVE", k.read(t, k.create(t, "/orders", body))["status"])
}

func TestResetRemovesKeyManagerStateWire(t *testing.T) {
	k := newKeyManagerWire(t)
	k.create(t, "/secrets", textSecret)
	k.create(t, "/containers", `{"type":"generic"}`)

	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)

	k = k.as(authenticate(t, k.instance).Token())
	assert.Equal(t, float64(0), k.read(t, "/secrets")["total"])
	assert.Equal(t, float64(0), k.read(t, "/containers")["total"])
}

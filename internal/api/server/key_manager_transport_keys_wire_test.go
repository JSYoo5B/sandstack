package server_test

import (
	"net/http"
	"path"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	storeCryptoPlugin   = "barbican.plugin.store_crypto.StoreCryptoAdapterPlugin"
	unknownTransportKey = "11111111-2222-4333-8444-555555555555"
)

func createTransportKeyWire(t *testing.T, admin keyManagerWire, plugin string) string {
	t.Helper()
	headers, data := admin.send(t, http.MethodPost, "/transport_keys",
		`{"plugin_name":"`+plugin+`","transport_key":"made-up key"}`, http.StatusCreated)
	location := headers.Get("Location")
	require.JSONEq(t, `{"transport_key_ref":"`+location+`"}`, string(data))
	require.Equal(t, admin.instance.URL+keyManagerPath+"/transport_keys/"+path.Base(location), location)
	return path.Base(location)
}

func TestTransportKeysWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	root := k.instance.URL + keyManagerPath + "/transport_keys"
	browser := map[string]string{"Accept": "text/html"}
	require.Equal(t, map[string]any{"transport_keys": []any{}, "total": 0.0}, k.read(t, "/transport_keys"))

	first := createTransportKeyWire(t, admin, "plugin.one")
	second := createTransportKeyWire(t, admin, "plugin.two")

	assert.Equal(t, map[string]any{
		"transport_keys": []any{root + "/" + first}, "total": 2.0, "next": root + "?limit=1&offset=1",
	}, k.read(t, "/transport_keys?limit=1"))
	assert.Equal(t, map[string]any{
		"transport_keys": []any{root + "/" + second}, "total": 1.0,
	}, k.read(t, "/transport_keys?plugin_name=plugin.two"))
	shown := k.read(t, "/transport_keys/"+first, browser)
	assert.Regexp(t, `^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(\.\d{6})?$`, shown["created_at"])
	assert.Equal(t, map[string]any{
		"id": first, "plugin_name": "plugin.one", "transport_key": "made-up key", "status": "ACTIVE",
		"created_at": shown["created_at"], "updated_at": shown["created_at"], "deleted": false, "deleted_at": nil,
	}, shown)

	admin.send(t, http.MethodDelete, "/transport_keys/"+first, "", http.StatusNoContent)

	assert.Equal(t, 1.0, k.read(t, "/transport_keys")["total"])
	admin.refuse(t, http.MethodDelete, "/transport_keys/"+first, "", http.StatusNotFound,
		"Not Found. Transport Key not found.")
	k.refuse(t, http.MethodGet, "/transport_keys/"+first, "", http.StatusInternalServerError,
		"Transport Key retrieval failure seen - please contact site administrator.")
	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)
	k.token = authenticate(t, k.instance).Token()
	assert.Equal(t, 0.0, k.read(t, "/transport_keys")["total"])
}

func TestTransportKeyRefusalsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	key := "/transport_keys/" + createTransportKeyWire(t, admin, "plugin.one")
	const prefix = "Provided object does not match schema 'Transport Key': "

	k.refuse(t, http.MethodPost, "/transport_keys", "{}", http.StatusForbidden,
		"Transport Key Creation attempt not allowed - please review your user/project privileges")
	k.refuse(t, http.MethodDelete, key, "", http.StatusForbidden,
		"Transport Key deletion attempt not allowed - please review your user/project privileges")
	admin.refuse(t, http.MethodPost, "/transport_keys", `{"plugin_name":" "}`, http.StatusBadRequest,
		prefix+"plugin_name must be provided. Invalid property: 'plugin_name'")
	admin.refuse(t, http.MethodPost, "/transport_keys", `{"plugin_name":"plugin.one"}`, http.StatusBadRequest,
		prefix+"transport_key must be provided. Invalid property: 'transport_key'")
	k.refuse(t, http.MethodGet, "/transport_keys/example", "", http.StatusNotFound,
		"Not Found. Provided transport key id is invalid.")
	k.refuse(t, http.MethodPut, "/transport_keys", "", http.StatusMethodNotAllowed, "")
	// Barbican declares no JSON for a single key, although it answers in JSON.
	k.refuse(t, http.MethodGet, key, "", http.StatusNotAcceptable, nil,
		map[string]string{"Accept": "application/json"})
}

func TestSecretsWithTransportKeysWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	usable := createTransportKeyWire(t, admin, storeCryptoPlugin)
	foreign := createTransportKeyWire(t, admin, "plugin.one")
	named := func(key string) string {
		return `{"payload":"made-up","payload_content_type":"text/plain","transport_key_id":"` + key + `"}`
	}
	text := map[string]string{"Content-Type": "text/plain"}
	const (
		notFound = " issue seen - Provided transport key was not found.."
		noPlugin = " issue seen - No plugin was found that could support your request."
	)

	k.refuse(t, http.MethodPost, "/secrets", `{"transport_key_needed":"true"}`, http.StatusBadRequest,
		"Secret creation issue seen - Secret store supported plugin not found..")
	k.refuse(t, http.MethodPost, "/secrets", named(unknownTransportKey), http.StatusBadRequest,
		"Secret creation"+notFound)
	k.refuse(t, http.MethodPost, "/secrets", named(foreign), http.StatusBadRequest, "Secret creation"+noPlugin)
	require.Equal(t, 0.0, k.read(t, "/secrets")["total"])

	stored := k.create(t, "/secrets", named(usable))
	empty := k.create(t, "/secrets", `{"transport_key_id":"`+unknownTransportKey+`"}`)

	assert.Equal(t, "ACTIVE", k.read(t, stored+"?transport_key_needed=true")["status"])
	k.refuse(t, http.MethodGet, empty+"?transport_key_needed=true", "", http.StatusInternalServerError,
		"Secret retrieval failure seen - please contact site administrator.")
	k.refuse(t, http.MethodPut, empty+"?transport_key_id="+unknownTransportKey, "made-up",
		http.StatusBadRequest, "Secret update"+notFound, text)
	k.refuse(t, http.MethodPut, empty+"?transport_key_id="+foreign, "made-up",
		http.StatusBadRequest, "Secret update"+noPlugin, text)
	k.send(t, http.MethodPut, empty+"?transport_key_id="+usable, "made-up", http.StatusNoContent, text)

	payload := stored + "/payload?trans_wrapped_session_key=made-up"
	plain := map[string]string{"Accept": "text/plain"}
	k.refuse(t, http.MethodGet, payload, "", http.StatusBadRequest,
		"Transport key wrapped session key has been provided to wrap secrets for retrieval, "+
			"but the transport key id has not been provided.", plain)
	k.refuse(t, http.MethodGet, payload+"&transport_key_id="+unknownTransportKey, "", http.StatusInternalServerError,
		"Secret payload retrieval failure seen - please contact site administrator.", plain)
	_, data := k.send(t, http.MethodGet, payload+"&transport_key_id="+usable, "", http.StatusOK, plain)
	assert.Equal(t, "made-up", string(data))
}

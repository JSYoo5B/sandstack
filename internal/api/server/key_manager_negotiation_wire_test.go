package server_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/pecan/pecan/blob/5cbd61b98f679fafe04c798b1817922c2592c061/pecan/core.py#L434-L448
func TestKeyManagerJSONSuffixWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	plain := map[string]string{"Accept": "text/plain"}

	k.send(t, http.MethodPost, "/secrets.json", textSecret, http.StatusCreated)
	assert.Equal(t, 2.0, k.read(t, "/secrets.json", plain)["total"])
	assert.Equal(t, 2.0, k.read(t, "/secrets.JSON/")["total"])
	assert.Equal(t, "example", k.read(t, secret+".json")["name"])
	k.refuse(t, http.MethodGet, "/secrets", "", http.StatusNotAcceptable, nil, plain)
	k.refuse(t, http.MethodDelete, "/secrets.json", "", http.StatusNotFound, nil)
	k.refuse(t, http.MethodGet, "/secrets/.json", "", http.StatusNotFound,
		"Not Found. Provided secret id is invalid.")

	k.send(t, http.MethodPut, secret+"/metadata", `{"metadata":{"app":"1"}}`, http.StatusCreated)
	assert.Equal(t, "1", k.read(t, secret+"/metadata/app.json")["value"])
}

func TestKeyManagerRedirectsJSONHomeWire(t *testing.T) {
	k := newKeyManagerWire(t)
	target := k.instance.URL + keyManagerPath + "/"
	get := func(accept string) (*http.Response, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, k.instance.URL+"/key-manager/", nil)
		require.NoError(t, err)
		req.Header.Set("Accept", accept)
		response, err := k.instance.Client().Transport.RoundTrip(req)
		require.NoError(t, err)
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		return response, string(data)
	}

	response, body := get("application/json-home")
	assert.Equal(t, http.StatusFound, response.StatusCode)
	assert.Equal(t, target, response.Header.Get("Location"))
	assert.Equal(t, "302 Found\n\nThe resource was found at "+target+"; you should be redirected automatically.  ", body)

	response, body = get("application/json-home, application/json;q=0.5")
	assert.Equal(t, http.StatusFound, response.StatusCode)
	assert.JSONEq(t, `{"code":302,"title":"Found","description":null}`, body)

	response, _ = get("application/json-home, application/json")
	assert.Equal(t, http.StatusMultipleChoices, response.StatusCode)
}

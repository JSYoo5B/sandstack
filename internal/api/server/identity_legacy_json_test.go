package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsumerNormalizesOnlyRootKeysAndPreservesLargeJSONIntegers(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	status, body := keystoneRequest(t, instance, admin, http.MethodPost, "/OS-OAUTH1/consumers",
		`{"consumer":{"description":null,"external-id":{"nested-key":1},`+
			`"external_id":{"nested-key":2},"large":123456789012345678901234567890,`+
			`"decimal":0.12345678901234567890123456789}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	var response struct {
		Consumer map[string]json.RawMessage `json:"consumer"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.NotContains(t, response.Consumer, "external-id")
	assert.JSONEq(t, `{"nested-key":2}`, string(response.Consumer["external_id"]))
	assert.Equal(t, "123456789012345678901234567890", string(response.Consumer["large"]))
	assert.Equal(t, "0.12345678901234568", string(response.Consumer["decimal"]))
	var id string
	require.NoError(t, json.Unmarshal(response.Consumer["id"], &id))
	status, body = keystoneRequest(t, instance, admin, http.MethodPatch, "/OS-OAUTH1/consumers/"+id,
		`{"consumer":{"external-id":{"nested-key":3}}}`)
	require.Equal(t, http.StatusOK, status, "%s", body)
	response.Consumer = nil
	require.NoError(t, json.Unmarshal(body, &response))
	assert.NotContains(t, response.Consumer, "secret")
	assert.NotContains(t, response.Consumer, "external-id")
	assert.JSONEq(t, `{"nested-key":3}`, string(response.Consumer["external_id"]))
	assert.Equal(t, "123456789012345678901234567890", string(response.Consumer["large"]))
	assert.Equal(t, "0.12345678901234568", string(response.Consumer["decimal"]))
}

func TestDomainConfigPreservesLargeJSONIntegersThroughLegacyRequestParsing(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	status, body := keystoneRequest(t, instance, admin, http.MethodPut, "/domains/default/config",
		`{"config":{"identity":{"list_limit":123456789012345678901234567890}}}`)
	require.Equal(t, http.StatusCreated, status, "%s", body)
	assert.JSONEq(t, `{"config":{"identity":{"list_limit":123456789012345678901234567890}}}`, string(body))
	status, body = keystoneRequest(t, instance, admin, http.MethodGet, "/domains/default/config/identity/list_limit", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var response struct {
		Config map[string]json.RawMessage `json:"config"`
	}
	require.NoError(t, json.Unmarshal(body, &response))
	assert.Equal(t, "123456789012345678901234567890", string(response.Config["list_limit"]))
}

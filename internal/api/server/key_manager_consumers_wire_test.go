package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSecretConsumersFollowTheMicroversionWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	version := func(value string) map[string]string {
		return map[string]string{"OpenStack-API-Version": "key-manager " + value}
	}
	const consumer = `{"service":"image","resource_type":"images","resource_id":"example"}`
	k.send(t, http.MethodPost, secret+"/consumers", consumer, http.StatusOK)

	oldest, newer := k.read(t, secret, version("1.0")), k.read(t, secret, version("1.1"))

	assert.NotContains(t, oldest, "consumers")
	assert.Equal(t, []any{map[string]any{
		"service": "image", "resource_type": "images", "resource_id": "example",
	}}, newer["consumers"])
	k.send(t, http.MethodDelete, secret, "", http.StatusNoContent, version("1.1"))
	k.refuse(t, http.MethodGet, secret+"/consumers", "", http.StatusNotFound, "Secret not found.")
}

func TestSecretConsumersNeedAccessToTheSecretWire(t *testing.T) {
	k := newKeyManagerWire(t)
	secret := k.create(t, "/secrets", textSecret)
	const consumer = `{"service":"image","resource_type":"images","resource_id":"example"}`
	reader := k.as(computeRoleToken(t, k.instance, projectOf(t, k), "reader"))

	reader.refuse(t, http.MethodPost, secret+"/consumers", consumer, http.StatusForbidden,
		"SecretConsumer creation attempt not allowed - please review your user/project privileges")
	assert.Equal(t, 0.0, k.read(t, secret+"/consumers")["total"])
}

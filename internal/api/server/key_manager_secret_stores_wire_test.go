package server_test

import (
	"net/http"
	"testing"
)

func TestSecretStoresNeedMultipleBackendsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	const disabled = "Not Found. Multiple backends support is not enabled in service configuration."

	for _, path := range []string{
		"/secret-stores", "/secret-stores/global-default", "/secret-stores/preferred",
		"/secret-stores/" + unknownTransportKey, "/secret-stores/" + unknownTransportKey + "/preferred",
	} {
		k.refuse(t, http.MethodGet, path, "", http.StatusNotFound, disabled)
	}
	k.refuse(t, http.MethodPost, "/secret-stores/preferred", "", http.StatusNotFound, disabled)
	k.refuse(t, http.MethodPost, "/secret-stores", "", http.StatusMethodNotAllowed, "")
}

func TestSecretMigrationNeedsMultipleBackendsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	admin := newQuotaAdmin(t, k)
	target := k.create(t, "/secrets", textSecret) + "/secret-store/" + unknownTransportKey
	latest := map[string]string{"OpenStack-API-Version": "key-manager 1.3"}
	older := map[string]string{"OpenStack-API-Version": "key-manager 1.2"}

	admin.refuse(t, http.MethodPut, target, "", http.StatusNotFound, "", older)
	admin.refuse(t, http.MethodPut, target, "", http.StatusBadRequest,
		"Secret store migration issue seen - Multiple secret store backends are not enabled..", latest)
	admin.refuse(t, http.MethodGet, target, "", http.StatusMethodNotAllowed, "", latest)
	k.refuse(t, http.MethodPut, target, "", http.StatusForbidden,
		"Secret store migration attempt not allowed - please review your user/project privileges", latest)
}

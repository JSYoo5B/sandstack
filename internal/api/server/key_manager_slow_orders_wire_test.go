package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const slowOrder = `{"type":"asymmetric","meta":{"algorithm":"dsa","bit_length":4096}}`

// createSlowOrders returns an order that waits behind others, so that it cannot
// finish during a test.
func createSlowOrders(t *testing.T, k keyManagerWire) string {
	t.Helper()
	for range 5 {
		k.create(t, "/orders", slowOrder)
	}
	return k.create(t, "/orders", slowOrder)
}

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/controllers/orders.py#L199-L208
func TestSlowOrderIsPendingAfterItsResponseWire(t *testing.T) {
	k := newKeyManagerWire(t)

	order := createSlowOrders(t, k)

	view := k.read(t, order)
	assert.Equal(t, "PENDING", view["status"])
	assert.NotContains(t, view, "container_ref")
	small := k.create(t, "/orders", `{"type":"asymmetric","meta":{"algorithm":"rsa","bit_length":1024}}`)
	assert.Equal(t, "ACTIVE", k.read(t, small)["status"])

	control(t, k.instance, http.MethodPut, "/key-manager"+order+"/complete-create", http.StatusNoContent)
	assert.Equal(t, "PENDING", k.read(t, order)["status"])
	control(t, k.instance, http.MethodPut, "/key-manager"+order+"/fail-create", http.StatusNoContent)
	assert.Equal(t, "ERROR", k.read(t, order)["status"])
	k.send(t, http.MethodDelete, order, "", http.StatusNoContent)

	// The reset ends the generation for the other orders.
	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)
}

func TestResetDiscardsOrdersBeingGeneratedWire(t *testing.T) {
	k := newKeyManagerWire(t)
	order := createSlowOrders(t, k)
	require.Equal(t, "PENDING", k.read(t, order)["status"])

	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)

	k = k.as(authenticate(t, k.instance).Token())
	k.refuse(t, http.MethodGet, order, "", http.StatusNotFound, "Order not found.")
	for _, collection := range []string{"/orders", "/containers", "/secrets"} {
		assert.Equal(t, 0.0, k.read(t, collection)["total"], collection)
	}
}

func TestSlowOrdersDoNotDelayOtherProjectsWire(t *testing.T) {
	k := newKeyManagerWire(t)
	other := newQuotaAdmin(t, k)
	waiting := createSlowOrders(t, k)
	other.refuse(t, http.MethodGet, waiting, "", http.StatusNotFound, "Order not found.")

	order := other.create(t, "/orders", `{"type":"asymmetric","meta":{"algorithm":"rsa","bit_length":4096}}`)

	assert.Eventually(t, func() bool { return other.read(t, order)["status"] == "ACTIVE" },
		time.Minute, 50*time.Millisecond)
	assert.Equal(t, "PENDING", k.read(t, waiting)["status"])
	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)
}

// Many of these at once would leave no processor for other requests.
func TestOrdersForLargeDSAKeysAreProcessedInTheBackgroundWire(t *testing.T) {
	k := newKeyManagerWire(t)
	createSlowOrders(t, k)

	order := k.create(t, "/orders", `{"type":"asymmetric","meta":{"algorithm":"dsa","bit_length":2048}}`)

	assert.Equal(t, "PENDING", k.read(t, order)["status"])
	control(t, k.instance, http.MethodPost, "/reset", http.StatusNoContent)
}

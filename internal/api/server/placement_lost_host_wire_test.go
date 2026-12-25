package server_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Compute reports to Placement only what may have changed. A provider that a
// client deleted still comes back with what the servers hold, and an
// allocation that a client deleted stays deleted.
func TestPlacementRestoresTheHostThatAClientDeletedWire(t *testing.T) {
	caller := newPlacementCaller(t)
	host := "/resource_providers/" + hypervisorUUID
	allocation := "/allocations/" + fixtureServerID
	original := caller.held(fixtureServerID)

	caller.must(http.StatusConflict, http.MethodDelete, "1.39", host, "")
	caller.must(http.StatusNoContent, http.MethodDelete, "1.39", allocation, "")
	released := caller.held(fixtureServerID)
	caller.must(http.StatusNoContent, http.MethodDelete, "1.39", host, "")
	provider := caller.must(http.StatusOK, http.MethodGet, "1.39", host, "")
	restored := caller.held(fixtureServerID)

	assert.NotEmpty(t, original)
	assert.Empty(t, released)
	assert.Contains(t, string(provider), `"name":"sandstack"`)
	assert.Equal(t, original, restored)
}

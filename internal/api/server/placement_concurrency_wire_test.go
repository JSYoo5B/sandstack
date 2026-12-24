package server_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPlacementSurvivesAResetDuringConcurrentWorkWire(t *testing.T) {
	caller := newPlacementCaller(t)
	member := authenticate(t, caller.instance).Token()
	send := func(method, path, body string) {
		token := caller.token
		if strings.HasPrefix(path, "/compute") {
			token = member
		}
		headers := map[string]string{
			"X-Auth-Token": token, "OpenStack-API-Version": "placement 1.12",
			"X-SandStack-Admin-Token": adminToken,
		}
		sent, err := http.NewRequestWithContext(t.Context(), method, caller.instance.URL+path, strings.NewReader(body))
		if !assert.NoError(t, err) {
			return
		}
		for name, value := range headers {
			sent.Header.Set(name, value)
		}
		if body != "" {
			sent.Header.Set("Content-Type", "application/json")
		}
		response, err := http.DefaultClient.Do(sent)
		if assert.NoError(t, err) {
			assert.Less(t, response.StatusCode, http.StatusInternalServerError, "%s %s", method, path)
			assert.NoError(t, response.Body.Close())
		}
	}
	hold := `{"allocations":{"` + hypervisorUUID + `":{"resources":{"VCPU":1}}},"project_id":"p","user_id":"u"}`
	var working sync.WaitGroup
	for _, work := range [][3]string{
		{http.MethodPut, "/placement/allocations/" + placementOwner, hold},
		{http.MethodDelete, "/placement/allocations/" + placementOwner, ""},
		{http.MethodGet, "/placement/allocation_candidates?resources=VCPU:1", ""},
		{http.MethodPost, "/compute/v2.1/servers/" + fixtureServerID + "/action", `{"resize":{"flavorRef":"2"}}`},
		{http.MethodPost, "/compute/v2.1/servers/" + fixtureServerID + "/action", `{"revertResize":null}`},
	} {
		working.Go(func() {
			for range 40 {
				send(work[0], work[1], work[2])
			}
		})
	}
	working.Wait()
	working.Go(func() {
		for range 20 {
			send(http.MethodGet, "/placement/resource_providers", "")
		}
	})
	working.Go(func() { send(http.MethodPost, "/_sandstack/reset", "") })
	working.Wait()

	caller.token = placementAdmin(t, caller.instance).Token()

	assert.Empty(t, caller.hostConsumers())
}

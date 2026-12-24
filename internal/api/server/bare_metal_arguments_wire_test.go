package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each controller of Ironic declares the arguments that it takes, and refuses
// any other.
func TestBareMetalTakesOnlyTheArgumentsOfARoute(t *testing.T) {
	const paging = "limit=5 sort_key=uuid sort_dir=desc"
	wire := newBareMetalWire(t)
	chassis, _ := wire.send(http.MethodPost, "/chassis", `{}`, http.StatusCreated)
	chassisPath := "/chassis/" + chassis["uuid"].(string)
	uuid := wire.createNode(`{"driver":"fake-hardware"}`)
	node := "/nodes/" + uuid
	group, _ := wire.send(http.MethodPost, "/portgroups",
		`{"node_uuid":"`+uuid+`","address":"52:54:00:00:01:01"}`, http.StatusCreated)
	groupPath := "/portgroups/" + group["uuid"].(string)
	wire.send(http.MethodPost, "/ports", `{"node_uuid":"`+uuid+`","address":"52:54:00:00:01:02"}`, http.StatusCreated)
	wire.provision(uuid, "manage")
	wire.provision(uuid, "provide")
	history, _ := wire.send(http.MethodGet, node+"/history", "", http.StatusOK)
	events, _ := history["history"].([]any)
	require.NotEmpty(t, events)
	event := events[0].(map[string]any)["uuid"].(string)
	groupFilters := paging + " node=" + uuid + " address=52:54:00:00:01:01 shard=s1 conductor_groups=g1 marker=" +
		group["uuid"].(string)

	for path, accepted := range map[string]string{
		"/chassis":                    paging + " fields=uuid detail=True marker=" + chassis["uuid"].(string),
		"/chassis/detail":             paging + " marker=" + chassis["uuid"].(string),
		chassisPath:                   "fields=uuid",
		chassisPath + "/nodes":        paging + " fields=uuid detail=True maintenance=False",
		chassisPath + "/nodes/detail": paging + " maintenance=False",
		"/portgroups":                 groupFilters + " fields=uuid detail=True",
		"/portgroups/detail":          groupFilters,
		groupPath:                     "fields=uuid",
		groupPath + "/ports":          paging + " fields=uuid detail=True address=52:54:00:00:01:02",
		groupPath + "/ports/detail":   paging + " address=52:54:00:00:01:02",
		node + "/portgroups":          paging + " fields=uuid detail=True",
		node + "/portgroups/detail":   paging,
		node + "/ports":               paging + " fields=uuid detail=True",
		node + "/ports/detail":        paging,
		node + "/history":             paging + " detail=True marker=" + event,
	} {
		t.Run(strings.NewReplacer(uuid, "node", chassisPath, "/chassis/uuid", groupPath, "/portgroups/uuid").Replace(path),
			func(t *testing.T) {
				wire.t = t
				for _, argument := range strings.Fields(accepted) {
					wire.send(http.MethodGet, path+"?"+argument, "", http.StatusOK)
				}

				message := wire.refused(http.MethodGet, path+"?color=red", "", http.StatusBadRequest)

				assert.Equal(t, "Unexpected arguments: color", message)
			})
	}

	t.Run("detail is not an argument of a detailed list", func(t *testing.T) {
		wire.t = t
		for _, path := range []string{"/chassis/detail", "/portgroups/detail"} {
			message := wire.refused(http.MethodGet, path+"?detail=True", "", http.StatusBadRequest)

			assert.Equal(t, "Unexpected arguments: detail", message)
		}
	})
	t.Run("history event", func(t *testing.T) {
		wire.t = t
		path := node + "/history/" + instanceOfOther

		message := wire.refused(http.MethodGet, path+"?color=red", "", http.StatusBadRequest)

		assert.Equal(t, "Unexpected arguments: color", message)
		wire.refused(http.MethodGet, path, "", http.StatusNotFound)
	})
	t.Run("virtual media", func(t *testing.T) {
		wire.t = t
		status, _, data := request(t, wire.instance, http.MethodDelete,
			bareMetalPath+node+"/vmedia?"+url.Values{"device_types": {"cdrom"}}.Encode(), "", map[string]string{
				"X-Auth-Token": wire.token, "X-OpenStack-Ironic-API-Version": wire.version,
			})
		require.NotContains(t, string(data), "Unexpected arguments")

		message := wire.refused(http.MethodDelete, node+"/vmedia?color=red", "", http.StatusBadRequest)

		assert.Equal(t, http.StatusNoContent, status)
		assert.Equal(t, "Unexpected arguments: color", message)
	})
}

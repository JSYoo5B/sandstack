package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type wireReply struct {
	status int
	body   []byte
	err    error
}

func concurrentCall(
	t *testing.T, instance *httptest.Server, token, method, path, body string,
) wireReply {
	req, err := http.NewRequestWithContext(t.Context(), method, instance.URL+path, strings.NewReader(body))
	if err != nil {
		return wireReply{err: err}
	}
	req.Header.Set("X-Auth-Token", token)
	if strings.HasPrefix(path, "/_sandstack/") {
		req.Header.Set("X-SandStack-Admin-Token", adminToken)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := instance.Client().Do(req)
	if err != nil {
		return wireReply{err: err}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return wireReply{status: response.StatusCode, body: data, err: err}
}

func concurrently(count int, call func(int) wireReply) []wireReply {
	replies := make([]wireReply, count)
	start := make(chan struct{})
	var group sync.WaitGroup
	for i := range count {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			replies[i] = call(i)
		}()
	}
	close(start)
	group.Wait()
	return replies
}

func TestNovaConcurrentCreatesStayWithinQuota(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, projectID := primaryComputeToken(t, instance)
	admin := issueAdminToken(t, instance, "").ID
	status, _, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-sets/"+projectID,
		`{"quota_set":{"instances":3}}`, "")
	require.Equal(t, http.StatusOK, status, "%s", body)

	replies := concurrently(16, func(int) wireReply {
		return concurrentCall(t, instance, member, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1"}}`)
	})

	statuses := map[int]int{}
	for _, reply := range replies {
		require.NoError(t, reply.err)
		statuses[reply.status]++
	}
	assert.Equal(t, map[int]int{http.StatusAccepted: 2, http.StatusForbidden: 14}, statuses)
}

func TestNovaConcurrentCreatesRespectAntiAffinity(t *testing.T) {
	instance := startServer(t, "")
	clients := newBootClients(t, instance)
	prepareBootNetwork(t, clients.network)
	member, _ := primaryComputeToken(t, instance)
	status, _, body := quotaCall(t, instance, member, http.MethodPost, "/os-server-groups",
		`{"server_group":{"name":"apart","policies":["anti-affinity"]}}`, "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var group struct {
		ServerGroup struct{ ID string } `json:"server_group"`
	}
	require.NoError(t, json.Unmarshal(body, &group))

	replies := concurrently(8, func(int) wireReply {
		return concurrentCall(t, instance, member, http.MethodPost, computePath+"/servers",
			`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1"},`+
				`"os:scheduler_hints":{"group":"`+group.ServerGroup.ID+`"}}`)
	})

	for _, reply := range replies {
		require.NoError(t, reply.err)
		require.Equal(t, http.StatusAccepted, reply.status, "%s", reply.body)
	}
	status, _, body = quotaCall(t, instance, member, http.MethodGet, "/servers/detail?status=ACTIVE&name=web", "", "")
	require.Equal(t, http.StatusOK, status, "%s", body)
	var listed struct{ Servers []struct{ ID string } }
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Len(t, listed.Servers, 1)
}

func TestNovaConcurrentCreateAndResizeStayWithinQuota(t *testing.T) {
	for range 20 {
		instance := startServer(t, "")
		clients := newBootClients(t, instance)
		prepareBootNetwork(t, clients.network)
		member, projectID := primaryComputeToken(t, instance)
		admin := issueAdminToken(t, instance, "").ID
		status, _, body := quotaCall(t, instance, admin, http.MethodPut, "/os-quota-sets/"+projectID,
			`{"quota_set":{"ram":2048}}`, "")
		require.Equal(t, http.StatusOK, status, "%s", body)

		replies := concurrently(2, func(i int) wireReply {
			if i == 0 {
				return concurrentCall(t, instance, member, http.MethodPost, computePath+"/servers",
					`{"server":{"name":"web","imageRef":"`+fixtureImageID+`","flavorRef":"1"}}`)
			}
			return concurrentCall(t, instance, member, http.MethodPost,
				computePath+"/servers/"+fixtureServerID+"/action", `{"resize":{"flavorRef":"2"}}`)
		})

		require.NoError(t, replies[0].err)
		require.NoError(t, replies[1].err)
		refused := 0
		for _, reply := range replies {
			if reply.status == http.StatusForbidden {
				refused++
			}
		}
		require.Equal(t, 1, refused, "create %d, resize %d", replies[0].status, replies[1].status)
	}
}

package server_test

import (
	"bytes"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/api/server"
)

// shortWord is a different four-letter word for each number, so that as many as
// possible fit in a request line. Keystone checks the value of a name parameter, so
// the first 200,000 must not contain that word.
func shortWord(i int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	word := make([]byte, 4)
	for at := range word {
		word[at] = letters[i%len(letters)]
		i /= len(letters)
	}
	return string(word)
}

func TestRequestsWithManyDistinctNamesStayFastWire(t *testing.T) {
	instance := startOptionalServices(t, func(config *server.Config) {
		config.Placement, config.BareMetal = true, true
	})
	admin := issueAdminToken(t, instance, "")
	headers := func(version string) map[string]string {
		return map[string]string{
			"X-Auth-Token": admin.ID, "Content-Type": "application/json",
			"OpenStack-API-Version": version, "X-OpenStack-Ironic-API-Version": "1.90",
		}
	}
	const (
		namespaces = "/image/v2/metadefs/namespaces"
		candidates = "/placement/allocation_candidates?resources=VCPU:1&"
	)
	status, data := timedRequest(t, instance, http.MethodPost, namespaces, `{"namespace":"tagged"}`, headers(""))
	require.Equal(t, http.StatusCreated, status, "%s", data)
	properties := repeated(120_000, ",", func(i int) string {
		return fmt.Sprintf(`"p%d":{"title":"t","type":"string"}`, i)
	})

	for name, given := range map[string]struct {
		method, path, body, version string
		status                      int
		answer                      string
	}{
		"Keystone query": {
			method: http.MethodGet, path: "/identity/v3/projects?" + repeated(200_000, "&", shortWord),
			status: http.StatusOK, answer: `{"projects":[{`,
		},
		"Cinder filters": {
			method:  http.MethodGet,
			path:    "/volume/v3/" + admin.Project.ID + "/clusters?" + repeated(200_000, "&", shortWord),
			version: "volume 3.7", status: http.StatusBadRequest, answer: "Invalid filter keys: aaaa, baaa, caaa",
		},
		"Ironic list": {
			method: http.MethodGet, path: "/baremetal/v1/nodes?shard=" + repeated(200_000, ",", shortWord),
			status: http.StatusOK, answer: `{"nodes":[]}`,
		},
		"Placement subtree": {
			method: http.MethodGet, path: candidates + "same_subtree=" + repeated(190_000, ",", shortWord),
			version: "placement 1.39", status: http.StatusBadRequest,
			answer: "Real suffixes should be specified in `same_subtree`: ['aaaa', 'baaa', 'caaa'",
		},
		"Placement repeated traits": {
			method:  http.MethodGet,
			path:    candidates + repeated(90_000, "&", func(int) string { return "required=A" }),
			version: "placement 1.39", status: http.StatusBadRequest, answer: "No such trait(s): A.",
		},
		"Glance namespace": {
			method: http.MethodPost, path: namespaces,
			body:   `{"namespace":"described","properties":{` + properties + `}}`,
			status: http.StatusCreated, answer: `"p119999":{"title":"t","type":"string"}`,
		},
		"Glance tags": {
			method: http.MethodPost, path: namespaces + "/tagged/tags",
			body: `{"tags":[` + repeated(100_000, ",", func(i int) string {
				return fmt.Sprintf(`{"name":"t%d"}`, i)
			}) + `]}`,
			status: http.StatusCreated, answer: `{"name":"t99999"}]}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			status, data := timedRequest(t, instance, given.method, given.path, given.body, headers(given.version))

			assert.Equal(t, given.status, status, "%.300s", data)
			assert.True(t, bytes.Contains(data, []byte(given.answer)), "%.600s", data)
		})
	}
}

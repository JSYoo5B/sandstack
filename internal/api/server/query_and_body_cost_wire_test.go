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
// the first 32,000 must not contain that word.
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
	created := 0
	name := func() string {
		created++
		return fmt.Sprintf("described%d", created)
	}
	words := func(count int) string { return repeated(count, ",", shortWord) }
	parameters := func(count int) string { return repeated(count, "&", shortWord) }

	for title, given := range map[string]struct {
		size    int
		version string
		prepare func(count int) (method, path, body string)
		status  int
		answer  func(count int) string
	}{
		"Keystone query": {
			size: 4000, status: http.StatusOK,
			prepare: func(count int) (string, string, string) {
				return http.MethodGet, "/identity/v3/projects?" + parameters(count), ""
			},
			answer: func(int) string { return `{"projects":[{` },
		},
		"Cinder filters": {
			size: 4000, version: "volume 3.7", status: http.StatusBadRequest,
			prepare: func(count int) (string, string, string) {
				return http.MethodGet, "/volume/v3/" + admin.Project.ID + "/clusters?" + parameters(count), ""
			},
			answer: func(int) string { return "Invalid filter keys: aaaa, baaa, caaa" },
		},
		"Ironic list": {
			size: 4000, status: http.StatusOK,
			prepare: func(count int) (string, string, string) {
				return http.MethodGet, "/baremetal/v1/nodes?shard=" + words(count), ""
			},
			answer: func(int) string { return `{"nodes":[]}` },
		},
		"Placement subtree": {
			size: 3000, version: "placement 1.39", status: http.StatusBadRequest,
			prepare: func(count int) (string, string, string) {
				return http.MethodGet, candidates + "same_subtree=" + words(count), ""
			},
			answer: func(int) string {
				return "Real suffixes should be specified in `same_subtree`: ['aaaa', 'baaa', 'caaa'"
			},
		},
		"Placement repeated traits": {
			size: 1000, version: "placement 1.39", status: http.StatusBadRequest,
			prepare: func(count int) (string, string, string) {
				return http.MethodGet, candidates + repeated(count, "&", func(int) string { return "required=A" }), ""
			},
			answer: func(int) string { return "No such trait(s): A." },
		},
		"Glance namespace": {
			size: 2000, status: http.StatusCreated,
			prepare: func(count int) (string, string, string) {
				return http.MethodPost, namespaces, fmt.Sprintf(`{"namespace":%q,"properties":{%s}}`, name(),
					repeated(count, ",", func(i int) string { return fmt.Sprintf(`"p%d":{"title":"t","type":"string"}`, i) }))
			},
			answer: func(count int) string { return fmt.Sprintf(`"p%d":{"title":"t","type":"string"}`, count-1) },
		},
		"Glance tags": {
			size: 2000, status: http.StatusCreated,
			prepare: func(count int) (string, string, string) {
				namespace := name()
				status, _, data := request(
					t, instance, http.MethodPost, namespaces, fmt.Sprintf(`{"namespace":%q}`, namespace), headers(""))
				require.Equal(t, http.StatusCreated, status, "%s", data)
				return http.MethodPost, namespaces + "/" + namespace + "/tags", `{"tags":[` +
					repeated(count, ",", func(i int) string { return fmt.Sprintf(`{"name":"t%d"}`, i) }) + `]}`
			},
			answer: func(count int) string { return fmt.Sprintf(`{"name":"t%d"}]}`, count-1) },
		},
	} {
		t.Run(title, func(t *testing.T) {
			assertCostFollowsSize(t, given.size, func(count int) func() {
				method, path, body := given.prepare(count)
				return func() {
					status, _, data := request(t, instance, method, path, body, headers(given.version))

					assert.Equal(t, given.status, status, "%.300s", data)
					assert.True(t, bytes.Contains(data, []byte(given.answer(count))), "%.600s", data)
				}
			})
		})
	}
}

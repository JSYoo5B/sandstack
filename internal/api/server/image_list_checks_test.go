package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageListFilterChecksWire(t *testing.T) {
	instance := startServer(t, "")
	provider := authenticate(t, instance)
	auth := map[string]string{"X-Auth-Token": provider.Token()}
	count := func(query string) int {
		t.Helper()
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query, "", auth)
		require.Equal(t, http.StatusOK, status, "%s: %s", query, body)
		var page struct {
			Images []json.RawMessage `json:"images"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		return len(page.Images)
	}
	all := count("")
	require.Positive(t, all)

	for query, want := range map[string]int{
		"limit=100000000000000000000": all, "limit=%201_000": all,
		"visibility=": 0, "visibility=all&visibility=all": 0, "visibility=bogus&visibility=public": 0,
		"limit=5&limit=5": 0, "deleted_at=2020-01-01T00:00:00Z": 0, "tags=zz": 0,
		"tags=ignored&tag=zz": 0, "name=%zz": 0, "protected=maybe&protected=false": all,
		"os_hidden=maybe&os_hidden=false": all,
	} {
		assert.Equal(t, want, count(query), query)
	}

	for query, want := range map[string]struct {
		status  int
		message string
	}{
		"changes-since=x&visibility=hidden": {http.StatusBadRequest, "Invalid visibility value: hidden"},
		"member_status=no&changes-since=x": {
			http.StatusBadRequest, `The "changes-since" filter is no longer available on v2.`,
		},
		"limit=x&member_status=": {http.StatusBadRequest, "Invalid status: "},
		"sort_key=x&limit=x":     {http.StatusBadRequest, "limit param must be an integer"},
		"protected=x&sort_dir=x": {http.StatusBadRequest, "Invalid sort direction: x"},
		"created_at=x&protected=x": {
			http.StatusBadRequest, "Invalid value 'x' for 'protected' filter. Valid values are 'true' or 'false'.",
		},
		"id=neq:x&created_at=x": {http.StatusBadRequest, "Unable to filter by unknown operator 'neq'."},
		"marker=missing&created_at=x": {
			http.StatusBadRequest, `Bad "created_at" query filter format. Use ISO 8601 DateTime notation.`,
		},
		"members=x": {
			http.StatusInternalServerError,
			"The server has either erred or is incapable of performing the requested operation.",
		},
		"owner_max=1": {
			http.StatusInternalServerError,
			"The server has either erred or is incapable of performing the requested operation.",
		},
	} {
		status, _, body := request(t, instance, http.MethodGet, imagesPath+"?"+query, "", auth)

		assert.Equal(t, want.status, status, "%s: %s", query, body)
		assert.Equal(t, want.message, glanceErrorMessage(t, body), query)
	}
}

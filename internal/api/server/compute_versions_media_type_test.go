package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/nova/blob/f965b100c43f86fb9a92da68223ce60fce532bcb/nova/api/openstack/urlmap.py
func TestComputeRootSelectsVersionByMediaTypeWire(t *testing.T) {
	instance := startServer(t, "")
	named := "application/json;version=2.1"

	for name, test := range map[string]struct {
		headers  map[string]string
		selected bool
	}{
		"content type":         {map[string]string{"Content-Type": named}, true},
		"accept":               {map[string]string{"Accept": named}, true},
		"preferred accept":     {map[string]string{"Accept": "application/xml;q=0.9, " + named}, true},
		"vendor accept":        {map[string]string{"Accept": "application/vnd.openstack.compute+json;version=2.1"}, true},
		"less preferred":       {map[string]string{"Accept": named + ";q=0.5, application/json"}, false},
		"unversioned":          {map[string]string{"Accept": "application/json"}, false},
		"unsupported version":  {map[string]string{"Accept": "application/json;version=9"}, false},
		"unsupported type":     {map[string]string{"Accept": "text/plain;version=2.1"}, false},
		"content type decides": {map[string]string{"Content-Type": "application/json;version=9", "Accept": named}, true},
	} {
		t.Run(name, func(t *testing.T) {
			status, _, body := request(t, instance, http.MethodGet, "/compute/", "", test.headers)

			require.Equal(t, http.StatusOK, status, "%s", body)
			var document map[string]any
			require.NoError(t, json.Unmarshal(body, &document))
			_, detailed := document["version"]
			assert.Equal(t, test.selected, detailed, "%s", body)
		})
	}
}

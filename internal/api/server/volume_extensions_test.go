package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/common/extensions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// https://github.com/openstack/cinder/blob/a04d1ae2/cinder/api/extensions.py#L80-L108
// https://github.com/openstack/cinder/blob/a04d1ae2/cinder/api/contrib/consistencygroups.py
func TestVolumeExtensionsWire(t *testing.T) {
	wire := newGroupWire(t)

	listStatus, _, listed := wire.call(http.MethodGet, "/extensions", "", "")
	showStatus, _, shown := wire.call(http.MethodGet, "/extensions/os-quota-sets", "", "")
	missingStatus, _, missing := wire.call(http.MethodGet, "/extensions/absent", "", "")

	require.Equal(t, http.StatusOK, listStatus)
	var body struct {
		Extensions []map[string]any `json:"extensions"`
	}
	require.NoError(t, json.Unmarshal(listed, &body))
	require.Len(t, body.Extensions, 32)
	assert.Equal(t, "os-admin-actions", body.Extensions[0]["alias"])
	assert.Equal(t, http.StatusOK, showStatus)
	assert.JSONEq(t, `{"extension":{"name":"Quotas","alias":"os-quota-sets",`+
		`"description":"Quota management support.","updated":"2011-08-08T00:00:00+00:00","links":[]}}`,
		string(shown))
	assert.Equal(t, http.StatusNotFound, missingStatus)
	assert.JSONEq(t, groupFault(t, http.StatusNotFound, "itemNotFound", "The resource could not be found."),
		string(missing))
}

// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/common/extensions/requests.go
func TestVolumeExtensionsGophercloud(t *testing.T) {
	provider := authenticate(t, startServer(t, ""))
	client, err := openstack.NewBlockStorageV3(provider, gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)

	pages, err := extensions.List(client).AllPages(t.Context())
	require.NoError(t, err)
	listed, err := extensions.ExtractExtensions(pages)
	require.NoError(t, err)
	shown, err := extensions.Get(t.Context(), client, "backups").Extract()

	require.NoError(t, err)
	assert.Len(t, listed, 32)
	assert.Equal(t, "Backups support.", shown.Description)
}

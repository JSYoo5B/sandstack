package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/aggregates"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const aggregatesPath = "/os-aggregates"

type aggregateWire struct {
	ID        int            `json:"id"`
	UUID      string         `json:"uuid"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt *string        `json:"updated_at"`
	Zone      *string        `json:"availability_zone"`
	Metadata  map[string]any `json:"metadata"`
	Name      string         `json:"name"`
}

func decodeAggregate(t *testing.T, data []byte) aggregateWire {
	t.Helper()
	var body struct {
		Aggregate aggregateWire `json:"aggregate"`
	}
	require.NoError(t, json.Unmarshal(data, &body), "%s", data)
	return body.Aggregate
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L51-L174
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/aggregates/requests.go#L11-L108
func TestGophercloudManagesAggregates(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.41")
	ctx := t.Context()

	created, err := aggregates.Create(ctx, client, aggregates.CreateOpts{Name: "rack", AvailabilityZone: "az1"}).Extract()
	require.NoError(t, err)
	updated, err := aggregates.Update(ctx, client, created.ID, aggregates.UpdateOpts{Name: "row"}).Extract()
	require.NoError(t, err)
	shown, err := aggregates.Get(ctx, client, created.ID).Extract()
	require.NoError(t, err)
	pages, err := aggregates.List(client).AllPages(ctx)
	require.NoError(t, err)
	listed, err := aggregates.ExtractAggregates(pages)
	require.NoError(t, err)

	assert.Equal(t, "az1", created.AvailabilityZone)
	assert.NotEmpty(t, created.UUID)
	assert.False(t, created.CreatedAt.IsZero())
	assert.Equal(t, "row", updated.Name)
	assert.False(t, updated.UpdatedAt.IsZero())
	assert.Empty(t, shown.Hosts)
	assert.Equal(t, map[string]string{"availability_zone": "az1"}, shown.Metadata)
	assert.Equal(t, []aggregates.Aggregate{*shown}, listed)

	require.NoError(t, aggregates.Delete(ctx, client, created.ID).ExtractErr())

	_, err = aggregates.Get(ctx, client, created.ID).Extract()
	assert.True(t, gophercloud.ResponseCodeIs(err, http.StatusNotFound), "%v", err)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L51-L174
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/schemas/aggregates.py#L19-L77
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6813-L6855
func TestNovaAggregateWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	call := func(version, method, path, body string) (int, []byte) {
		t.Helper()
		status, _, data := computeVersionCall(t, instance, admin, version, method, aggregatesPath+path, body)
		return status, data
	}

	status, data := call("2.40", http.MethodPost, "", `{"aggregate":{"name":"rack","availability_zone":null}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	created := decodeAggregate(t, data)
	assert.JSONEq(t, `{"aggregate":{"id":1,"name":"rack","availability_zone":null,"created_at":"`+
		created.CreatedAt+`","updated_at":null,"deleted_at":null,"deleted":false}}`, string(data))

	status, data = call("2.41", http.MethodGet, "/1?unknown=1", "")
	require.Equal(t, http.StatusOK, status, "%s", data)
	shown := decodeAggregate(t, data)
	assert.JSONEq(t, `{"aggregate":{"id":1,"uuid":"`+shown.UUID+`","name":"rack","availability_zone":null,`+
		`"hosts":[],"metadata":{},"created_at":"`+created.CreatedAt+`","updated_at":null,`+
		`"deleted_at":null,"deleted":false}}`, string(data))

	status, data = call("", http.MethodPut, "/1", `{"aggregate":{"availability_zone":"az1"}}`)
	require.Equal(t, http.StatusOK, status, "%s", data)
	zoned := decodeAggregate(t, data)
	assert.Equal(t, map[string]any{"availability_zone": "az1"}, zoned.Metadata)
	assert.NotNil(t, zoned.UpdatedAt)
	_, data = call("", http.MethodGet, "/1", "")
	assert.Nil(t, decodeAggregate(t, data).UpdatedAt)

	status, _ = call("", http.MethodPost, "", `{"aggregate":{"name":"other"}}`)
	require.Equal(t, http.StatusOK, status)
	for _, test := range []struct {
		method, path, body, kind, message string
		status                            int
	}{
		{http.MethodPost, "", `{"aggregate":{"name":"rack"}}`,
			"conflictingRequest", "Aggregate rack already exists.", http.StatusConflict},
		{http.MethodPut, "/2", `{"aggregate":{"name":" rack "}}`,
			"conflictingRequest", "Aggregate rack already exists.", http.StatusConflict},
		{http.MethodPut, "/1", `{"aggregate":{"name":"row","availability_zone":null}}`, "badRequest",
			"Cannot update aggregate 1. Reason: Aggregate row does not support empty named availability zone.",
			http.StatusBadRequest},
		{http.MethodPost, "", `{"aggregate":{"name":"a","availability_zone":"a:b"}}`, "badRequest",
			"Invalid input for field/attribute availability_zone. Value: a:b. " +
				"'a:b' is not valid under any of the given schemas", http.StatusBadRequest},
		{http.MethodPut, "/1", `{"aggregate":{}}`, "badRequest",
			"Invalid input for field/attribute aggregate. Value: {}. {} is not valid under any of the given schemas",
			http.StatusBadRequest},
		{http.MethodGet, "/x", "", "badRequest",
			"Invalid input received: id must be an integer", http.StatusBadRequest},
		{http.MethodDelete, "/9", "", "itemNotFound", "Aggregate 9 could not be found.", http.StatusNotFound},
		{http.MethodPut, "/9", `{"aggregate":{"name":"a"}}`,
			"itemNotFound", "Aggregate 9 could not be found.", http.StatusNotFound},
	} {
		status, data := call("", test.method, test.path, test.body)

		assert.Equal(t, test.status, status, "%s %s %s", test.method, test.path, data)
		var fault map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(data, &fault), "%s", data)
		assert.Equal(t, test.message, fault[test.kind].Message, "%s", data)
	}

	_, data = call("", http.MethodGet, "/1", "")
	assert.Equal(t, "row", decodeAggregate(t, data).Name)

	status, data = call("", http.MethodDelete, "/1", "")
	assert.Equal(t, http.StatusOK, status)
	assert.Empty(t, data)

	resetStatus, _, resetBody := request(t, instance, http.MethodPost, "/_sandstack/reset", "", adminHeaders)
	require.Less(t, resetStatus, http.StatusMultipleChoices, "%s", resetBody)
	admin = issueAdminToken(t, instance, "").ID
	status, data = call("", http.MethodGet, "", "")
	assert.Equal(t, http.StatusOK, status)
	assert.JSONEq(t, `{"aggregates":[]}`, string(data))
}

func TestNovaAggregatesRequireAdmin(t *testing.T) {
	instance := startServer(t, "")
	token := authenticate(t, instance).Token()

	status, _, data := computeVersionCall(t, instance, token, "", http.MethodGet, aggregatesPath, "")

	assert.Equal(t, http.StatusForbidden, status, "%s", data)
	assert.Contains(t, string(data), "Policy doesn't allow os_compute_api:os-aggregates:index to be performed.")
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/openstack/compute/aggregates.py#L175-L268
// https://github.com/gophercloud/gophercloud/blob/v2.15.0/openstack/compute/v2/aggregates/requests.go#L110-L181
func TestGophercloudManagesAggregateHostsAndMetadata(t *testing.T) {
	instance := startServer(t, "")
	client := adminComputeClient(t, instance, "2.41")
	ctx := t.Context()
	require.NoError(t, servers.Delete(ctx, client, fixtureServerID).ExtractErr())
	created, err := aggregates.Create(ctx, client, aggregates.CreateOpts{Name: "rack"}).Extract()
	require.NoError(t, err)

	added, err := aggregates.AddHost(ctx, client, created.ID, aggregates.AddHostOpts{Host: "sandstack"}).Extract()
	require.NoError(t, err)
	tagged, err := aggregates.SetMetadata(ctx, client, created.ID, aggregates.SetMetadataOpts{
		Metadata: map[string]any{"ssd": "true", "availability_zone": "az1"},
	}).Extract()
	require.NoError(t, err)
	untagged, err := aggregates.SetMetadata(ctx, client, created.ID, aggregates.SetMetadataOpts{
		Metadata: map[string]any{"ssd": nil},
	}).Extract()
	require.NoError(t, err)
	removed, err := aggregates.RemoveHost(ctx, client, created.ID, aggregates.RemoveHostOpts{Host: "sandstack"}).Extract()
	require.NoError(t, err)

	assert.Equal(t, []string{"sandstack"}, added.Hosts)
	assert.Equal(t, map[string]string{"ssd": "true", "availability_zone": "az1"}, tagged.Metadata)
	assert.Equal(t, "az1", tagged.AvailabilityZone)
	assert.Equal(t, map[string]string{"availability_zone": "az1"}, untagged.Metadata)
	assert.Empty(t, removed.Hosts)
}

// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/compute/api.py#L6873-L7146
// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/availability_zones.py#L44-L158
func TestNovaAggregateHostWire(t *testing.T) {
	instance := startServer(t, "")
	admin := issueAdminToken(t, instance, "").ID
	call := func(method, path, body string) (int, []byte) {
		t.Helper()
		status, _, data := computeVersionCall(t, instance, admin, "", method, path, body)
		return status, data
	}
	fails := func(method, path, body string, status int, message string) {
		t.Helper()
		got, data := call(method, path, body)
		assert.Equal(t, status, got, "%s %s %s", method, path, data)
		var fault map[string]struct {
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(data, &fault), "%s", data)
		for _, detail := range fault {
			assert.Equal(t, message, detail.Message)
		}
	}
	succeeds := func(method, path, body string) string {
		t.Helper()
		status, data := call(method, path, body)
		require.Equal(t, http.StatusOK, status, "%s %s %s", method, path, data)
		return string(data)
	}
	action := aggregatesPath + "/1/action"
	addHost := `{"add_host":{"host":"sandstack"}}`
	removeHost := `{"remove_host":{"host":"sandstack"}}`
	moved := "Changing the AZ of an existing instance is not supported by this action. " +
		"Move the instances away from this host then try again. If you need to move the instances " +
		"between AZs then you can use shelve_offload and unshelve to achieve this.."

	succeeds(http.MethodPost, aggregatesPath, `{"aggregate":{"name":"rack","availability_zone":"az1"}}`)
	succeeds(http.MethodPost, aggregatesPath, `{"aggregate":{"name":"row","availability_zone":"az2"}}`)

	fails(http.MethodPost, action, addHost, http.StatusConflict,
		"Cannot add host to aggregate 1. Reason: The host cannot be added to the aggregate as the "+
			"availability zone of the host would change from 'None' to 'az1' but the host already has "+
			"1 instance(s). "+moved)
	deleted, _ := call(http.MethodDelete, "/servers/"+fixtureServerID, "")
	require.Equal(t, http.StatusNoContent, deleted)
	succeeds(http.MethodPost, action, addHost)

	fails(http.MethodPost, action, addHost, http.StatusConflict, "Aggregate 1 already has host sandstack.")
	fails(http.MethodPost, aggregatesPath+"/2/action", addHost, http.StatusConflict,
		"Cannot add host to aggregate 2. Reason: One or more hosts already in availability zone(s) ['az1'].")
	fails(http.MethodPost, action, `{"add_host":{"host":"other"}}`, http.StatusNotFound,
		"Compute host other could not be found.")
	fails(http.MethodPost, aggregatesPath+"/2/action", removeHost, http.StatusNotFound,
		"Cannot remove host sandstack in aggregate 2")
	fails(http.MethodDelete, aggregatesPath+"/1", "", http.StatusBadRequest,
		"Cannot remove host from aggregate 1. Reason: Host aggregate is not empty.")
	fails(http.MethodPost, action, `{"set_metadata":{"metadata":{"availability_zone":null}}}`, http.StatusBadRequest,
		"Cannot update metadata of aggregate 1. Reason: Aggregate rack does not support empty named "+
			"availability zone.")
	fails(http.MethodPost, action, `{"set_metadata":{"metadata":{"a":1}}}`, http.StatusBadRequest,
		"Invalid input for field/attribute a. Value: 1. 1 is not of type 'string', 'null'")
	fails(http.MethodPost, action, `{"reboot":null}`, http.StatusBadRequest, "There is no such action: reboot")
	assert.Contains(t, succeeds(http.MethodGet, "/os-availability-zone", ""), `"zoneName":"az1"`)
	assert.Contains(t, succeeds(http.MethodGet, "/os-services?binary=nova-compute", ""), `"zone":"az1"`)

	succeeds(http.MethodPost, action, removeHost)

	assert.Contains(t, succeeds(http.MethodGet, "/os-availability-zone", ""), `"zoneName":"nova"`)
}

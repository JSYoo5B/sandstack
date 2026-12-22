package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/aggregates"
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

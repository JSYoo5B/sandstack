package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createPortRevisionFixture(t *testing.T, instance *httptest.Server) (*gophercloud.ServiceClient, *ports.Port) {
	t.Helper()
	client, err := openstack.NewNetworkV2(authenticate(t, instance), gophercloud.EndpointOpts{Region: "RegionOne"})
	require.NoError(t, err)
	parent, err := networks.Create(t.Context(), client, networks.CreateOpts{Name: "revision parent"}).Extract()
	require.NoError(t, err)
	disabled := false
	subnet, err := subnets.Create(t.Context(), client, subnets.CreateOpts{
		NetworkID: parent.ID, CIDR: "198.18.100.0/29", IPVersion: gophercloud.IPv4, EnableDHCP: &disabled,
	}).Extract()
	require.NoError(t, err)
	port, err := ports.Create(t.Context(), client, ports.CreateOpts{
		NetworkID: parent.ID, Name: "before revision update", Description: "preserved%2F+ metadata",
		FixedIPs: []ports.IP{{SubnetID: subnet.ID, IPAddress: "198.18.100.2"}},
	}).Extract()
	require.NoError(t, err)
	return client, port
}

func assertPortRevisionConstraint(t *testing.T, err error, expected, current int) {
	t.Helper()
	require.Error(t, err)
	var response gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &response)
	require.Equal(t, http.StatusPreconditionFailed, response.Actual)
	requireJSON(t, response.ResponseHeader)
	assert.JSONEq(t, fmt.Sprintf(`{"NeutronError":{"type":"RevisionNumberConstraintFailed",`+
		`"message":%q,"detail":""}}`, fmt.Sprintf("Constrained to %d, but current revision is %d", expected, current)),
		string(response.Body))
}

// https://github.com/openstack/neutron/blob/be6fd1aa6e4e1761a2f7d001ee54b2c904e3343c/neutron/tests/unit/services/revisions/test_revision_plugin.py#L108-L123
func TestGophercloudPortRevisionRejectsStaleAndFutureWrites(t *testing.T) {
	instance := startServer(t, "")
	client, created := createPortRevisionFixture(t, instance)
	firstRead, err := ports.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	secondRead, err := ports.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	require.Equal(t, firstRead, secondRead)
	initialRevision := firstRead.RevisionNumber
	winnerName := "first writer won"
	winner, err := ports.Update(t.Context(), client, created.ID, ports.UpdateOpts{
		Name: &winnerName, RevisionNumber: &initialRevision,
	}).Extract()
	require.NoError(t, err)
	expectedWinner := *firstRead
	expectedWinner.Name = winnerName
	expectedWinner.RevisionNumber++
	expectedWinner.UpdatedAt = winner.UpdatedAt
	assert.False(t, winner.UpdatedAt.Before(firstRead.UpdatedAt))
	require.Equal(t, &expectedWinner, winner)
	futureRevision := winner.RevisionNumber + 1000
	for _, revision := range []int{secondRead.RevisionNumber, futureRevision} {
		rejectedDescription := "must not overwrite the winning port"
		_, err := ports.Update(t.Context(), client, created.ID, ports.UpdateOpts{
			Description: &rejectedDescription, RevisionNumber: &revision,
		}).Extract()
		assertPortRevisionConstraint(t, err, revision, winner.RevisionNumber)
		preserved, err := ports.Get(t.Context(), client, created.ID).Extract()
		require.NoError(t, err)
		assert.Equal(t, winner, preserved)
	}
	refreshed, err := ports.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	nextDescription := "fresh revision retry"
	refreshedRevision := refreshed.RevisionNumber
	retried, err := ports.Update(t.Context(), client, created.ID, ports.UpdateOpts{
		Description: &nextDescription, RevisionNumber: &refreshedRevision,
	}).Extract()
	require.NoError(t, err)
	expectedRetry := *winner
	expectedRetry.Description = nextDescription
	expectedRetry.RevisionNumber++
	expectedRetry.UpdatedAt = retried.UpdatedAt
	assert.False(t, retried.UpdatedAt.Before(winner.UpdatedAt))
	assert.Equal(t, &expectedRetry, retried)
	persisted, err := ports.Get(t.Context(), client, created.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, retried, persisted)
}

func TestGophercloudPortRevisionPreservesOneShotFailureUntilMatchingUpdate(t *testing.T) {
	instance := startServer(t, "")
	client, original := createPortRevisionFixture(t, instance)
	staleRevision := original.RevisionNumber
	initialName := "before guarded fault"
	winner, err := ports.Update(t.Context(), client, original.ID, ports.UpdateOpts{
		Name: &initialName, RevisionNumber: &staleRevision,
	}).Extract()
	require.NoError(t, err)
	require.Equal(t, staleRevision+1, winner.RevisionNumber)
	status, _, body := request(t, instance, http.MethodPut, portUpdateUnavailableControlPath(original.ID), "",
		map[string]string{"X-SandStack-Admin-Token": adminToken})
	require.Equal(t, http.StatusNoContent, status, "%s", body)
	nextName := "after guarded retry"
	_, err = ports.Update(t.Context(), client, original.ID, ports.UpdateOpts{
		Name: &nextName, RevisionNumber: &staleRevision,
	}).Extract()
	assertPortRevisionConstraint(t, err, staleRevision, winner.RevisionNumber)
	preserved, err := ports.Get(t.Context(), client, original.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, winner, preserved)
	currentRevision := winner.RevisionNumber
	update := ports.UpdateOpts{Name: &nextName, RevisionNumber: &currentRevision}
	_, err = ports.Update(t.Context(), client, original.ID, update).Extract()
	require.Error(t, err)
	var unavailable gophercloud.ErrUnexpectedResponseCode
	require.ErrorAs(t, err, &unavailable)
	assertNetworkListUnavailable(t, unavailable.Actual, unavailable.ResponseHeader, unavailable.Body)
	afterFailure, err := ports.Get(t.Context(), client, original.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, winner, afterFailure)
	// Retry with the same constraint: neither the stale request nor the failure revised the port.
	retried, err := ports.Update(t.Context(), client, original.ID, update).Extract()
	require.NoError(t, err)
	expected := *winner
	expected.Name = nextName
	expected.RevisionNumber++
	expected.UpdatedAt = retried.UpdatedAt
	assert.False(t, retried.UpdatedAt.Before(winner.UpdatedAt))
	assert.Equal(t, &expected, retried)
	persisted, err := ports.Get(t.Context(), client, original.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, retried, persisted)
}

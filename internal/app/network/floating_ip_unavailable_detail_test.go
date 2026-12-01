package network_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

// Normal floating IP show returns the stored status without a status gate.
// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/db/l3_db.py#L1782-L1784
func TestConcurrentFloatingIPDetailReadsConsumeOneFailure(t *testing.T) {
	fixture := newFloatingIPFixture(t, "203.0.113.0/29")
	service, project := fixture.service, fixture.seed.ProjectID
	baseline, err := service.CreateFloatingIP(project, app.FloatingIPCreate{NetworkID: fixture.external.ID})
	require.NoError(t, err)
	require.NoError(t, service.SetFloatingIPUnavailableDetail(baseline.ID, true))
	require.NoError(t, service.SetFloatingIPUnavailableDetail(baseline.ID, true))

	const attempts = 16
	type result struct {
		floatingIP domain.FloatingIP
		err        error
	}
	start := make(chan struct{})
	results := make(chan result, attempts)
	for range attempts {
		go func() {
			<-start
			floatingIP, err := service.GetFloatingIPDetail(project, baseline.ID)
			results <- result{floatingIP: floatingIP, err: err}
		}()
	}
	close(start)
	failures := 0
	for range attempts {
		response := <-results
		if errors.Is(response.err, app.ErrFloatingIPDetailUnavailable) {
			failures++
			assert.Empty(t, response.floatingIP)
			continue
		}
		assert.NoError(t, response.err)
		assert.Equal(t, baseline, response.floatingIP)
	}
	assert.Equal(t, 1, failures)
}

func TestFloatingIPDetailFailureDoesNotAffectAssociationTagsOrPortAddresses(t *testing.T) {
	fixture := newFloatingIPFixture(t, "203.0.113.0/29")
	service, project := fixture.service, fixture.seed.ProjectID
	floatingIP, err := service.CreateFloatingIP(project, app.FloatingIPCreate{NetworkID: fixture.external.ID})
	require.NoError(t, err)
	require.NoError(t, service.SetFloatingIPUnavailableDetail(floatingIP.ID, true))
	_, foreignErr := service.GetFloatingIPDetail("foreign", floatingIP.ID)
	assert.ErrorIs(t, foreignErr, app.ErrFloatingIPNotFound)
	_, missingErr := service.GetFloatingIPDetail(project, "missing")
	assert.ErrorIs(t, missingErr, app.ErrFloatingIPNotFound)
	_, err = service.GetFloatingIP(project, floatingIP.ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.FloatingIP{floatingIP}, service.ListFloatingIPs(project, app.FloatingIPListFilter{}))
	description := "associated while detail is unavailable"
	_, err = service.UpdateFloatingIP(project, floatingIP.ID,
		app.FloatingIPUpdate{PortID: &fixture.port.ID, Description: &description})
	require.NoError(t, err)
	require.NoError(t, service.ReplaceResourceTags(project, app.TagFloatingIP, floatingIP.ID, []string{"ready"}))
	tags, err := service.ResourceTags(project, app.TagFloatingIP, floatingIP.ID)
	require.NoError(t, err)
	assert.Equal(t, []string{"ready"}, tags)
	described, err := service.DescribePort(project, fixture.port.ID)
	require.NoError(t, err)
	assert.Equal(t, floatingIP.FloatingAddress, described.FloatingAddresses[0])
	current, err := service.GetFloatingIP(project, floatingIP.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.FloatingIPStatusActive, current.Status)
	assert.Equal(t, description, current.Description)
	assert.Equal(t, []domain.FloatingIP{current}, service.ListFloatingIPs(project,
		app.FloatingIPListFilter{Statuses: []string{domain.FloatingIPStatusActive}}))

	_, failure := service.GetFloatingIPDetail(project, floatingIP.ID)
	assert.ErrorIs(t, failure, app.ErrFloatingIPDetailUnavailable)
	recovered, err := service.GetFloatingIPDetail(project, floatingIP.ID)
	require.NoError(t, err)
	assert.Equal(t, current, recovered)
	recovered.Tags[0] = "caller mutation"
	again, err := service.GetFloatingIPDetail(project, floatingIP.ID)
	require.NoError(t, err)
	assert.Equal(t, current, again)
}

func TestFloatingIPDetailFailureCancellationDeletionIDReuseAndReset(t *testing.T) {
	seed, external, subnet, _ := newExternalNetworkFixture("203.0.113.0/29")
	id := 0
	service := app.NewWithExternalNetwork(seed, external, subnet, func() string {
		id++
		return fixtureID(4 + (id-1)%2)
	})
	created, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	require.NoError(t, service.SetFloatingIPUnavailableDetail(created.ID, true))
	require.NoError(t, service.SetFloatingIPUnavailableDetail(created.ID, false))
	require.NoError(t, service.SetFloatingIPUnavailableDetail(created.ID, false))
	cancelled, err := service.GetFloatingIPDetail(seed.ProjectID, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, cancelled)
	require.NoError(t, service.SetFloatingIPUnavailableDetail(created.ID, true))
	_, err = service.GetFloatingIPDetail(seed.ProjectID, created.ID)
	assert.ErrorIs(t, err, app.ErrFloatingIPDetailUnavailable)
	require.NoError(t, service.SetFloatingIPUnavailableDetail(created.ID, true))
	require.NoError(t, service.DeleteFloatingIP(seed.ProjectID, created.ID))
	assert.ErrorIs(t, service.SetFloatingIPUnavailableDetail(created.ID, false), app.ErrFloatingIPNotFound)
	assert.ErrorIs(t, service.SetFloatingIPUnavailableDetail("missing", true), app.ErrFloatingIPNotFound)
	replacement, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	require.Equal(t, created.ID, replacement.ID)
	got, err := service.GetFloatingIPDetail(seed.ProjectID, replacement.ID)
	require.NoError(t, err)
	assert.Equal(t, replacement, got)
	require.NoError(t, service.SetFloatingIPUnavailableDetail(replacement.ID, true))
	service.Reset()
	_, err = service.GetFloatingIPDetail(seed.ProjectID, replacement.ID)
	assert.ErrorIs(t, err, app.ErrFloatingIPNotFound)
	afterReset, err := service.CreateFloatingIP(seed.ProjectID, app.FloatingIPCreate{NetworkID: external.ID})
	require.NoError(t, err)
	require.Equal(t, replacement.ID, afterReset.ID)
	got, err = service.GetFloatingIPDetail(seed.ProjectID, afterReset.ID)
	require.NoError(t, err)
	assert.Equal(t, afterReset, got)
}

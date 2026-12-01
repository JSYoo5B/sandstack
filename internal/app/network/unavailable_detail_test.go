package network_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
	domain "github.com/JSYoo5B/sandstack/internal/domain/network"
)

func TestNetworkDetailOutageConsumesOnlyVisibleDetailReads(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	projectID := seed.ProjectID
	baseline, err := service.GetDetail(projectID, seed.ID)
	require.NoError(t, err)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))

	_, foreignErr := service.GetDetail("foreign-project", seed.ID)
	_, missingErr := service.GetDetail(projectID, fixtureID(99))
	read, getErr := service.Get(projectID, seed.ID)
	listed := service.List(projectID, app.ListFilter{})
	_, unrelatedErr := service.GetDetail(projectID, external.ID)
	_, outageErr := service.GetDetail(projectID, seed.ID)
	recovered, recoveryErr := service.GetDetail(projectID, seed.ID)

	assert.ErrorIs(t, foreignErr, app.ErrNetworkNotFound)
	assert.ErrorIs(t, missingErr, app.ErrNetworkNotFound)
	assert.NoError(t, getErr)
	assert.Equal(t, baseline, read)
	assert.Contains(t, listed, baseline)
	assert.NoError(t, unrelatedErr)
	assert.ErrorIs(t, outageErr, app.ErrDetailUnavailable)
	require.NoError(t, recoveryErr)
	assert.Equal(t, baseline, recovered)
}

func TestNetworkDetailOutageDoesNotBlockApplicationChanges(t *testing.T) {
	seed, _, _, service := newExternalNetworkFixture("203.0.113.0/24")
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	name := "renamed while outage is pending"

	updated, err := service.Update(seed.ProjectID, seed.ID, app.NetworkUpdate{Name: &name})
	require.NoError(t, err)
	require.NoError(t, service.SetDown(seed.ID, true))
	_, outageErr := service.GetDetail(seed.ProjectID, seed.ID)
	recovered, recoveryErr := service.GetDetail(seed.ProjectID, seed.ID)

	assert.Equal(t, name, updated.Name)
	assert.ErrorIs(t, outageErr, app.ErrDetailUnavailable)
	require.NoError(t, recoveryErr)
	assert.Equal(t, name, recovered.Name)
	assert.True(t, recovered.Down)
}

func TestNetworkDetailOutageCanBeRearmedCanceledAndReset(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	projectID := seed.ProjectID
	assert.ErrorIs(t, service.SetUnavailableDetail(fixtureID(99), true), app.ErrNetworkNotFound)
	assert.ErrorIs(t, service.SetUnavailableDetail(fixtureID(99), false), app.ErrNetworkNotFound)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	_, firstErr := service.GetDetail(projectID, seed.ID)
	require.ErrorIs(t, firstErr, app.ErrDetailUnavailable)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	_, secondErr := service.GetDetail(projectID, seed.ID)
	require.ErrorIs(t, secondErr, app.ErrDetailUnavailable)
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, false))
	require.NoError(t, service.SetUnavailableDetail(seed.ID, false))
	_, canceledErr := service.GetDetail(projectID, seed.ID)
	assert.NoError(t, canceledErr)

	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	require.NoError(t, service.SetUnavailableDetail(external.ID, true))
	service.Reset()
	_, resetSeedErr := service.GetDetail(projectID, seed.ID)
	_, resetExternalErr := service.GetDetail(projectID, external.ID)
	assert.NoError(t, resetSeedErr)
	assert.NoError(t, resetExternalErr)
}

func TestNetworkDetailOutageIsClearedBeforeDeletedIDIsReused(t *testing.T) {
	seed := domain.Network{ID: fixtureID(1), ProjectID: "owner"}
	service := app.New(seed, func() string { return fixtureID(2) })
	created, err := service.Create(seed.ProjectID, "old resource", false)
	require.NoError(t, err)
	require.NoError(t, service.SetUnavailableDetail(created.ID, true))

	require.NoError(t, service.Delete(seed.ProjectID, created.ID))
	assert.ErrorIs(t, service.SetUnavailableDetail(created.ID, false), app.ErrNetworkNotFound)
	replacement, err := service.Create(seed.ProjectID, "new resource", false)
	require.NoError(t, err)
	require.Equal(t, created.ID, replacement.ID)
	read, detailErr := service.GetDetail(seed.ProjectID, replacement.ID)

	require.NoError(t, detailErr)
	assert.Equal(t, replacement, read)
}

func TestExternalNetworkDetailOutageCanBeConsumedByVisibleProjects(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	require.NoError(t, service.SetUnavailableDetail(external.ID, true))

	_, outageErr := service.GetDetail("another-project", external.ID)
	recovered, recoveryErr := service.GetDetail(seed.ProjectID, external.ID)

	assert.ErrorIs(t, outageErr, app.ErrDetailUnavailable)
	require.NoError(t, recoveryErr)
	assert.Equal(t, external.ID, recovered.ID)
	assert.True(t, recovered.External)
}

func TestConcurrentNetworkDetailReadsConsumeOneOutage(t *testing.T) {
	seed, _, _, service := newExternalNetworkFixture("203.0.113.0/24")
	require.NoError(t, service.SetUnavailableDetail(seed.ID, true))
	const readers = 16
	results := make(chan error, readers)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range readers {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			_, err := service.GetDetail(seed.ProjectID, seed.ID)
			results <- err
		}()
	}

	close(start)
	workers.Wait()
	close(results)
	failures := 0
	for err := range results {
		if errors.Is(err, app.ErrDetailUnavailable) {
			failures++
			continue
		}
		require.NoError(t, err)
	}

	assert.Equal(t, 1, failures)
}

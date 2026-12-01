package network_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	app "github.com/JSYoo5B/sandstack/internal/app/network"
)

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/services/tag/tag_plugin.py#L76-L90
func TestAddResourceTagsPreservesExistingTagsAndOwnsInput(t *testing.T) {
	seed, _, _, service := newExternalNetworkFixture("203.0.113.0/24")
	projectID := seed.ProjectID
	require.NoError(t, service.ReplaceResourceTags(projectID, app.TagNetwork, seed.ID, []string{"red"}))
	requested := []string{"green", "blue", "red"}

	require.NoError(t, service.AddResourceTags(projectID, app.TagNetwork, seed.ID, requested))
	requested[0] = "changed"
	require.NoError(t, service.AddResourceTags(projectID, app.TagNetwork, seed.ID, []string{"blue", "green"}))
	require.NoError(t, service.AddResourceTags(projectID, app.TagNetwork, seed.ID, nil))
	stored, err := service.ResourceTags(projectID, app.TagNetwork, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, []string{"blue", "green", "red"}, stored)
	assert.Equal(t, []string{"changed", "blue", "red"}, requested)
}

// https://github.com/openstack/neutron/blob/ba6e6096ce38b124d8afbfb347dd35e4e31ffd3f/neutron/extensions/tagging.py#L228-L245
func TestAddResourceTagsLimitsEachRequestAndAllowsDeletingFromLargeUnion(t *testing.T) {
	seed, _, _, service := newExternalNetworkFixture("203.0.113.0/24")
	projectID := seed.ProjectID
	first := make([]string, app.MaxResourceTags)
	second := make([]string, app.MaxResourceTags)
	for i := range first {
		first[i] = fmt.Sprintf("first-%02d", i)
		second[i] = fmt.Sprintf("second-%02d", i)
	}
	require.NoError(t, service.AddResourceTags(projectID, app.TagNetwork, seed.ID, first))

	oversized := append(append([]string{}, second...), "extra")
	oversizedErr := service.AddResourceTags(projectID, app.TagNetwork, seed.ID, oversized)
	unchanged, err := service.ResourceTags(projectID, app.TagNetwork, seed.ID)
	require.NoError(t, err)
	assert.ErrorIs(t, oversizedErr, app.ErrTagLimitExceeded)
	assert.Equal(t, first, unchanged)

	require.NoError(t, service.AddResourceTags(projectID, app.TagNetwork, seed.ID, second))
	stored, err := service.ResourceTags(projectID, app.TagNetwork, seed.ID)
	require.NoError(t, err)
	assert.Equal(t, append(append([]string{}, first...), second...), stored)

	// Single-tag additions still check the total count, while deletion does not.
	assert.ErrorIs(t, service.AddResourceTag(projectID, app.TagNetwork, seed.ID, first[0]), app.ErrTagLimitExceeded)
	require.NoError(t, service.RemoveResourceTag(projectID, app.TagNetwork, seed.ID, first[0]))
	afterRemoval, err := service.ResourceTags(projectID, app.TagNetwork, seed.ID)
	require.NoError(t, err)
	assert.Len(t, afterRemoval, app.MaxResourceTags*2-1)
	assert.NotContains(t, afterRemoval, first[0])

	require.NoError(t, service.ClearResourceTags(projectID, app.TagNetwork, seed.ID))
	cleared, err := service.ResourceTags(projectID, app.TagNetwork, seed.ID)
	require.NoError(t, err)
	assert.Nil(t, cleared)
}

func TestAddResourceTagsChecksOwnershipBeforeRequestLimit(t *testing.T) {
	seed, external, _, service := newExternalNetworkFixture("203.0.113.0/24")
	oversized := make([]string, app.MaxResourceTags+1)
	for i := range oversized {
		oversized[i] = fmt.Sprintf("tag-%02d", i)
	}

	foreignErr := service.AddResourceTags(seed.ProjectID, app.TagNetwork, external.ID, oversized)
	missingErr := service.AddResourceTags(seed.ProjectID, app.TagNetwork, fixtureID(99), oversized)
	ownedErr := service.AddResourceTags(seed.ProjectID, app.TagNetwork, seed.ID, oversized)

	assert.ErrorIs(t, foreignErr, app.ErrTagResourceForbidden)
	assert.ErrorIs(t, missingErr, app.ErrTagResourceNotFound)
	assert.ErrorIs(t, ownedErr, app.ErrTagLimitExceeded)
	stored, err := service.ResourceTags(seed.ProjectID, app.TagNetwork, seed.ID)
	require.NoError(t, err)
	assert.Empty(t, stored)
}

func TestAddResourceTagsKeepsConcurrentBatches(t *testing.T) {
	seed, _, _, service := newExternalNetworkFixture("203.0.113.0/24")
	var workers sync.WaitGroup
	failures := make(chan error, 2)
	for _, tags := range [][]string{{"red", "green"}, {"blue", "green"}} {
		workers.Add(1)
		go func(tags []string) {
			defer workers.Done()
			failures <- service.AddResourceTags(seed.ProjectID, app.TagNetwork, seed.ID, tags)
		}(tags)
	}
	workers.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}

	stored, err := service.ResourceTags(seed.ProjectID, app.TagNetwork, seed.ID)

	require.NoError(t, err)
	assert.Equal(t, []string{"blue", "green", "red"}, stored)
}

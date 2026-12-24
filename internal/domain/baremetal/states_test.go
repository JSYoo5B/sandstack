package baremetal_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/domain/baremetal"
)

func TestVerbsAreAcceptedOnlyInTheirStates(t *testing.T) {
	accepted := map[string][]string{
		"manage": {
			baremetal.StateEnroll, baremetal.StateAvailable, baremetal.StateCleanFailed, baremetal.StateInspectFailed,
			baremetal.StateAdoptFailed,
		},
		"inspect": {baremetal.StateManageable},
		"provide": {baremetal.StateManageable},
		"active":  {baremetal.StateAvailable, baremetal.StateDeployFailed},
		"rescue":  {baremetal.StateActive, baremetal.StateRescueFailed},
	}
	refused := map[string][]string{
		"manage":  {baremetal.StateActive, baremetal.StateDeploying},
		"inspect": {baremetal.StateEnroll, baremetal.StateAvailable},
		"provide": {baremetal.StateEnroll, baremetal.StateActive},
		"active":  {baremetal.StateEnroll, baremetal.StateManageable},
		"rescue":  {baremetal.StateAvailable},
	}

	for verb, states := range accepted {
		event, known := baremetal.EventForVerb(verb)
		require.True(t, known, verb)
		for _, state := range states {
			node := baremetal.Node{ProvisionState: state}
			assert.True(t, node.Accepts(event), "%s from %s", verb, state)
		}
		for _, state := range refused[verb] {
			node := baremetal.Node{ProvisionState: state}
			assert.False(t, node.Accepts(event), "%s from %s", verb, state)
		}
	}
}

func TestTransitionSetsTheTargetOfItsWork(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	node := baremetal.Node{ProvisionState: baremetal.StateManageable}

	started := node.Fire("provide", "", now)
	middle, target := node.ProvisionState, node.TargetProvisionState
	finished := node.Fire("done", "", now)

	require.True(t, started)
	require.True(t, finished)
	assert.Equal(t, baremetal.StateCleaning, middle)
	assert.Equal(t, baremetal.StateAvailable, target)
	assert.Equal(t, baremetal.StateAvailable, node.ProvisionState)
	assert.Empty(t, node.TargetProvisionState)
}

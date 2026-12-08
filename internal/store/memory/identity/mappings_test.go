package identity_test

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMappingStoreDetachesNestedRulesAcrossCreateUpdateAndList(t *testing.T) {
	resources := store.NewResources()
	original := domain.Mapping{ID: "mapping", SchemaVersion: "2.0", Rules: []any{
		map[string]any{"local": []any{map[string]any{"user": map[string]any{"name": "original"}}}},
	}}
	require.True(t, resources.CreateMapping(original))
	original.Rules[0].(map[string]any)["local"] = nil
	current, found := resources.GetMapping(original.ID)
	require.True(t, found)
	require.NotNil(t, current.Rules[0].(map[string]any)["local"])
	current.SchemaVersion = "1.0"
	current.Rules = []any{map[string]any{"replacement": []any{"original"}}}
	require.True(t, resources.UpdateMapping(current))
	current.Rules[0].(map[string]any)["replacement"].([]any)[0] = "caller"
	listed := resources.ListMappings()
	require.Len(t, listed, 1)
	assert.Equal(t, "1.0", listed[0].SchemaVersion)
	assert.Equal(t, "original", listed[0].Rules[0].(map[string]any)["replacement"].([]any)[0])
	listed[0].Rules[0] = nil
	again, found := resources.GetMapping(original.ID)
	require.True(t, found)
	require.NotNil(t, again.Rules[0])
	require.True(t, resources.DeleteMapping(original.ID))
	assert.False(t, resources.DeleteMapping(original.ID))
	assert.False(t, resources.UpdateMapping(original))
	require.True(t, resources.CreateMapping(original))
	resources.Clear()
	assert.Empty(t, resources.ListMappings())
}

func TestConcurrentMappingCreateHasOnePathIDWinner(t *testing.T) {
	resources := store.NewResources()
	const attempts = 16
	start := make(chan struct{})
	results := make(chan bool, attempts)
	for range attempts {
		go func() {
			<-start
			results <- resources.CreateMapping(domain.Mapping{ID: "same-path", SchemaVersion: "1.0", Rules: []any{}})
		}()
	}
	close(start)
	wins := 0
	for range attempts {
		if <-results {
			wins++
		}
	}
	assert.Equal(t, 1, wins)
	assert.Len(t, resources.ListMappings(), 1)
}

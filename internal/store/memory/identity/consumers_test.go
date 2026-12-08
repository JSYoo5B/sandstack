package identity_test

import (
	"testing"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	store "github.com/JSYoo5B/sandstack/internal/store/memory/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsumerStoreDetachesValuesAndKeepsSecretImmutableOnUpdate(t *testing.T) {
	resources := store.NewResources()
	description := "original"
	supplied := domain.Consumer{
		ID: "consumer", Secret: "stored-secret", Description: &description,
		Extra: domain.Attributes{"nested": map[string]any{"values": []any{"original"}}},
	}
	require.True(t, resources.CreateConsumer(supplied))
	require.False(t, resources.CreateConsumer(supplied))
	description = "caller description"
	supplied.Extra["nested"].(map[string]any)["values"].([]any)[0] = "caller extra"
	read, found := resources.GetConsumer(supplied.ID)
	require.True(t, found)
	assert.Equal(t, "original", *read.Description)
	assert.Equal(t, "original", read.Extra["nested"].(map[string]any)["values"].([]any)[0])
	read.Secret = "must not replace"
	read.Description = nil
	read.Extra["nested"] = nil
	require.True(t, resources.UpdateConsumer(read))
	read.Extra["new"] = "caller mutation"
	listed := resources.ListConsumers()
	require.Len(t, listed, 1)
	assert.Equal(t, "stored-secret", listed[0].Secret)
	assert.Nil(t, listed[0].Description)
	assert.Nil(t, listed[0].Extra["nested"])
	assert.NotContains(t, listed[0].Extra, "new")
	require.True(t, resources.DeleteConsumer(supplied.ID))
	assert.False(t, resources.DeleteConsumer(supplied.ID))
	require.True(t, resources.CreateConsumer(supplied))
	resources.Clear()
	assert.Empty(t, resources.ListConsumers())
}

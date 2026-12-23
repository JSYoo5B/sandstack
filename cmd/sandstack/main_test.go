package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigReadsVolumeOperationCompletion(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "0": false, "true": true, "1": true} {
		t.Run("value "+value, func(t *testing.T) {
			config, err := loadConfig(func(name string) string {
				if name == "SANDSTACK_COMPLETE_VOLUME_OPERATIONS" {
					return value
				}
				return ""
			})

			require.NoError(t, err)
			assert.Equal(t, want, config.CompleteVolumeOperations)
		})
	}
}

func TestRunRefusesUnreadableVolumeOperationCompletion(t *testing.T) {
	t.Setenv("SANDSTACK_COMPLETE_VOLUME_OPERATIONS", "yes")

	err := run(t.Context())

	assert.ErrorContains(t, err, "SANDSTACK_COMPLETE_VOLUME_OPERATIONS must be a boolean")
}

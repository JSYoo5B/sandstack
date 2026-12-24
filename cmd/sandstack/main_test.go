package main

import (
	"testing"
	"time"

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

func TestLoadConfigReadsReclaimInstanceInterval(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 0, "0": 0, "600": 10 * time.Minute} {
		t.Run("value "+value, func(t *testing.T) {
			config, err := loadConfig(func(name string) string {
				if name == "SANDSTACK_RECLAIM_INSTANCE_INTERVAL" {
					return value
				}
				return ""
			})

			require.NoError(t, err)
			assert.Equal(t, want, config.ReclaimInstanceInterval)
		})
	}
}

func TestRunRefusesUnreadableReclaimInstanceInterval(t *testing.T) {
	for _, value := range []string{"-1", "1.5", "10m"} {
		t.Setenv("SANDSTACK_RECLAIM_INSTANCE_INTERVAL", value)

		err := run(t.Context())

		assert.ErrorContains(t, err, "SANDSTACK_RECLAIM_INSTANCE_INTERVAL must be a whole number of seconds")
	}
}

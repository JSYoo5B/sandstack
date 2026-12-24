package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigReadsKeyManager(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Run("value "+value, func(t *testing.T) {
			config, err := loadConfig(func(name string) string {
				if name == "SANDSTACK_KEY_MANAGER" {
					return value
				}
				return ""
			})

			require.NoError(t, err)
			assert.Equal(t, want, config.KeyManager)
		})
	}
}

func TestLoadConfigRefusesUnreadableKeyManager(t *testing.T) {
	_, err := loadConfig(func(name string) string {
		if name == "SANDSTACK_KEY_MANAGER" {
			return "sometimes"
		}
		return ""
	})

	assert.ErrorContains(t, err, "SANDSTACK_KEY_MANAGER must be a boolean")
}

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigReadsPlacement(t *testing.T) {
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Run("value "+value, func(t *testing.T) {
			config, err := loadConfig(func(name string) string {
				if name == "SANDSTACK_PLACEMENT" {
					return value
				}
				return ""
			})

			require.NoError(t, err)
			assert.Equal(t, want, config.Placement)
		})
	}
}

func TestLoadConfigRefusesUnreadablePlacement(t *testing.T) {
	_, err := loadConfig(func(name string) string {
		if name == "SANDSTACK_PLACEMENT" {
			return "sometimes"
		}
		return ""
	})

	assert.ErrorContains(t, err, "SANDSTACK_PLACEMENT must be a boolean")
}

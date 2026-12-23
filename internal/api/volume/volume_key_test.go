package volume

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVolumeKeyFields(t *testing.T) {
	const keyID = "6a7c1f0e-2a1b-4b9a-9a1d-3c2b1a0f9e8d"
	latest := Version{Major: 3, Minor: 64}

	shown := describeVolumeKey(latest, keyID)

	assert.Equal(t, &volumeKeyFields{EncryptionKeyID: keyID}, shown)
	assert.Nil(t, describeVolumeKey(Version{Major: 3, Minor: 63}, keyID))
	assert.Nil(t, describeVolumeKey(latest, fixedEncryptionKeyID))
	assert.Nil(t, describeVolumeKey(latest, ""))
}

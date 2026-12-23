package compute

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDecodeBase64(t *testing.T) {
	for _, text := range []string{"aGk=", "aG k=\n", "aGk==", "aG!k=", "aGk=trailing", "aG=k="} {
		decoded, ok := decodeBase64(text)

		assert.True(t, ok, text)
		assert.Equal(t, "hi", string(decoded), text)
	}
	for _, text := range []string{"a", "aGk", "aG=", "abcde"} {
		_, ok := decodeBase64(text)

		assert.False(t, ok, text)
	}
}

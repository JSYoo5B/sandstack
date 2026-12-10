package pythontext_test

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"hash"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

//go:embed testdata/unicode16_lower_vectors.json
var lowerSourceVectors []byte

func TestLowerMatchesCPythonContextVectors(t *testing.T) {
	var vectors []struct {
		Input string `json:"input"`
		Lower string `json:"lower"`
	}
	require.NoError(t, json.Unmarshal(lowerSourceVectors, &vectors))

	for _, vector := range vectors {
		assert.Equal(t, vector.Lower, pythontext.Lower(vector.Input), "%q", vector.Input)
	}
}

// The independent CPython oracle includes every Unicode scalar, both alone and
// adjacent to Sigma. Length-prefixed UTF-8 preserves each result's boundary.
func TestLowerMatchesCompleteUnicode16Oracle(t *testing.T) {
	single := sha256.New()
	context := sha256.New()
	writeLower := func(digest hash.Hash, input string) {
		lower := pythontext.Lower(input)
		_, _ = digest.Write([]byte{byte(len(lower))})
		_, _ = digest.Write([]byte(lower))
	}

	for character := rune(0); character <= 0x10FFFF; character++ {
		if character >= 0xD800 && character <= 0xDFFF {
			continue
		}
		text := string(character)
		writeLower(single, text)
		writeLower(context, text+"Σ")
		writeLower(context, "AΣ"+text)
	}

	assert.Equal(t, "f7db4b337e220f678c0744a7848207a6d3bb638cfa07d1981614a4754601fc5d",
		hex.EncodeToString(single.Sum(nil)))
	assert.Equal(t, "37ba20a952cb5f57d99041d6ac5c5472530c596e314dc12c460dc3d6a0ebf605",
		hex.EncodeToString(context.Sum(nil)))
}

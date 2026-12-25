package dns

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The search of a long part has to find the same position as trying one
// position after the other, whatever the length is.
func TestAfterLongPartAgreesWithTryingEveryPosition(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	pick := func(alphabet []rune, length int) []rune {
		picked := make([]rune, length)
		for i := range picked {
			picked[i] = alphabet[random.IntN(len(alphabet))]
		}
		return picked
	}
	tryAll := func(text, part string) (string, bool) {
		runes := []rune(text)
		for start := range runes {
			if rest, matched := cutPrefix(string(runes[start:]), part); matched {
				return rest, true
			}
		}
		return "", false
	}
	found := 0

	for range 4000 {
		// Two characters are frequent in the text and the others are rare.
		text := pick([]rune("aaaaaaaaaaaaaaaabbbbbbbbbbbbbbbbc가_"), 1+random.IntN(400))
		part := pick([]rune("ab_"), 1+random.IntN(12))
		if random.IntN(2) == 0 {
			start := random.IntN(len(text))
			part = append([]rune(nil), text[start:start+1+random.IntN(len(text)-start)]...)
			for range random.IntN(4) {
				part[random.IntN(len(part))] = '_'
			}
			if random.IntN(3) == 0 {
				part[random.IntN(len(part))] = 'c'
			}
		}

		wantRest, want := tryAll(string(text), string(part))
		rest, matched := afterLongPart(text, part)

		require.Equal(t, want, matched, "%q in %q", string(part), string(text))
		require.Equal(t, wantRest, rest, "%q in %q", string(part), string(text))
		if matched {
			found++
		}
	}

	require.Greater(t, found, 1000)
	require.Less(t, found, 3900)
	_, matched := afterLongPart([]rune(strings.Repeat("a", 64)), []rune(strings.Repeat("a", 65)))
	require.False(t, matched)
}

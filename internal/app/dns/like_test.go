package dns

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLikeMatchesWildcardsWithoutCase(t *testing.T) {
	for _, test := range []struct {
		text, pattern string
		want          bool
	}{
		{"www.example.com.", "%", true},
		{"", "%", true},
		{"", "%_", false},
		{"www.example.com.", "WWW%", true},
		{"www.example.com.", "%.com.", true},
		{"www.example.com.", "%example%", true},
		{"www.example.com.", "%w.%e.%", true},
		{"www.example.com.", "%example", false},
		{"www.example.com.", "www%www.example.com.", false},
		{"aab", "%ab", true},
		{"abab", "a%ab", true},
		{"ab", "a%ab", false},
		{"abc", "a_c%", true},
		{"abc", "%_c", true},
		{"abc", "%____", false},
		{"xabcabd", "%ab_%d", true},
		{"xabcabd", "%b_a%c", false},
		{"가나다", "%_다", true},
		{"가나다", "가_%", true},
		{"가나다", "%____", false},
		{"straſse \u212a", "%STRASSE k%", true},
		{"a\nb", "a%b", true},
		{"a.b", "a+b%", false},
	} {
		assert.Equal(t, test.want, like(test.text, test.pattern), "%q like %q", test.text, test.pattern)
	}
}

func TestLikeFindsALongPartWithPlaceholders(t *testing.T) {
	text := strings.Repeat("a", 400)

	assert.True(t, like(text, "%"+strings.Repeat("a", 300)+"%"))
	assert.True(t, like(text, "%"+strings.Repeat("_", 255)+"%"))
	assert.True(t, like(text, "%"+strings.Repeat("_", 400)+"%"))
	assert.False(t, like(text, "%"+strings.Repeat("_", 401)+"%"))
	assert.True(t, like(text, strings.Repeat("_", 300)+"%"))
	assert.True(t, like(text, "%"+strings.Repeat("_", 300)))
}

func TestLikeSearchesALongPartAsAShortOne(t *testing.T) {
	// The part has rare and frequent characters, and starts across a word.
	const start = 131
	part := "x" + strings.Repeat("ab_", 99) + "가y"
	text := strings.Repeat("ab", 200)
	text = text[:start] + strings.ReplaceAll(part, "_", "c") + "%z" + text

	assert.True(t, like(text, "%"+part+"%z%"))
	assert.True(t, like("xab"+text, "%"+part+"%"))
	assert.False(t, like(text, "%"+strings.Replace(part, "y", "z", 1)+"%"))
	assert.False(t, like(text, "%"+strings.Replace(part, "b_a", "a_a", 1)+"%"))
	assert.False(t, like(text, "%"+part+"%"+part+"%"))
}

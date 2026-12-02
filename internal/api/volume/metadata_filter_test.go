package volume

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Expected strings follow Python's ordinary string-literal escape rules.
// https://docs.python.org/3/reference/lexical_analysis.html#string-and-bytes-literals
// Values were also checked with Python ast.literal_eval, not a Cinder deployment.
func TestVolumeMetadataFilterDecodesStringDictionaries(t *testing.T) {
	for _, test := range []struct {
		name string
		raw  string
		want map[string]string
	}{
		{"SDK dictionary", `{'role':'boot', 'env':'test'}`, map[string]string{"role": "boot", "env": "test"}},
		{"JSON string dictionary", `{"team/owner":"storage"}`, map[string]string{"team/owner": "storage"}},
		{"empty strings", `{'':''}`, map[string]string{"": ""}},
		{"Unicode text", `{'키':'值🙂'}`, map[string]string{"키": "值🙂"}},
		{"duplicate key last", `{'role':'first','role':'last',}`, map[string]string{"role": "last"}},
		{"whitespace", " \t{\n'k'\f: 'v',\r\n}\t", map[string]string{"k": "v"}},
		{"quoted delimiters", `{'k': 'a,b:c{}'}`, map[string]string{"k": "a,b:c{}"}},
		{"quote and slash escapes", `{'k':'it\'s "a" \\ b'}`, map[string]string{"k": "it's \"a\" \\ b"}},
		{"control escapes", `{'k':'\a\b\f\n\r\t\v'}`, map[string]string{"k": "\a\b\f\n\r\t\v"}},
		{"octal boundaries", `{'k':'\1\12\1234\777'}`, map[string]string{"k": "\x01\nS4ǿ"}},
		{"hex and Unicode", `{'k':'\x41\u03b1\U0001f642\x00'}`, map[string]string{"k": "Aα🙂\x00"}},
		{"unknown escapes retained", `{'k':'\q\8'}`, map[string]string{"k": `\q\8`}},
		{"line continuations", "{'k':'a\\\nb\\\r\nc\\\rd'}", map[string]string{"k": "abcd"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			actual := parseVolumeMetadataFilter(test.raw)

			require.NotEmpty(t, actual)
			assert.Equal(t, test.want, actual)
		})
	}
	assert.Nil(t, parseVolumeMetadataFilter(" { } "))
}

func TestVolumeMetadataFilterDoesNotInventValidationErrors(t *testing.T) {
	for _, raw := range []string{
		"", "None", "null", "[]", "3", "'literal'", "{", "{'k'}", "{'k':}",
		"{'k':'it's malformed'}", "{'k':'v'} trailing", "{'k':'v',,}",
		"{'k':'raw\nnewline'}", "{'k':'raw\rcarriage'}", "{'k':'raw\x00NUL'}", "\v{'k':'v'}",
		"\n {'k':'v'}", "\t\r {'k':'v'}", "\f {'k':'v'}", "{'k':'v'}\n   ",
		"\n{'k':'v'}", "{'k':'v'}\n",
		`{'k':'\x0'}`, `{'k':'\u123'}`, `{'k':'\U00110000'}`, `{'k':'\uD800'}`,
		`{'k':'\xgg'}`, `{'k':'unfinished\'}`, `{'k':3}`, `{'k':{'nested':'v'}}`,
		`{b'k':'v'}`, `{'k':r'v'}`, `{'k':'''triple'''}`, `{'k':'adjacent' 'text'}`,
		`{'k':'\N{LATIN CAPITAL LETTER A}'}`, string([]byte{'{', '\'', 0xff, '\'', ':', '\'', 'v', '\'', '}'}),
	} {
		t.Run(raw, func(t *testing.T) {
			actual := parseVolumeMetadataFilter(raw)

			require.NotNil(t, actual)
			assert.Empty(t, actual)
		})
	}
}

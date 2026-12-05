package identity

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPformatMatchesPythonPrettyPrinter(t *testing.T) {
	words := strings.Repeat("word ", 30)

	for name, test := range map[string]struct {
		value any
		want  string
	}{
		"short dict": {value: pyDict{{"a", int64(1)}}, want: "{'a': 1}"},
		"wrapped dict": {value: projectTagLegacySchema, want: "{'type': 'string',\n 'minLength': 1,\n" +
			" 'maxLength': 255,\n 'pattern': '^[^,/]*$'}"},
		"nested dict": {value: projectTagListLegacySchema, want: "{'type': 'array',\n" +
			" 'items': {'type': 'string',\n           'minLength': 1,\n           'maxLength': 255,\n" +
			"           'pattern': '^[^,/]*$'},\n 'required': [],\n 'maxItems': 80,\n 'uniqueItems': True}"},
		"split string": {value: words, want: "('word word word word word word word word word word word word word '\n" +
			" 'word word word word word word word word word word word word word '\n 'word word word word ')"},
		"split string in list": {value: []any{words}, want: "['word word word word word word word word word word " +
			"word word word '\n 'word word word word word word word word word word word word word '\n" +
			" 'word word word word ']"},
		"empty map": {value: map[string]any{}, want: "{}"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, test.want, pformat(test.value))
		})
	}
}

func TestLegacyValidateReportsTheFirstFailingKeyword(t *testing.T) {
	long := strings.Repeat("x", 256)

	err := legacyValidate(projectTagLegacySchema, long)

	require.Error(t, err)
	assert.Equal(t, "'"+long+"' is too long\n\nFailed validating 'maxLength' in schema:\n"+
		"    {'type': 'string',\n     'minLength': 1,\n     'maxLength': 255,\n     'pattern': '^[^,/]*$'}\n\n"+
		"On instance:\n    '"+long+"'", err.Error())
	assert.NoError(t, legacyValidate(projectTagListLegacySchema, []any{"a", "b"}))
}

package pythontext

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReprMatchesCPythonStrRepr(t *testing.T) {
	for value, expected := range map[string]string{
		"":               `''`,
		"group":          `'group'`,
		"it's":           `"it's"`,
		`say "hi"`:       `'say "hi"'`,
		`it's "both"`:    `'it\'s "both"'`,
		`back\slash`:     `'back\\slash'`,
		"tab\tline\n":    `'tab\tline\n'`,
		"\x00\x7f\u0085": `'\x00\x7f\x85'`,
		"é雪😀":            `'é雪😀'`,
		"\u200b":         `'\u200b'`,
		"\U000e0001":     `'\U000e0001'`,
	} {
		t.Run(value, func(t *testing.T) {
			actual := Repr(value)

			assert.Equal(t, expected, actual)
		})
	}
}

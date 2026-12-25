package pythontext_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

func TestInvalidIntLiteralCutsTheReprTo200Characters(t *testing.T) {
	const prefix = "invalid literal for int() with base 10: "

	short := pythontext.InvalidIntLiteral("abc")
	long := pythontext.InvalidIntLiteral(strings.Repeat("é", 256))

	assert.Equal(t, prefix+"'abc'", short)
	assert.Equal(t, prefix+"'"+strings.Repeat("é", 199), long)
}

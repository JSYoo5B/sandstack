package jsonobject

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadKeepsLastRepeatedKey(t *testing.T) {
	fields, ok := Read([]byte(`{"name":"first","name":"last"}`))

	require.True(t, ok)
	assert.JSONEq(t, `"last"`, string(fields["name"]))
}

func TestReadRefusesAnythingButOneObject(t *testing.T) {
	for _, data := range []string{"", "[]", "null", "{", `{"a":1} {}`, `{"a":}`} {
		_, ok := Read([]byte(data))

		assert.False(t, ok, data)
	}
}

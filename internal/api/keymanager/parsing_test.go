package keymanager

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaReportsBarbicanMessages(t *testing.T) {
	const prefix = "Provided object does not match schema 'Test': "
	tests := map[string]struct {
		rules schema
		body  string
		want  string
	}{
		"type": {secretSchema, `{"name":5}`, `5 is not of type 'string', 'null'. Invalid property: 'name'`},
		"range": {
			secretSchema, `{"bit_length":0}`, `0 is less than the minimum of 1. Invalid property: 'bit_length'`,
		},
		"required before nested": {
			containerSchema, `{"name":5}`, `'type' is a required property. Invalid property: 'None'`,
		},
		"choice": {
			containerSchema, `{"type":"dsa"}`,
			`'dsa' is not one of ['generic', 'rsa', 'certificate']. Invalid property: 'type'`,
		},
		"nested item": {
			containerSchema, `{"type":"generic","secret_refs":[{"name":"a"}]}`,
			`'secret_ref' is a required property. Invalid property: 'secret_refs'`,
		},
		"unknown member": {
			aclSchema, `{"write":{}}`,
			`Additional properties are not allowed ('write' was unexpected). Invalid property: 'None'`,
		},
		"empty text": {
			containerConsumerSchema, `{"name":"","URL":"u"}`, `'' should be non-empty. Invalid property: 'name'`,
		},
		"last sibling": {
			secretSchema, `{"mode":1,"secret_type":"z"}`,
			`'z' is not one of ['symmetric', 'passphrase', 'private', 'public', 'certificate', 'opaque']. ` +
				`Invalid property: 'secret_type'`,
		},
		"draft 3 required": {
			metadatumSchema, `{}`, `'value' is a required property. Invalid property: 'value'`,
		},
		"draft 3 order": {orderSchema, `{}`, `'type' is a required property. Invalid property: 'type'`},
		"unknown before draft 3 required": {
			metadatumSchema, `{"zz":1}`,
			`Additional properties are not allowed ('zz' was unexpected). Invalid property: 'None'`,
		},
		"length before choice": {
			secretSchema, `{"payload_content_encoding":"` + strings.Repeat("a", 256) + `"}`,
			`'` + strings.Repeat("a", 256) + `' is too long. Invalid property: 'payload_content_encoding'`,
		},
		"short type before choice": {
			secretSchema, `{"secret_type":"` + strings.Repeat("a", 81) + `"}`,
			`'` + strings.Repeat("a", 81) + `' is too long. Invalid property: 'secret_type'`,
		},
		"concealed payload": {
			secretSchema, `{"payload":["hidden"]}`,
			`The value is not of type 'string'. Invalid property: 'payload'`,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			decoder := json.NewDecoder(strings.NewReader(test.body))
			decoder.UseNumber()
			var body any
			require.NoError(t, decoder.Decode(&body))

			var refused *fault
			require.ErrorAs(t, test.rules.check("Test", body), &refused)
			assert.Equal(t, prefix+test.want, refused.description)
		})
	}
}

func TestDecodeBase64FollowsPython(t *testing.T) {
	for value, want := range map[string]string{"bWFkZQ==": "made", "bWFk\nZQ==": "made", "bW-FkZQ==extra": "made", "!!": ""} {
		decoded, ok := decodeBase64(value)
		require.True(t, ok, value)
		assert.Equal(t, want, string(decoded), value)
	}
	for _, value := range []string{"bWFkZQ", "bWFkZQ=", "b", "é"} {
		_, ok := decodeBase64(value)
		assert.False(t, ok, value)
	}
}

func TestDateFilterBounds(t *testing.T) {
	for _, valid := range []string{"2026-01-02", "gt:2026-01-02T03:04:05,lte:2026-02-01", "gte:2026-01-02"} {
		_, ok := parseDateFilter(valid)
		assert.True(t, ok, valid)
	}
	for _, invalid := range []string{"soon", "gt:", "gt:2026-01-02,gte:2026-01-03", "2026-01-02,lte:2026-01-03"} {
		_, ok := parseDateFilter(invalid)
		assert.False(t, ok, invalid)
	}
}

func TestLikePattern(t *testing.T) {
	name := "Example-Key"
	for pattern, want := range map[string]bool{
		"example-key": true, "example%": true, "%key": true, "e_ample%y": true, "%": true,
		"example": false, "_": false, "%lock": false,
	} {
		assert.Equal(t, want, matchesLike([]rune(pattern), &name), pattern)
	}
	assert.False(t, matchesLike([]rune("%"), nil))
}

func TestPageBounds(t *testing.T) {
	for query, want := range map[string][2]int{
		"": {0, 10}, "offset=3&limit=5": {3, 5}, "offset=-1&limit=0": {0, 1}, "offset=x&limit=y": {0, 10},
		"limit=1000": {0, 100}, "limit=99999999999999999999": {0, 100},
	} {
		values, err := url.ParseQuery(query)
		require.NoError(t, err)

		offset, limit := pageBounds(values)

		assert.Equal(t, want, [2]int{offset, limit}, query)
	}
}

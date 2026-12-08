package ec2sign

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// source_vectors.json was produced by executing the pinned Ec2Signer and
// Keystone _check_signature/auth_str_equal functions, independently of Go.
func TestPinnedSourceVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/source_vectors.json")
	require.NoError(t, err)
	var fixture struct {
		Secret string `json:"secret"`
		Cases  []struct {
			Name            string                         `json:"name"`
			Credentials     json.RawMessage                `json:"credentials"`
			Generated       string                         `json:"generated_signature"`
			GenerationError *struct{ Type, Detail string } `json:"generation_error"`
			Verify          struct {
				Valid      bool   `json:"valid"`
				Status     int    `json:"status"`
				Diagnostic string `json:"diagnostic"`
			} `json:"verify"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(data, &fixture))
	require.Len(t, fixture.Cases, 20)
	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			credentials := decodeObject(t, test.Credentials)
			before, err := json.Marshal(credentials)
			require.NoError(t, err)

			valid, err := Verify(fixture.Secret, credentials)

			assert.Equal(t, test.Verify.Valid, valid)
			switch test.Verify.Status {
			case 400:
				var typed *TypeError
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, test.Verify.Diagnostic, typed.Message)
			case 500:
				var typed *UnexpectedError
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, test.Verify.Diagnostic, typed.Message)
			default:
				require.NoError(t, err, "native Unauthorized becomes false without an exception category")
			}
			after, marshalErr := json.Marshal(credentials)
			require.NoError(t, marshalErr)
			assert.JSONEq(t, string(before), string(after), "V2 normalization and port retries must not mutate caller data")
			if test.Generated != "" && test.Name != "v2_retry_without_port" {
				signature, err := generate(fixture.Secret, credentials)
				require.NoError(t, err)
				assert.Equal(t, test.Generated, signature)
			}
		})
	}
}

func TestVersionTwoBindsLiteralMethodHostPathAndParameters(t *testing.T) {
	credentials := Object{
		{"params", Object{{"SignatureVersion", "2"}, {"Timestamp", "2030-01-02T03:04:05Z"}, {"value", "two words+/%雪"}}},
		{"verb", "GET"}, {"host", "example.com"}, {"path", "/resource%2Fpart"},
	}
	signature, err := generate("secret", credentials)
	require.NoError(t, err)
	credentials = append(credentials, Field{"signature", signature})

	valid, err := Verify("secret", credentials)
	require.NoError(t, err)
	assert.True(t, valid)
	for _, mutation := range []Field{
		{"verb", "get"}, {"host", "EXAMPLE.COM"}, {"path", "/resource/part"},
		{"params", Object{{"SignatureVersion", "2"}, {"Timestamp", "2030-01-02T03:04:05Z"}, {"value", "changed"}}},
	} {
		changed := append(normalized(credentials), mutation)
		valid, err := Verify("secret", changed)
		require.NoError(t, err)
		assert.False(t, valid, "a canonical request change must invalidate its signature")
	}
	valid, err = Verify("wrong secret", credentials)
	require.NoError(t, err)
	assert.False(t, valid)
}

func TestCanonicalQueryQuotesNamesValuesAndPythonContainers(t *testing.T) {
	parameters := Object{
		{"z", "two words+/%~"}, {"é", "雪"}, {"a", []any{"x", json.Number("1"), true, nil}},
		{"dict", Object{{"b", false}, {"a", "x'y"}}},
	}

	query := canonicalQuery(parameters)

	assert.Equal(t, "a=%5B%27x%27%2C%201%2C%20True%2C%20None%5D&"+
		"dict=%7B%27b%27%3A%20False%2C%20%27a%27%3A%20%22x%27y%22%7D&"+
		"z=two%20words%2B%2F%25~&%C3%A9=%E9%9B%AA", query)
}

func TestSignatureTextIsComparedWithoutDecoding(t *testing.T) {
	credentials := Object{{"params", Object{{"SignatureVersion", "0"}, {"Action", "List"}, {"Timestamp", "2030"}}}, {"host", "example.com"}}
	signature, err := generate("secret", credentials)
	require.NoError(t, err)
	for _, value := range []any{strings.TrimRight(signature, "="), "malformed!base64", strings.ToUpper(signature)} {
		valid, err := Verify("secret", append(normalized(credentials), Field{"signature", value}))
		require.NoError(t, err)
		assert.False(t, valid)
	}
	characters := make([]any, 0, len(signature))
	for _, character := range signature {
		characters = append(characters, string(character))
	}
	valid, err := Verify("secret", append(normalized(credentials), Field{"signature", characters}))
	require.NoError(t, err)
	assert.True(t, valid, "native auth_str_equal also accepts a list of single-character strings")
}

func TestHostRetryUsesPythonHostnameWithoutParsingPort(t *testing.T) {
	// Expected signatures come from the pinned Python signer with its retry
	// hostname, not from generate in this package.
	for _, test := range []struct{ host, signature string }{
		{"Example.COM:not-a-port", "WUxrBFtZgNxuTBYRZiZk9SsxTerj054jydz5IR70t7c="},
		{"user:pass@EXAMPLE.com:bad", "WUxrBFtZgNxuTBYRZiZk9SsxTerj054jydz5IR70t7c="},
		{"example.com:bad%zz/path", "WUxrBFtZgNxuTBYRZiZk9SsxTerj054jydz5IR70t7c="},
		{"[2001:db8::1]:bad", "5BC1HoMs04t5tIGv4HE33/PJEKepzB+IvHPeAoRaFQ0="},
		{"[2001:db8::1%ZONE]:80", "Gj+iMSTp1f5GEVSZWsbzFVe7Bvw4aZBsvGXSXtbUaAE="},
		{":80", "6JNbUfK/Orj/XydXugZtvjcqxGV6xZG1TGPvXeIptBs="},
	} {
		t.Run(test.host, func(t *testing.T) {
			credentials := Object{
				{"params", Object{{"SignatureVersion", "2"}, {"Action", "List"}}},
				{"verb", "GET"}, {"host", test.host}, {"path", "/"}, {"signature", test.signature},
			}

			valid, err := Verify("secret", credentials)

			require.NoError(t, err)
			assert.True(t, valid)
		})
	}
}

func TestVersionZeroNonStringAdditionErrors(t *testing.T) {
	for _, test := range []struct {
		name, message string
		action, stamp any
	}{
		{"integers", "'int' object has no attribute 'encode'", json.Number("1"), true},
		{"float", "'float' object has no attribute 'encode'", json.Number("1.0"), true},
		{"lists", "'list' object has no attribute 'encode'", []any{}, []any{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			credentials := Object{{"params", Object{
				{"SignatureVersion", "0"}, {"Action", test.action}, {"Timestamp", test.stamp},
			}}}

			valid, err := Verify("secret", credentials)

			assert.False(t, valid)
			var unexpected *UnexpectedError
			require.ErrorAs(t, err, &unexpected)
			assert.Equal(t, test.message, unexpected.Message)
		})
	}
}

func decodeObject(t *testing.T, data []byte) Object {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	value, err := readJSONValue(decoder)
	require.NoError(t, err)
	require.IsType(t, Object{}, value)
	return value.(Object)
}

func readJSONValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := Object{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := readJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			object = append(object, Field{key.(string), value})
		}
		_, err = decoder.Token()
		return normalized(object), err
	case json.Delim('['):
		var values []any
		for decoder.More() {
			value, err := readJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		_, err = decoder.Token()
		return values, err
	case json.Delim('}'), json.Delim(']'):
		return nil, io.ErrUnexpectedEOF
	default:
		return token, nil
	}
}

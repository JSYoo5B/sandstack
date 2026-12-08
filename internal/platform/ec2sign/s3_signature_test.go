package ec2sign

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestS3PinnedSourceVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/s3_source_vectors.json")
	require.NoError(t, err)
	var fixture struct {
		Secret        string `json:"secret"`
		PythonVersion string `json:"python_version"`
		Cases         []struct {
			Name        string          `json:"name"`
			Credentials json.RawMessage `json:"credentials"`
			Verify      struct {
				Valid      bool   `json:"valid"`
				Category   string `json:"category"`
				Diagnostic string `json:"diagnostic"`
			} `json:"verify"`
		} `json:"cases"`
		Base64Cases []struct {
			Value      json.RawMessage `json:"value"`
			DecodedHex string          `json:"decoded_hex"`
			Exception  string          `json:"exception"`
			Diagnostic string          `json:"diagnostic"`
		} `json:"base64_cases"`
		SecretCases []struct {
			Secret    json.RawMessage `json:"secret"`
			Token     string          `json:"token"`
			Signature string          `json:"signature"`
		} `json:"secret_cases"`
	}
	require.NoError(t, json.Unmarshal(data, &fixture))
	require.Equal(t, "3.14.10", fixture.PythonVersion)
	require.Len(t, fixture.Cases, 20)
	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			credentials := decodeObject(t, test.Credentials)

			valid, err := VerifyS3(fixture.Secret, credentials)

			assert.Equal(t, test.Verify.Valid, valid)
			switch test.Verify.Category {
			case "TypeError":
				var typed *TypeError
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, test.Verify.Diagnostic, typed.Message)
			case "Unexpected":
				var typed *UnexpectedError
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, test.Verify.Diagnostic, typed.Message)
			default:
				require.NoError(t, err, "native Unauthorized returns false,nil")
			}
		})
	}
	for _, test := range fixture.Base64Cases {
		t.Run("base64_"+string(test.Value), func(t *testing.T) {
			value := decodeS3FixtureValue(t, test.Value)

			decoded, err := DecodeS3Token(value)

			if test.Exception != "" {
				var unexpected *UnexpectedError
				require.ErrorAs(t, err, &unexpected)
				assert.Equal(t, test.Diagnostic, unexpected.Message)
			} else {
				require.NoError(t, err)
				assert.Equal(t, test.DecodedHex, hex.EncodeToString(decoded))
			}
		})
	}
	for _, test := range fixture.SecretCases {
		t.Run("v1_secret_"+string(test.Secret), func(t *testing.T) {
			secret := decodeS3FixtureValue(t, test.Secret)
			credentials := Object{{"token", test.Token}, {"signature", test.Signature}}

			valid, err := VerifyS3(secret, credentials)

			require.NoError(t, err)
			assert.True(t, valid, "V1 explicitly stringifies arbitrary stored secrets")
		})
	}
}

func TestS3ErrorOrderingAndNoFalseySignatureGuard(t *testing.T) {
	const v4 = "AWS4-HMAC-SHA256\n20300102T030405Z\n20300102/us-east-1/s3/aws4_request\nopaque"
	for _, test := range []struct {
		name        string
		secret      any
		credentials Object
		category    string
		message     string
	}{
		{"token lookup first", nil, Object{}, "unexpected", "'token'"},
		{"token decode before signature lookup", nil, Object{{"token", "QQ"}}, "unexpected", "Incorrect padding"},
		{"algorithm rejection before secret and signature", nil, s3TokenFields("AWS4-other"), "", ""},
		{"service rejection before secret and signature", nil, s3TokenFields(strings.Replace(v4, "/s3/", "/ec2/", 1)), "", ""},
		{"valid V4 secret before signature lookup", nil, s3TokenFields(v4), "type", "can only concatenate str (not \"NoneType\") to str"},
		{"V1 nil secret reaches signature lookup", nil, s3TokenFields("A"), "unexpected", "'signature'"},
		{"false signature is not skipped", "secret", append(s3TokenFields("A"), Field{"signature", false}), "type", "object of type 'bool' has no len()"},
		{"null signature is not skipped", "secret", append(s3TokenFields("A"), Field{"signature", nil}), "type", "object of type 'NoneType' has no len()"},
		{"empty dictionary compares without indexing", "secret", append(s3TokenFields("A"), Field{"signature", Object{}}), "", ""},
		{"nonempty dictionary indexes zero", "secret", append(s3TokenFields("A"), Field{"signature", Object{{"x", true}}}), "unexpected", "0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			valid, err := VerifyS3(test.secret, test.credentials)

			assert.False(t, valid)
			switch test.category {
			case "type":
				var typed *TypeError
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, test.message, typed.Message)
			case "unexpected":
				var typed *UnexpectedError
				require.ErrorAs(t, err, &typed)
				assert.Equal(t, test.message, typed.Message)
			default:
				require.NoError(t, err)
			}
		})
	}
}

func TestS3SignatureIsExactTextAndDoesNotUseHostRetry(t *testing.T) {
	// Independent pinned-source HMAC-SHA1 vector: secret=None, token bytes=A.
	const signature = "iy5meayDQyeOLdboalQxM9XKHFw="
	characters := make([]any, 0, len(signature))
	for _, character := range signature {
		characters = append(characters, string(character))
	}
	valid, err := VerifyS3(nil, Object{{"token", "Q!Q=="}, {"signature", characters}})
	require.NoError(t, err)
	assert.True(t, valid, "native Base64 ignores punctuation and auth_str_equal accepts character lists")
	for _, provided := range []string{strings.TrimRight(signature, "="), strings.ToUpper(signature), "wrong"} {
		valid, err := VerifyS3(nil, Object{
			{"token", "QQ=="}, {"signature", provided}, {"host", true},
		})

		require.NoError(t, err, "mismatch must not inspect host or attempt EC2's retry")
		assert.False(t, valid)
	}
}

func TestS3Base64IgnoresInteriorPaddingButRequiresTerminalPadding(t *testing.T) {
	for _, test := range []struct{ encoded, want string }{
		{"Q==Q==", "41"}, {"=QQ===", "41"}, {"QQ==!!AA==", "410000"},
		{"QQ==junk==", "4108ee9e"}, {"AAAA====", "000000"}, {"ab-_+/==", "69bfbffb"},
	} {
		decoded, err := DecodeS3Token(test.encoded)

		require.NoError(t, err)
		assert.Equal(t, test.want, hex.EncodeToString(decoded))
	}
	for _, encoded := range []string{"Q=Q=", "QQ==junk", "AA==AAAA"} {
		_, err := DecodeS3Token(encoded)

		var unexpected *UnexpectedError
		require.ErrorAs(t, err, &unexpected)
		assert.Equal(t, "Incorrect padding", unexpected.Message)
	}
}

func s3TokenFields(text string) Object {
	return Object{{"token", base64.StdEncoding.EncodeToString([]byte(text))}}
}

func decodeS3FixtureValue(t *testing.T, data []byte) any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	value, err := readJSONValue(decoder)
	require.NoError(t, err)
	return value
}

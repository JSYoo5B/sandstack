package oauth1

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const clientKey = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const ownerKey = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

var proofTime = time.Unix(1796600000, 0)

// Expectations follow OAuthlib v4.0.1 oauth1/rfc5849/{endpoints,signature.py}
// and Keystone f6ee80e153b7309b04bca598846431fe9c4a7249 oauth1/validator.py.
func TestOAuthlibSignatureVectors(t *testing.T) {
	// These signatures were independently produced by OAuthlib 4.0.1 Client.
	for _, test := range []struct{ method, signature string }{
		{"HMAC-SHA1", "4I9boViYjcjDGXHSlxPvkouUqdE="},
		{"HMAC-SHA256", "pJpLXBnKtgPuCgTtchFn5I6JfXtDhl19C39HcYB8gbI="},
		{"HMAC-SHA512", "cUS9fjXOlbqPVzMn6oG87Dv2Fe1fFN2T60dEVYzEphErC7sEvC0o1ZrBbFsfKHUgAwNEeZ+h6lUYpsqEoOnFUA=="},
		{"PLAINTEXT", "s%26%20ecret&tok%2Fen"},
	} {
		t.Run(test.method, func(t *testing.T) {
			request := Request{
				URL:    "HTTPS://EXAMPLE.COM:443/resource%2Fpart?z=last&a=two+words&a=%2B&empty=",
				Method: "POST", ContentType: "application/x-www-form-urlencoded",
				Body: "x=1&x=0&z=first",
				Authorization: authorization(map[string]string{
					"oauth_signature_method": test.method, "oauth_signature": test.signature,
					"oauth_verifier": "Abc23456", "oauth_token": ownerKey,
				}),
			}

			valid, err := request.Verify(AccessToken, "s& ecret", "tok/en", proofTime)

			require.NoError(t, err)
			assert.True(t, valid)
			valid, err = request.Verify(AccessToken, "wrong secret", "tok/en", proofTime)
			require.NoError(t, err)
			assert.False(t, valid)
		})
	}
}

func TestRFC5849SignatureBase(t *testing.T) {
	// RFC 5849 sections 3.4.1.1 and 3.4.1.3.2 use short keys and a historical
	// timestamp, so verify their signature construction independently of the
	// Keystone-specific format and time restrictions.
	request := Request{
		URL:    "http://example.com/request?b5=%3D%253D&a3=a&c%40=&a2=r%20b",
		Method: "POST", ContentType: "application/x-www-form-urlencoded",
		Body:          "c2&a3=2+q",
		Authorization: `OAuth realm="Example", oauth_consumer_key="9djdj82h48djs9d2", oauth_token="kkk9d7dh3k39sjv7", oauth_signature_method="HMAC-SHA1", oauth_timestamp="137131201", oauth_nonce="7d8f3e4a"`,
	}
	params, _, err := request.parameters()
	require.NoError(t, err)

	base, err := request.signatureBase(params)

	require.NoError(t, err)
	assert.Equal(t, "POST&http%3A%2F%2Fexample.com%2Frequest&"+
		"a2%3Dr%2520b%26a3%3D2%2520q%26a3%3Da%26b5%3D%253D%25253D%26"+
		"c%2540%3D%26c2%3D%26oauth_consumer_key%3D9djdj82h48djs9d2%26"+
		"oauth_nonce%3D7d8f3e4a%26oauth_signature_method%3DHMAC-SHA1%26"+
		"oauth_timestamp%3D137131201%26oauth_token%3Dkkk9d7dh3k39sjv7", base)
	mac := hmac.New(sha1.New, []byte("j49sk3j29djd&dh893hdasih9"))
	_, err = mac.Write([]byte(base))
	require.NoError(t, err)
	assert.Equal(t, "r6/TJjbCOr97/+UU0NsvSne7s5g=", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

func TestHeaderExtractionPreservesOAuthlibRules(t *testing.T) {
	fields, err := ParseAuthorization(`oAuTh realm="a,b", oauth_consumer_key="old", oauth_consumer_key="new", oauth_nonce="a+b%20c%252F", custom="a%20b"`)

	require.NoError(t, err)
	assert.Equal(t, "new", fields["oauth_consumer_key"])
	assert.Equal(t, "a+b c%2F", fields["oauth_nonce"])
	assert.Equal(t, "a,b", fields["realm"])
	assert.Equal(t, "a%20b", fields["custom"])

	for _, header := range []string{"", "Basic abc", "OAuth missing", "OAuth oauth_nonce="} {
		_, err := ParseAuthorization(header)
		assert.IsType(t, &UnexpectedError{}, err)
	}
	// urllib's parser accepts an unclosed quoted string as an unquoted value.
	fields, err = ParseAuthorization(`OAuth oauth_nonce="abc`)
	require.NoError(t, err)
	assert.Equal(t, `"abc`, fields["oauth_nonce"])
}

func TestBaseURI(t *testing.T) {
	for _, test := range []struct{ input, expected string }{
		{"HTTP://EXAMPLE.COM:80?x=1#fragment", "http://example.com/"},
		{"https://EXAMPLE.COM:443/a%2Fb;x?x=1", "https://example.com/a%2Fb;x"},
		{"http://example.com:8080/a b", "http://example.com:8080/a%20b"},
		{"https://[2001:0db8::1]:443/", "https://[2001:db8::1]/"},
		{"https://example.com/café", "https://example.com/café"},
	} {
		actual, err := baseURI(test.input)
		require.NoError(t, err)
		assert.Equal(t, test.expected, actual)
	}
	for _, uri := range []string{"/relative", "https:///missing", "https://host:0/", "https://host:65536/"} {
		_, err := baseURI(uri)
		assert.Error(t, err)
	}
}

func TestMandatoryAndModeValidation(t *testing.T) {
	for _, test := range []struct {
		name        string
		mode        Mode
		fields      map[string]string
		description string
	}{
		{"missing signature", RequestToken, map[string]string{"oauth_signature": ""}, "Missing mandatory OAuth parameters."},
		{"version", RequestToken, map[string]string{"oauth_version": "2.0"}, "Invalid OAuth version."},
		{"timestamp size", RequestToken, map[string]string{"oauth_timestamp": "1"}, "Invalid timestamp size"},
		{"timestamp integer", RequestToken, map[string]string{"oauth_timestamp": "179660000x"}, "Timestamp must be an integer."},
		{"timestamp window", RequestToken, map[string]string{"oauth_timestamp": "1796599399"}, "Timestamp given is invalid, differ from allowed by over 600 seconds."},
		{"client key", RequestToken, map[string]string{"oauth_consumer_key": strings.Repeat("A", 32)}, "Invalid client key format."},
		{"nonce", RequestToken, map[string]string{"oauth_nonce": "abc-123"}, "Invalid nonce format."},
		{"callback", RequestToken, nil, "Missing callback URI."},
		{"request realm", RequestToken, map[string]string{"realm": "movies", "oauth_callback": "oob"}, "Invalid realm ['movies']. Allowed are []."},
		{"resource owner", AccessToken, nil, "Missing resource owner."},
		{"resource format", AccessToken, map[string]string{"oauth_token": "short"}, "Invalid resource owner key format."},
		{"verifier missing", AccessToken, map[string]string{"oauth_token": ownerKey}, "Missing verifier."},
		{"verifier format", AccessToken, map[string]string{"oauth_token": ownerKey, "oauth_verifier": "Abc2345i"}, "Invalid verifier format."},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := Request{URL: "http://example.com/", Method: "POST", Authorization: authorization(test.fields)}

			valid, err := request.Verify(test.mode, "secret", "", proofTime)

			assert.False(t, valid)
			var protocol *ProtocolError
			require.ErrorAs(t, err, &protocol)
			assert.Equal(t, "invalid_request", protocol.Code)
			assert.Equal(t, test.description, protocol.Description)
		})
	}
}

func TestTimestampBoundaryAndNoReplayRegistry(t *testing.T) {
	request := Request{URL: "http://example.com/", Method: "POST", Authorization: authorization(map[string]string{"oauth_callback": "oob"})}
	for _, offset := range []time.Duration{-600 * time.Second, 0, 600 * time.Second} {
		for repeat := 0; repeat < 2; repeat++ {
			valid, err := request.Verify(RequestToken, "secret", "", proofTime.Add(offset))
			require.NoError(t, err)
			assert.True(t, valid)
		}
	}
	// OAuthlib uses floating-point time.time; test a reliably visible fraction.
	valid, err := request.Verify(RequestToken, "secret", "", proofTime.Add(600*time.Second+time.Millisecond))
	assert.False(t, valid)
	assert.Error(t, err)
}

func TestParameterSourcesAndDoubleDecoding(t *testing.T) {
	query := "oauth_consumer_key=" + clientKey + "&oauth_nonce=abc&oauth_timestamp=1796600000&oauth_signature_method=PLAINTEXT&oauth_signature=secret%2526&oauth_callback=oob"
	request := Request{URL: "http://example.com/?" + query, Method: "POST"}

	valid, err := request.Verify(RequestToken, "secret", "", proofTime)

	require.NoError(t, err)
	assert.True(t, valid)
	request.URL += "&oauth_nonce=def"
	_, err = request.Verify(RequestToken, "secret", "", proofTime)
	assert.EqualError(t, err, "(invalid_request) Duplicate OAuth1 entries.")

	request = Request{URL: "http://example.com/?x=one&x=two", Method: "POST", ContentType: "application/x-www-form-urlencoded", BodyParameters: url.Values{"x": {"one", "two"}}, Authorization: authorization(map[string]string{"oauth_callback": "oob"})}
	params, _, err := request.parameters()
	require.NoError(t, err)
	count := 0
	for _, param := range params {
		if param.key == "x" {
			count++
		}
	}
	assert.Equal(t, 3, count, "the first query value also appears once as the Keystone mapping body")

	request.URL = "http://example.com/?oauth_nonce=abc"
	request.BodyParameters = nil
	_, err = request.Verify(RequestToken, "secret", "", proofTime)
	assert.Error(t, err)

	request.URL = "http://example.com/"
	request.ContentType = "application/json"
	request.Body = `{"oauth_nonce":"nothex"}`
	valid, err = request.Verify(RequestToken, "secret", "", proofTime)
	require.NoError(t, err)
	assert.True(t, valid)
}

func TestProtectedResourceAndUnsupportedMethods(t *testing.T) {
	request := Request{URL: "http://example.com/", Method: "POST", Authorization: authorization(map[string]string{"oauth_token": ownerKey})}
	valid, err := request.Verify(ProtectedResource, "secret", "", proofTime)
	require.NoError(t, err)
	assert.True(t, valid)
	request.Authorization = authorization(map[string]string{"oauth_token": "bad"})
	valid, err = request.Verify(ProtectedResource, "secret", "", proofTime)
	assert.IsType(t, &ProtocolError{}, err)
	assert.False(t, valid)
	request.Authorization = "malformed"
	_, err = request.Verify(ProtectedResource, "secret", "", proofTime)
	assert.IsType(t, &UnexpectedError{}, err)

	request.Authorization = authorization(map[string]string{"oauth_callback": "oob", "oauth_signature_method": "HMAC-MD5"})
	_, err = request.Verify(RequestToken, "secret", "", proofTime)
	var protocol *ProtocolError
	require.ErrorAs(t, err, &protocol)
	assert.Equal(t, "invalid_signature_method", protocol.Code)
	for _, method := range []string{"RSA-SHA1", "RSA-SHA256", "RSA-SHA512"} {
		request.Authorization = authorization(map[string]string{"oauth_callback": "oob", "oauth_signature_method": method})
		_, err = request.Verify(RequestToken, "secret", "", proofTime)
		assert.IsType(t, &UnexpectedError{}, err)
	}
}

func TestOAuthlibRealmNormalization(t *testing.T) {
	// Independent OAuthlib 4.0.1 BaseEndpoint + sign_hmac_sha1 vectors. Its
	// substring check removes all realm parameters whenever Authorization
	// contains literal "realm", including in a callback value.
	for _, test := range []struct {
		name, query, body, contentType, callback, headerRealm, signature string
	}{
		{
			name: "query realm contributes to signature", query: "realm=movies", callback: "oob",
			signature: "xwH/lDipxQd9qDWD+MJvRI/w6Ng=",
		},
		{
			name: "callback substring removes query realm", query: "realm=movies", callback: "https://realm.example",
			signature: "ItOcWJ+mdPb2sXSB+w89sfuyvfQ=",
		},
		{
			name: "header realm removes query realm", query: "realm=query", headerRealm: "header",
			signature: "GjRKUOE8WGk2C7V3mx9oJCwbTdc=",
		},
		{
			name: "body realm contributes to signature", body: "realm=body",
			contentType: "application/x-www-form-urlencoded", callback: "oob",
			signature: "YugaiP6Miydkqj99pYLAb9JQmL8=",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fields := map[string]string{
				"oauth_token": ownerKey, "oauth_signature_method": "HMAC-SHA1",
				"oauth_signature": test.signature,
			}
			if test.callback != "" {
				fields["oauth_callback"] = test.callback
			}
			if test.headerRealm != "" {
				fields["realm"] = test.headerRealm
			}
			request := Request{
				URL: "https://example.com/resource?" + test.query, Method: "POST",
				Authorization: authorization(fields), Body: test.body, ContentType: test.contentType,
			}

			valid, err := request.Verify(ProtectedResource, "secret", "token", proofTime)

			require.NoError(t, err)
			assert.True(t, valid)
		})
	}
}

func TestRequestTokenUsesLastRealmAcrossAllSources(t *testing.T) {
	for _, test := range []struct {
		name, query, body, contentType, expected string
	}{
		{"query overrides header", "realm=query", "", "", "Invalid realm ['query']. Allowed are []."},
		{"body overrides header", "", "realm=body", "application/x-www-form-urlencoded", "Invalid realm ['body']. Allowed are []."},
		{"query overrides body", "realm=query", "realm=body", "application/x-www-form-urlencoded", "Invalid realm ['query']. Allowed are []."},
		{"empty query overrides header", "realm=", "", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := Request{
				URL: "https://example.com/resource?" + test.query, Method: "POST",
				Authorization: authorization(map[string]string{"realm": "header", "oauth_callback": "oob"}),
				Body:          test.body, ContentType: test.contentType,
			}

			valid, err := request.Verify(RequestToken, "secret", "", proofTime)

			if test.expected == "" {
				require.NoError(t, err)
				assert.True(t, valid)
			} else {
				var protocol *ProtocolError
				require.ErrorAs(t, err, &protocol)
				assert.Equal(t, test.expected, protocol.Description)
				assert.False(t, valid)
			}
		})
	}
}

func TestSignedRequestBindsMethodURIAndRepeatedValues(t *testing.T) {
	request := Request{URL: "https://example.com/resource?a=1&a=2", Method: "GET", Authorization: authorization(map[string]string{"oauth_token": ownerKey, "oauth_signature_method": "HMAC-SHA1"})}
	params, _, err := request.parameters()
	require.NoError(t, err)
	base, err := request.signatureBase(params)
	require.NoError(t, err)
	mac := hmac.New(sha1.New, []byte("secret&token"))
	_, err = mac.Write([]byte(base))
	require.NoError(t, err)
	request.Authorization = authorization(map[string]string{"oauth_token": ownerKey, "oauth_signature_method": "HMAC-SHA1", "oauth_signature": base64.StdEncoding.EncodeToString(mac.Sum(nil))})
	valid, err := request.Verify(ProtectedResource, "secret", "token", proofTime)
	require.NoError(t, err)
	assert.True(t, valid)
	for _, mutate := range []func(*Request){
		func(r *Request) { r.Method = "POST" },
		func(r *Request) { r.URL = "https://other.example/resource?a=1&a=2" },
		func(r *Request) { r.URL = "https://example.com/changed?a=1&a=2" },
		func(r *Request) { r.URL = "https://example.com/resource?a=1&a=3" },
	} {
		changed := request
		mutate(&changed)
		valid, err := changed.Verify(ProtectedResource, "secret", "token", proofTime)
		require.NoError(t, err)
		assert.False(t, valid)
	}
	request.URL = "HTTPS://EXAMPLE.COM:443/resource?a=2&a=1"
	valid, err = request.Verify(ProtectedResource, "secret", "token", proofTime)
	require.NoError(t, err)
	assert.True(t, valid, "sorting and default-port normalization preserve the proof")
}

func authorization(overrides map[string]string) string {
	fields := map[string]string{
		"oauth_consumer_key": clientKey, "oauth_nonce": "012abc", "oauth_timestamp": "1796600000",
		"oauth_version": "1.0", "oauth_signature_method": "PLAINTEXT", "oauth_signature": "secret&",
	}
	for key, value := range overrides {
		fields[key] = value
	}
	var items []string
	for key, value := range fields {
		items = append(items, fmt.Sprintf(`%s="%s"`, key, escape(value)))
	}
	return "OAuth " + strings.Join(items, ", ")
}

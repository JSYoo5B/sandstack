package identity

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Expected values follow Werkzeug 3.1.9 Authorization.from_header and
// formparser's Python parse_qsl(errors="werkzeug.url_quote") contract.
func TestOAuth2BasicParsingPreservesNativeOverrideBoundary(t *testing.T) {
	for _, test := range []struct {
		header, username, password string
		valid                      bool
	}{
		{"", "", "", false},
		{"Basic", "", "", true},
		{"bAsIc \t" + base64.StdEncoding.EncodeToString([]byte("u:s:tail")) + "\t ", "u", "s:tail", true},
		{"Basic " + base64.StdEncoding.EncodeToString([]byte("username")), "username", "", true},
		{"Basic " + base64.StdEncoding.EncodeToString([]byte(":secret")), "", "secret", true},
		{"Basic " + base64.StdEncoding.EncodeToString([]byte("이름:비밀+%2F")), "이름", "비밀+%2F", true},
		{"Basic\tYQ==", "", "", false},
		{"baſic YQ==", "", "", false},
		{"basİc YQ==", "", "", false},
		{"Basic /w==", "", "", false},
		{"Basic YQ===", "", "", false},
		{"Basic YQ==\r\n", "", "", false},
		{"Basic YR==", "a", "", true},
	} {
		t.Run(test.header, func(t *testing.T) {
			username, password, valid := oauth2BasicCredentials(test.header)
			assert.Equal(t, test.valid, valid)
			assert.Equal(t, test.username, username)
			assert.Equal(t, test.password, password)
		})
	}
}

func TestOAuth2URLFormDecodingKeepsMalformedPercentBytes(t *testing.T) {
	for _, test := range []struct{ encoded, decoded string }{
		{"u%2B%25+%2F", "u+% /"},
		{"%ff%FE", "%FF%FE"},
		{"%e2%82", "%E2%82"},
		{"%c3%a9", "é"},
		{"%ED%A0%80", "%ED%A0%80"},
		{"%00", "\x00"},
		{"%", "%"}, {"%2", "%2"}, {"%ZZ", "%ZZ"},
	} {
		assert.Equal(t, test.decoded, decodeOAuth2FormValue(test.encoded), test.encoded)
	}
	request := httptest.NewRequest("POST", "/?query=ignored&grant_type=query-value",
		strings.NewReader("grant_type=first&grant_type=second&client_secret=%ff+%ZZ"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	form, err := readOAuth2Form(request)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"grant_type": "first", "client_secret": "%FF %ZZ"}, form)
	for _, contentType := range []string{"", "application/json", "text/plain"} {
		request := httptest.NewRequest("POST", "/?grant_type=client_credentials", strings.NewReader("grant_type=client_credentials"))
		request.Header.Set("Content-Type", contentType)
		form, err := readOAuth2Form(request)
		require.NoError(t, err)
		assert.Empty(t, form)
	}
	request = httptest.NewRequest("POST", "/", strings.NewReader("grant_type=client_credentials&secret=\xff"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	form, err = readOAuth2Form(request)
	require.NoError(t, err)
	assert.Empty(t, form)
}

func TestOAuth2MultipartCharsetMatchesReplacementDecoding(t *testing.T) {
	for _, test := range []struct{ contentType, data, decoded string }{
		{"text/plain; charset=iso-8859-1", "\xe9", "é"},
		{"text/plain; charset=ascii", "\xff\xfe", "��"},
		{"text/plain; charset=utf-8", "\xe2\x82", "�"},
		{"", "\xf0\x9f\x92", "�"},
		{"", "\xf4\x90\x80\x80", "����"},
		{"", "\xe2\x82X", "�X"},
		{"", "\xed\xa0\x80", "���"},
		{"text/plain; charset=unknown", "한+%2F", "한+%2F"},
	} {
		assert.Equal(t, test.decoded, decodeOAuth2MultipartValue(test.contentType, []byte(test.data)))
	}
}

func TestOAuth2MultipartDoesNotDecodeTransferEncodings(t *testing.T) {
	body := "--boundary\r\n" +
		"Content-Disposition: form-data; name=\"grant_type\"\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
		"client=5Fcredentials\r\n--boundary--\r\n"
	request := httptest.NewRequest("POST", "/", strings.NewReader(body))
	request.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
	form, err := readOAuth2Form(request)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"grant_type": "client=5Fcredentials"}, form)
}

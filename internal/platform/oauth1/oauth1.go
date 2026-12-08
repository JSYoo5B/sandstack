// Package oauth1 verifies RFC 5849 proofs using Keystone's OAuthlib validator
// contract. Resource existence, ownership, expiry and verifier equality belong
// to the application service, rather than this protocol utility.
package oauth1

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"hash"
	"math"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Mode int

const (
	RequestToken Mode = iota
	AccessToken
	ProtectedResource
)

// Request preserves the original URL and form body, including repeated keys.
// Only an application/x-www-form-urlencoded body contributes parameters.
type Request struct {
	URL           string
	Method        string
	Authorization string
	ContentType   string
	Body          string
	// BodyParameters represents a mapping supplied directly to OAuthlib. Values
	// are already decoded; only the first value is used, as with MultiDict.items.
	// Keystone supplies the query mapping here, rather than its HTTP entity.
	BodyParameters url.Values
}

// ProtocolError corresponds to an OAuthlib OAuth1Error. An incorrect signature
// returns false without a ProtocolError.
type ProtocolError struct {
	Code        string
	Description string
}

func (e *ProtocolError) Error() string { return "(" + e.Code + ") " + e.Description }

// UnexpectedError represents a source-library exception outside OAuth1Error,
// such as a malformed Authorization header or Keystone's empty RSA key.
type UnexpectedError struct{ Description string }

func (e *UnexpectedError) Error() string { return e.Description }

func malformedHeader() error { return &UnexpectedError{Description: "Malformed authorization header"} }

func invalid(description string) error {
	return &ProtocolError{Code: "invalid_request", Description: description}
}

type parameter struct{ key, value string }

// ParseAuthorization extracts header fields before application lookups. It
// intentionally does not check mandatory fields, timestamps or signatures.
// Like OAuthlib's parse_keqv_list, repeated header names use the final value.
// OAuth parameter values use percent decoding, so a literal '+' remains '+'.
func ParseAuthorization(header string) (map[string]string, error) {
	result := map[string]string{}
	if len(header) < 6 || !strings.EqualFold(header[:6], "OAuth ") {
		return result, malformedHeader()
	}
	for _, item := range headerItems(header[6:]) {
		key, value, found := strings.Cut(item, "=")
		if !found || value == "" {
			return result, malformedHeader()
		}
		if strings.HasPrefix(value, "\"") && strings.HasSuffix(value, "\"") {
			if len(value) == 1 {
				value = ""
			} else {
				value = value[1 : len(value)-1]
			}
		}
		if strings.HasPrefix(key, "oauth_") {
			value = unescape(value)
		}
		result[key] = value
	}
	return result, nil
}

func headerItems(value string) []string {
	var items []string
	var current strings.Builder
	quoted, escaped := false, false
	for _, ch := range value {
		if escaped {
			current.WriteRune(ch)
			escaped = false
			continue
		}
		if quoted && ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			quoted = !quoted
		}
		if ch == ',' && !quoted {
			items = append(items, strings.TrimSpace(current.String()))
			current.Reset()
			continue
		}
		current.WriteRune(ch)
	}
	if current.Len() > 0 {
		items = append(items, strings.TrimSpace(current.String()))
	}
	return items
}

// OAuthlib's unquote tolerates a malformed percent escape and decodes valid
// escapes around it. Header values and the second OAuth form decoding use it.
func unescape(value string) string {
	var result strings.Builder
	for index := 0; index < len(value); index++ {
		if value[index] == '%' && index+2 < len(value) {
			if decoded, err := strconv.ParseUint(value[index+1:index+3], 16, 8); err == nil {
				result.WriteByte(byte(decoded))
				index += 2
				continue
			}
		}
		result.WriteByte(value[index])
	}
	return strings.ToValidUTF8(result.String(), "\uFFFD")
}

func formParameters(value string) ([]parameter, error) {
	var result []parameter
	if !characters(value, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-=&;:%+~,*@!()/?'$") {
		return nil, &UnexpectedError{Description: "Error trying to decode a non urlencoded string."}
	}
	for _, item := range strings.Split(value, "&") {
		if item == "" {
			continue
		}
		key, rawValue, _ := strings.Cut(item, "=")
		key, err := url.QueryUnescape(key)
		if err != nil {
			return nil, &UnexpectedError{Description: "Invalid hex encoding in query string."}
		}
		decoded, err := url.QueryUnescape(rawValue)
		if err != nil {
			return nil, &UnexpectedError{Description: "Invalid hex encoding in query string."}
		}
		key = strings.ToValidUTF8(key, "\uFFFD")
		decoded = strings.ToValidUTF8(decoded, "\uFFFD")
		if strings.HasPrefix(key, "oauth_") {
			decoded = unescape(decoded)
		}
		result = append(result, parameter{key, decoded})
	}
	return result, nil
}

func (r Request) parameters() ([]parameter, map[string]string, error) {
	uri, err := url.Parse(r.URL)
	if err != nil {
		return nil, nil, &UnexpectedError{Description: "Invalid request URI."}
	}
	query, err := formParameters(uri.RawQuery)
	if err != nil {
		return nil, nil, err
	}
	var header, body []parameter
	if r.Authorization != "" {
		fields, err := ParseAuthorization(r.Authorization)
		if err != nil {
			return nil, nil, err
		}
		for key, value := range fields {
			header = append(header, parameter{key, value})
		}
	}
	if strings.Contains(r.ContentType, "application/x-www-form-urlencoded") {
		if r.BodyParameters != nil {
			for key, values := range r.BodyParameters {
				if len(values) == 0 {
					continue
				}
				value := values[0]
				if strings.HasPrefix(key, "oauth_") {
					value = unescape(value)
				}
				body = append(body, parameter{key, value})
			}
		} else {
			// OAuthlib's extract_params ignores an invalid form body.
			body, _ = formParameters(r.Body)
		}
	}
	fields := map[string]string{}
	var sources []string
	duplicate := false
	var params []parameter
	for index, source := range [][]parameter{header, body, query} {
		hasOAuth := false
		for _, param := range source {
			params = append(params, param)
			if !strings.HasPrefix(param.key, "oauth_") {
				continue
			}
			hasOAuth = true
			if _, exists := fields[param.key]; exists {
				duplicate = true
			}
			fields[param.key] = param.value
		}
		if hasOAuth {
			sources = append(sources, []string{"AUTH_HEADER", "BODY", "QUERY"}[index])
		}
	}
	if len(sources) == 0 {
		return nil, nil, invalid("Missing mandatory OAuth parameters.")
	}
	if len(sources) > 1 {
		// OAuthlib passes a two-item tuple as the error description.
		return nil, nil, invalid(
			"('oauth_ params must come from only 1 signaturetype but were found in %s', '" +
				strings.Join(sources, ", ") + "')",
		)
	}
	if duplicate {
		return nil, nil, invalid("Duplicate OAuth1 entries.")
	}
	return params, fields, nil
}

// Verify checks protocol formats and the proof against known secrets. Keystone
// does not retain nonces; the same proof remains valid within the 600s window.
// The caller maps protocol errors according to its endpoint: OAuthlib's resource
// endpoint reports invalid proofs, while token endpoints expose their details.
func (r Request) Verify(mode Mode, consumerSecret, tokenSecret string, now time.Time) (bool, error) {
	params, fields, err := r.parameters()
	if err != nil {
		return false, err
	}
	for _, key := range []string{
		"oauth_signature", "oauth_consumer_key", "oauth_nonce", "oauth_timestamp", "oauth_signature_method",
	} {
		if fields[key] == "" {
			return false, invalid("Missing mandatory OAuth parameters.")
		}
	}
	method := fields["oauth_signature_method"]
	switch method {
	case "HMAC-SHA1", "HMAC-SHA256", "HMAC-SHA512", "PLAINTEXT", "RSA-SHA1", "RSA-SHA256", "RSA-SHA512":
	default:
		return false, &ProtocolError{Code: "invalid_signature_method", Description: fmt.Sprintf(
			"Invalid signature, %s not in ('HMAC-SHA1', 'HMAC-SHA256', 'HMAC-SHA512', "+
				"'RSA-SHA1', 'RSA-SHA256', 'RSA-SHA512', 'PLAINTEXT').", method)}
	}
	if version, present := fields["oauth_version"]; present && version != "1.0" {
		return false, invalid("Invalid OAuth version.")
	}
	stamp := fields["oauth_timestamp"]
	if len(stamp) != 10 {
		return false, invalid("Invalid timestamp size")
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(stamp), 10, 64)
	if err != nil {
		return false, invalid("Timestamp must be an integer.")
	}
	if math.Abs(float64(now.UnixNano())/1e9-float64(seconds)) > 600 {
		return false, invalid("Timestamp given is invalid, differ from allowed by over 600 seconds.")
	}
	if !hexKey(fields["oauth_consumer_key"]) {
		return false, invalid("Invalid client key format.")
	}
	if !characters(fields["oauth_nonce"], "abcdef0123456789") {
		return false, invalid("Invalid nonce format.")
	}
	switch mode {
	case RequestToken:
		realm := ""
		for _, param := range params {
			if param.key == "realm" {
				realm = param.value
			}
		}
		if realm != "" {
			return false, invalid(fmt.Sprintf("Invalid realm %s. Allowed are [].", pythonList(strings.Split(realm, " "))))
		}
		if fields["oauth_callback"] == "" {
			return false, invalid("Missing callback URI.")
		}
	case AccessToken, ProtectedResource:
		if fields["oauth_token"] == "" {
			return false, invalid("Missing resource owner.")
		}
		if !hexKey(fields["oauth_token"]) {
			return false, invalid("Invalid resource owner key format.")
		}
		if mode == AccessToken {
			verifier := fields["oauth_verifier"]
			if verifier == "" {
				return false, invalid("Missing verifier.")
			}
			if len(verifier) != 8 || !characters(verifier, "abcdefghkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789") {
				return false, invalid("Invalid verifier format.")
			}
		}
	default:
		return false, invalid("Invalid verification mode.")
	}
	// Keystone supplies an empty RSA key: no RSA signature can be verified.
	if strings.HasPrefix(method, "RSA-") {
		for _, ch := range fields["oauth_signature"] {
			if ch > 127 {
				return false, nil
			}
		}
		return false, &UnexpectedError{Description: "RSA verification key is not available"}
	}
	key := escape(consumerSecret) + "&"
	if fields["oauth_token"] != "" {
		key += escape(tokenSecret)
	}
	if method == "PLAINTEXT" {
		return hmac.Equal([]byte(key), []byte(fields["oauth_signature"])), nil
	}
	base, err := r.signatureBase(params)
	if err != nil {
		return false, err
	}
	var factory func() hash.Hash
	switch method {
	case "HMAC-SHA1":
		factory = sha1.New
	case "HMAC-SHA256":
		factory = sha256.New
	case "HMAC-SHA512":
		factory = sha512.New
	}
	mac := hmac.New(factory, []byte(key))
	_, _ = mac.Write([]byte(base))
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(fields["oauth_signature"])), nil
}

func characters(value, allowed string) bool {
	for _, ch := range value {
		if !strings.ContainsRune(allowed, ch) {
			return false
		}
	}
	return true
}

func hexKey(value string) bool { return len(value) == 32 && characters(value, "abcdef0123456789") }

func pythonList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = "'" + strings.ReplaceAll(value, "'", "\\'") + "'"
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func escape(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

func (r Request) signatureBase(params []parameter) (string, error) {
	uri, err := baseURI(r.URL)
	if err != nil {
		return "", err
	}
	encoded := make([]parameter, 0, len(params))
	for _, param := range params {
		// OAuthlib 4.0.1 BaseEndpoint._create_request removes every realm
		// parameter when this literal occurs anywhere in Authorization,
		// including within a callback URL. Preserve that source behavior.
		if param.key == "oauth_signature" || (param.key == "realm" && strings.Contains(r.Authorization, "realm")) {
			continue
		}
		encoded = append(encoded, parameter{escape(param.key), escape(param.value)})
	}
	sort.Slice(encoded, func(i, j int) bool {
		if encoded[i].key == encoded[j].key {
			return encoded[i].value < encoded[j].value
		}
		return encoded[i].key < encoded[j].key
	})
	pairs := make([]string, len(encoded))
	for i, param := range encoded {
		pairs[i] = param.key + "=" + param.value
	}
	return escape(strings.ToUpper(r.Method)) + "&" + escape(uri) + "&" + escape(strings.Join(pairs, "&")), nil
}

func baseURI(raw string) (string, error) {
	uri, err := url.Parse(raw)
	if err != nil || uri.Scheme == "" || uri.Hostname() == "" {
		return "", &UnexpectedError{Description: "Invalid request URI."}
	}
	scheme, host, port := strings.ToLower(uri.Scheme), strings.ToLower(uri.Hostname()), uri.Port()
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", &UnexpectedError{Description: "Invalid request URI."}
		}
		if !(scheme == "http" && number == 80) && !(scheme == "https" && number == 443) {
			host += ":" + strconv.Itoa(number)
		}
	}
	path := uri.RawPath
	if path == "" {
		path = uri.Path
	}
	if path == "" {
		path = "/"
	}
	return scheme + "://" + host + strings.ReplaceAll(path, " ", "%20"), nil
}

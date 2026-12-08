package ec2sign

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// Verify mirrors Keystone's EC2 signature check, including its host-without-port
// retry. A native Unauthorized result is false,nil. Other native exceptions use
// typed categories. Caller-owned objects are not mutated during verification.
func Verify(secret string, credentials Object) (bool, error) {
	credentials = normalized(credentials)
	expected, err := generate(secret, credentials)
	if err != nil {
		return false, err
	}
	provided, _ := credentials.get("signature")
	if !truthy(provided) {
		return false, nil
	}
	valid, err := equalSignature(provided, expected)
	if err != nil || valid {
		return valid, err
	}
	host, err := required(credentials, "host")
	if err != nil {
		return false, err
	}
	containsColon, err := containsString(host, ":")
	if err != nil {
		return false, err
	}
	if !containsColon {
		return false, nil
	}
	hostText, ok := host.(string)
	if !ok {
		return false, &TypeError{Message: "can only concatenate str (not \"" + typeName(host) + "\") to str"}
	}
	name, err := retryHostname(hostText)
	if err != nil {
		return false, err
	}
	for i := range credentials {
		if credentials[i].Name == "host" {
			credentials[i].Value = name
		}
	}
	expected, err = generate(secret, credentials)
	if err != nil {
		return false, err
	}
	return equalSignature(provided, expected)
}

// Python's urlsplit().hostname does not validate the port. In particular, a
// nonnumeric port still triggers a retry, unlike net/url.Parse's port parser.
func retryHostname(host string) (any, error) {
	host = strings.NewReplacer("\n", "", "\r", "", "\t", "").Replace(host)
	if end := strings.IndexAny(host, "/?#"); end >= 0 {
		host = host[:end]
	}
	if user := strings.LastIndexByte(host, '@'); user >= 0 {
		host = host[user+1:]
	}
	if strings.ContainsAny(host, "[]") {
		start, end := strings.IndexByte(host, '['), strings.IndexByte(host, ']')
		if start < 0 || end < start {
			return nil, &UnexpectedError{Message: "Invalid IPv6 URL"}
		}
		host = host[start+1 : end]
		if strings.HasPrefix(host, "v") {
			if !regexp.MustCompile(`^v[0-9a-fA-F]+\..+$`).MatchString(host) {
				return nil, &UnexpectedError{Message: "IPvFuture address is invalid"}
			}
		} else {
			address, err := netip.ParseAddr(host)
			if err != nil {
				return nil, &UnexpectedError{Message: pythonRepr(host) + " does not appear to be an IPv4 or IPv6 address"}
			}
			if address.Is4() {
				return nil, &UnexpectedError{Message: "An IPv4 address cannot be in brackets"}
			}
		}
	} else {
		host, _, _ = strings.Cut(host, ":")
	}
	if host == "" {
		return nil, nil
	}
	// Python lowercases the address while preserving an IPv6 zone identifier.
	address, zone, scoped := strings.Cut(host, "%")
	address = strings.ToLower(address)
	if scoped {
		address += "%" + zone
	}
	return address, nil
}

func generate(secret string, credentials Object) (string, error) {
	rawParams, err := required(credentials, "params")
	if err != nil {
		return "", err
	}
	params, ok := rawParams.(Object)
	if !ok {
		return "", attributeError(rawParams, "get")
	}
	params = normalized(params)
	version, _ := params.get("SignatureVersion")
	switch version {
	case "0":
		action, err := required(params, "Action")
		if err != nil {
			return "", err
		}
		timestamp, err := required(params, "Timestamp")
		if err != nil {
			return "", err
		}
		text, err := addVersionZero(action, timestamp)
		if err != nil {
			return "", err
		}
		return signBase64(sha1.New, secret, text), nil
	case "1":
		slices.SortStableFunc(params, func(a, b Field) int {
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		var text strings.Builder
		for _, field := range params {
			text.WriteString(field.Name)
			text.WriteString(pythonString(field.Value))
		}
		return signBase64(sha1.New, secret, text.String()), nil
	case "2":
		verb, err := required(credentials, "verb")
		if err != nil {
			return "", err
		}
		host, err := required(credentials, "host")
		if err != nil {
			return "", err
		}
		path, err := required(credentials, "path")
		if err != nil {
			return "", err
		}
		found := false
		for i := range params {
			if params[i].Name == "SignatureMethod" {
				params[i].Value, found = "HmacSHA256", true
			}
		}
		if !found {
			params = append(params, Field{"SignatureMethod", "HmacSHA256"})
		}
		text := pythonString(verb) + "\n" + pythonString(host) + "\n" + pythonString(path) + "\n" + canonicalQuery(params)
		return signBase64(sha256.New, secret, text), nil
	}
	v4, err := versionFour(credentials, params)
	if err != nil {
		return "", err
	}
	if v4 {
		return generateVersionFour(secret, credentials, params)
	}
	if version != nil {
		return "", &UnexpectedError{Message: "Unknown signature version: " + pythonString(version)}
	}
	return "", &UnexpectedError{Message: "Unexpected signature format"}
}

func versionFour(credentials, params Object) (bool, error) {
	if rawHeaders, found := credentials.get("headers"); found {
		headers, err := subscriptObject(rawHeaders)
		if err != nil {
			return false, err
		}
		if authorization, found := headers.get("Authorization"); found {
			text, ok := authorization.(string)
			if !ok {
				return false, attributeError(authorization, "startswith")
			}
			return strings.HasPrefix(text, "AWS4-HMAC-SHA256"), nil
		}
	}
	algorithm, _ := params.get("X-Amz-Algorithm")
	text, ok := algorithm.(string)
	return ok && text == "AWS4-HMAC-SHA256", nil
}

func generateVersionFour(secret string, credentials, params Object) (string, error) {
	values := map[string]any{}
	// The Python call evaluates these required arguments before entering v4.
	for _, name := range []string{"verb", "host", "path", "headers", "body_hash"} {
		value, err := required(credentials, name)
		if err != nil {
			return "", err
		}
		values[name] = value
	}
	verb, ok := values["verb"].(string)
	if !ok {
		return "", attributeError(values["verb"], "upper")
	}
	verb = strings.ToUpper(verb)
	query := ""
	if verb != "POST" {
		query = canonicalQuery(params)
	}
	headers, ok := values["headers"].(Object)
	if !ok {
		return "", attributeError(values["headers"], "items")
	}
	headers = normalized(headers)
	canonicalHeaders := map[string]string{}
	for _, field := range headers {
		value, ok := field.Value.(string)
		if !ok {
			return "", attributeError(field.Value, "strip")
		}
		canonicalHeaders[pythontext.TrimSpace(strings.ToLower(field.Name))] = pythontext.TrimSpace(value)
	}
	signed, err := authParameter(headers, params, "SignedHeaders")
	if err != nil {
		return "", err
	}
	signedHeaders, ok := signed.(string)
	if !ok {
		return "", attributeError(signed, "split")
	}
	stripPort := regexp.MustCompile(`^Boto/2\.[0-9]\.[0-2]`).MatchString(canonicalHeaders["user-agent"])
	var headerLines []string
	for _, name := range strings.Split(signedHeaders, ";") {
		value, found := canonicalHeaders[name]
		if !found {
			continue
		}
		if name == "host" && stripPort {
			value, _, _ = strings.Cut(value, ":")
		}
		headerLines = append(headerLines, name+":"+value)
	}
	parts := []any{verb, values["path"], query, strings.Join(headerLines, "\n") + "\n", signedHeaders, values["body_hash"]}
	canonical := make([]string, len(parts))
	for i, value := range parts {
		text, ok := value.(string)
		if !ok {
			return "", &TypeError{Message: fmt.Sprintf("sequence item %d: expected str instance, %s found", i, typeName(value))}
		}
		canonical[i] = text
	}
	credential, err := authParameter(headers, params, "Credential")
	if err != nil {
		return "", err
	}
	credentialText, ok := credential.(string)
	if !ok {
		return "", attributeError(credential, "split")
	}
	scope := strings.Split(credentialText, "/")
	if len(scope) < 2 {
		return "", &UnexpectedError{Message: "list index out of range"}
	}
	date, found := headers.get("X-Amz-Date")
	if !found {
		date, _ = params.get("X-Amz-Date")
	}
	dateText, ok := date.(string)
	if !ok {
		return "", attributeError(date, "startswith")
	}
	if !strings.HasPrefix(dateText, scope[1]) {
		return "", &UnexpectedError{Message: "Request date mismatch error"}
	}
	hash := sha256.Sum256([]byte(strings.Join(canonical, "\n")))
	text := "AWS4-HMAC-SHA256\n" + dateText + "\n" + strings.Join(scope[1:], "/") + "\n" + hex.EncodeToString(hash[:])
	if len(scope) < 4 {
		return "", &UnexpectedError{Message: fmt.Sprintf("not enough values to unpack (expected 2, got %d)", max(0, len(scope)-2))}
	}
	key := signSHA256([]byte("AWS4"+secret), scope[1])
	key = signSHA256(key, scope[2])
	key = signSHA256(key, scope[3])
	key = signSHA256(key, "aws4_request")
	return hex.EncodeToString(signSHA256(key, text)), nil
}

func authParameter(headers, params Object, name string) (any, error) {
	if value, found := headers.get("Authorization"); found {
		text, ok := value.(string)
		if !ok {
			return nil, attributeError(value, "partition")
		}
		_, rest, _ := strings.Cut(text, name+"=")
		value, _, _ := strings.Cut(rest, ",")
		return value, nil
	}
	value, _ := params.get("X-Amz-" + name)
	return value, nil
}

func canonicalQuery(params Object) string {
	params = normalized(params)
	slices.SortStableFunc(params, func(a, b Field) int { return strings.Compare(a.Name, b.Name) })
	parts := make([]string, len(params))
	for i, field := range params {
		parts[i] = escape(field.Name) + "=" + escape(pythonString(field.Value))
	}
	return strings.Join(parts, "&")
}

func escape(value string) string { return strings.ReplaceAll(url.QueryEscape(value), "+", "%20") }

func signBase64(factory func() hash.Hash, secret, text string) string {
	mac := hmac.New(factory, []byte(secret))
	_, _ = mac.Write([]byte(text))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func signSHA256(key []byte, text string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(text))
	return mac.Sum(nil)
}

func equalSignature(provided any, expected string) (bool, error) {
	if text, ok := provided.(string); ok {
		return hmac.Equal([]byte(text), []byte(expected)), nil
	}
	if items, ok := provided.([]any); ok {
		var text strings.Builder
		for _, value := range items {
			character, ok := value.(string)
			if !ok {
				return false, &TypeError{Message: "ord() expected string of length 1, but " + typeName(value) + " found"}
			}
			if len([]rune(character)) != 1 {
				return false, &TypeError{Message: fmt.Sprintf("ord() expected a character, but string of length %d found", len([]rune(character)))}
			}
			text.WriteString(character)
		}
		return hmac.Equal([]byte(text.String()), []byte(expected)), nil
	}
	if _, ok := provided.(Object); ok {
		return false, &UnexpectedError{Message: "0"}
	}
	return false, &TypeError{Message: "object of type '" + typeName(provided) + "' has no len()"}
}

func containsString(value any, wanted string) (bool, error) {
	switch value := value.(type) {
	case string:
		return strings.Contains(value, wanted), nil
	case []any:
		return slices.ContainsFunc(value, func(item any) bool { text, ok := item.(string); return ok && text == wanted }), nil
	case Object:
		_, found := value.get(wanted)
		return found, nil
	default:
		return false, &TypeError{Message: "argument of type '" + typeName(value) + "' is not iterable"}
	}
}

func addVersionZero(action, timestamp any) (string, error) {
	left, leftOK := action.(string)
	right, rightOK := timestamp.(string)
	if leftOK && rightOK {
		return left + right, nil
	}
	if leftOK {
		return "", &TypeError{Message: "can only concatenate str (not \"" + typeName(timestamp) + "\") to str"}
	}
	if (typeName(action) == "int" || typeName(action) == "float" || typeName(action) == "bool") &&
		(typeName(timestamp) == "int" || typeName(timestamp) == "float" || typeName(timestamp) == "bool") {
		resultType := "int"
		if typeName(action) == "float" || typeName(timestamp) == "float" {
			resultType = "float"
		}
		return "", &UnexpectedError{Message: "'" + resultType + "' object has no attribute 'encode'"}
	}
	if _, leftList := action.([]any); leftList {
		if _, rightList := timestamp.([]any); rightList {
			return "", attributeError(action, "encode")
		}
	}
	return "", &TypeError{Message: "unsupported operand type(s) for +: '" + typeName(action) + "' and '" + typeName(timestamp) + "'"}
}

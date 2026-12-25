package keymanager

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/isotime"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L132-L194
var secretSchema = object(
	field{"name", nullableText(255)},
	field{"algorithm", text(255)},
	field{"mode", text(255)},
	field{"bit_length", schema{types: []string{"integer"}, minimum: 1, maximum: 32767}},
	field{"expiration", text(255)},
	field{"payload", schema{types: []string{"string"}, concealed: true}},
	field{"secret_type", bounded(80, choice(
		"symmetric", "passphrase", "private", "public", "certificate", "opaque"))},
	field{"payload_content_type", nullableText(255)},
	field{"payload_content_encoding", bounded(255, choice("base64"))},
	field{"transport_key_needed", choice("true", "false")},
	field{"transport_key_id", text(0)},
)

var createSecret = action{
	operation: "Secret creation", allowed: allow("secrets:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		body, err := c.readBody("Secret", secretSchema)
		if err != nil {
			return err
		}
		secret, err := c.parseSecret(body, "Secret", false)
		if err != nil {
			return err
		}
		if err := c.service.CheckQuota(c.caller.ProjectID, domain.QuotaSecrets); err != nil {
			return err
		}
		if secret.HasPayload() {
			err = c.checkStoreKey(optionalText(body, "transport_key_id"))
		} else if textValue(body, "transport_key_needed") == "true" {
			err = raise(http.StatusBadRequest, "Secret store supported plugin not found.")
		}
		if err != nil {
			return err
		}
		secret.ProjectID, secret.CreatorID = c.caller.ProjectID, c.caller.UserID
		ref := c.ref("secrets", c.service.CreateSecret(secret).ID)
		c.w.Header().Set("Location", ref)
		return c.json(http.StatusCreated, map[string]any{"secret_ref": ref})
	},
}

// parseSecret applies the checks that follow the schema. An order's metadata
// passes the same checks but may name a content type without a payload.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/common/validators.py#L196-L330
func (c *call) parseSecret(body map[string]any, name string, order bool) (domain.Secret, error) {
	secret := domain.Secret{
		Name: optionalText(body, "name"), Type: textValue(body, "secret_type"),
		Algorithm: optionalText(body, "algorithm"), Mode: optionalText(body, "mode"),
		BitLength: integerValue(body, "bit_length"),
	}
	if value := textValue(body, "expiration"); value != "" {
		expiration, err := isotime.Parse(value)
		// Barbican handles only the errors of an unreadable date.
		if errors.Is(err, isotime.ErrUTCOverflow) {
			return secret, unexpected()
		}
		if err != nil {
			return secret, invalidProperty(name, "Invalid date for 'expiration'", "expiration")
		}
		if !expiration.After(c.now()) {
			return secret, invalidProperty(name, "'expiration' is before current time", "expiration")
		}
		secret.Expiration = &expiration
	}
	contentType := optionalText(body, "payload_content_type")
	unsupported := "payload_content_type is not one of " + reprList(supportedTypes)
	if _, given := body["payload"]; given {
		err := parsePayload(&secret, body, name, contentType, unsupported)
		return secret, err
	}
	if _, given := body["payload_content_type"]; !given {
		return secret, nil
	}
	if !order {
		return secret, invalidProperty(name,
			"payload must be provided when payload_content_type is specified", "payload")
	}
	if contentType != nil && *contentType != "" && !isSupportedContentType(*contentType) {
		return secret, invalidProperty(name, unsupported, "payload_content_type")
	}
	return secret, nil
}

func parsePayload(
	secret *domain.Secret, body map[string]any, name string, contentType *string, unsupported string,
) error {
	if contentType == nil {
		return invalidProperty(name,
			"If 'payload' is supplied, 'payload_content_type' must also be supplied.", "payload_content_type")
	}
	if !isSupportedContentType(*contentType) {
		return invalidProperty(name, unsupported, "payload_content_type")
	}
	stored := normalizeContentType(*contentType)
	encoding := optionalText(body, "payload_content_encoding")
	if stored == plainText && encoding != nil {
		return invalidProperty(name, "payload_content_encoding is not one of None", "payload_content_encoding")
	}
	if stored != plainText && encoding == nil {
		return invalidProperty(name,
			"payload_content_encoding is not one of "+reprList(binaryEncodings), "payload_content_encoding")
	}
	payload := textValue(body, "payload")
	if len(payload) > maxPayloadBytes {
		return abort(http.StatusRequestEntityTooLarge, tooLarge)
	}
	if payload == "" {
		return invalidProperty(name, "If 'payload' specified, must be non empty", "payload")
	}
	data := []byte(payload)
	if encoding != nil {
		decoded, ok := decodeBase64(payload)
		if !ok {
			return invalidProperty(name, "Invalid payload for payload_content_encoding", "payload")
		}
		data = decoded
	}
	secret.ContentType, secret.Payload = stored, data
	return nil
}

const tooLarge = "Provided information too large to process"

func findSecret(c *call) error {
	id := c.param("secretID")
	if !isUUID4(id) {
		return abort(http.StatusNotFound, "Not Found. Provided secret id is invalid.")
	}
	secret, err := c.service.Secret(id)
	c.secret = secret
	return err
}

// creatorView shows null for what nobody created.
func creatorView(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func (c *call) secretView(secret domain.Secret) map[string]any {
	view := map[string]any{
		"created":     isoformat(secret.CreatedAt),
		"updated":     isoformat(secret.UpdatedAt),
		"status":      domain.StatusActive,
		"name":        secret.Name,
		"secret_type": secret.Type,
		"expiration":  optionalTime(secret.Expiration),
		"algorithm":   secret.Algorithm,
		"bit_length":  secret.BitLength,
		"mode":        secret.Mode,
		"creator_id":  creatorView(secret.CreatorID),
		"secret_ref":  c.ref("secrets", secret.ID),
	}
	if secret.HasPayload() {
		view["content_types"] = map[string]string{"default": secret.ContentType}
	}
	if c.version >= 1 {
		consumers := make([]map[string]string, len(secret.Consumers))
		for i, consumer := range secret.Consumers {
			consumers[i] = map[string]string{
				"service": consumer.Service, "resource_type": consumer.ResourceType, "resource_id": consumer.ResourceID,
			}
		}
		view["consumers"] = consumers
	}
	if c.version >= 3 {
		view["secret_store_id"], view["secret_store_ref"] = nil, nil
	}
	return view
}

// wantsJSON is false for the deprecated payload retrieval, which any other
// Accept value requests.
func (c *call) wantsJSON() bool {
	accept := acceptHeader(c.r)
	return len(c.r.Header.Values("Accept")) == 0 || accept == "application/json" || accept == "*/*"
}

var showSecret = action{
	offers:    anyMedia,
	operation: "Secret retrieval",
	allowed: func(c *call) bool {
		if c.wantsJSON() {
			return allowSecret("secret:get")(c)
		}
		return allowSecret("secret:decrypt")(c)
	},
	serve: func(c *call) error {
		if c.wantsJSON() {
			// Barbican asks the store of the payload for a transport key and
			// fails when there is no payload.
			needed := strings.EqualFold(webob.Query(c.r.URL.RawQuery).Get("transport_key_needed"), "true")
			if needed && !c.secret.HasPayload() {
				return unexpected()
			}
			return c.json(http.StatusOK, c.secretView(c.secret))
		}
		return c.writePayload()
	},
}

var showPayload = action{
	offers:    anyMedia,
	operation: "Secret payload retrieval", allowed: allowSecret("secret:decrypt"), serve: (*call).writePayload,
}

// refusePayloadMethod checks the policy first, because one Barbican handler
// receives every method.
var refusePayloadMethod = action{
	offers:    anyMedia,
	operation: "Secret payload retrieval", allowed: allowSecret("secret:decrypt"),
	serve: func(*call) error { return abort(http.StatusMethodNotAllowed, "") },
}

// writePayload answers with the Accept value itself as the content type, even
// for */*, which selects the stored type.
// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/plugin/resources.py#L129-L159
func (c *call) writePayload() error {
	accept := acceptHeader(c.r)
	if !c.secret.HasPayload() {
		return abort(http.StatusNotFound, "Not Found. Sorry but your secret has no payload.")
	}
	if err := c.checkSessionKey(); err != nil {
		return err
	}
	if accept == "" {
		accept = octetStream
	}
	contentType := withCharset(accept)
	if accept == "*/*" {
		accept = c.secret.ContentType
	}
	if !isSupportedContentType(accept) {
		return raise(http.StatusNotAcceptable, "Wrong payload content-type")
	}
	if normalizeContentType(accept) == plainText && !utf8.Valid(c.secret.Payload) {
		return raise(http.StatusNotAcceptable, "Wrong payload content-type")
	}
	c.w.Header().Set("Content-Type", contentType)
	c.w.WriteHeader(http.StatusOK)
	_, _ = c.w.Write(c.secret.Payload)
	return nil
}

// storePayload is the second step of a two-step secret.
var storePayload = action{
	offers:    anyMedia,
	operation: "Secret update", allowed: allowSecret("secret:put"),
	contentTypes: []string{octetStream, plainText},
	serve: func(c *call) error {
		payload, err := io.ReadAll(io.LimitReader(c.r.Body, maxPayloadBytes+1))
		if err != nil {
			return unexpected()
		}
		if len(payload) == 0 {
			return raise(http.StatusBadRequest, "No data supplied to process.")
		}
		if len(payload) > maxPayloadBytes {
			return raise(http.StatusRequestEntityTooLarge, tooLarge)
		}
		if c.secret.HasPayload() {
			return abort(http.StatusConflict, "Secret already has data, cannot modify it.")
		}
		var transportKeyID *string
		if query := webob.Query(c.r.URL.RawQuery); query.Has("transport_key_id") {
			id := query.Get("transport_key_id")
			transportKeyID = &id
		}
		keyErr := c.checkStoreKey(transportKeyID)
		if errors.Is(keyErr, errUnknownStoreKey) {
			return keyErr
		}
		mediaType, _, _ := strings.Cut(c.r.Header.Get("Content-Type"), ";")
		mediaType = strings.TrimSpace(mediaType)
		if encoding := c.r.Header.Get("Content-Encoding"); mediaType != plainText && encoding != "" {
			if !strings.EqualFold(encoding, "base64") {
				return raise(http.StatusBadRequest,
					"Text-based binary secret payloads must specify a content-encoding of 'base64'")
			}
			decoded, ok := decodeBase64Body(payload)
			if !ok {
				return unexpected()
			}
			payload = decoded
		}
		if keyErr != nil {
			return keyErr
		}
		if err := c.service.StorePayload(c.secret.ID, mediaType, payload); err != nil {
			return err
		}
		return c.noContent()
	},
}

var deleteSecret = action{
	offers:    anyMedia,
	operation: "Secret deletion", allowed: allowSecret("secret:delete"),
	serve: func(c *call) error {
		keepConsumed := c.version >= 2
		if values, given := webob.Query(c.r.URL.RawQuery)["force"]; keepConsumed && given {
			force, ok := parseBoolean(values[0])
			if !ok {
				return invalidQuery()
			}
			keepConsumed = !force
		}
		if err := c.service.DeleteSecret(c.secret.ID, keepConsumed); err != nil {
			return err
		}
		return c.noContent()
	},
}

func invalidQuery() error {
	return abort(http.StatusBadRequest, "URI provided invalid query string parameters.")
}

// parseBoolean follows oslo.utils bool_from_string with strict set.
func parseBoolean(value string) (parsed, ok bool) {
	switch strings.ToLower(pythontext.TrimSpace(value)) {
	case "1", "t", "true", "on", "y", "yes":
		return true, true
	case "0", "f", "false", "off", "n", "no":
		return false, true
	}
	return false, false
}

// compareTimes compares the microseconds that a database stores.
func compareTimes(a, b time.Time) int {
	return a.Truncate(time.Microsecond).Compare(b.Truncate(time.Microsecond))
}

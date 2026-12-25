package keymanager

import (
	"net/http"
	"regexp"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

var (
	metadataSchema = schema{
		types: []string{"object"}, concealed: true, required: []string{"metadata"}, draft3: true,
		fields: []field{{"metadata", schema{types: []string{"object"}}}},
	}
	metadatumSchema = schema{
		types: []string{"object"}, concealed: true, required: []string{"key", "value"}, closed: true, draft3: true,
		fields: []field{{"key", text(255)}, {"value", text(255)}},
	}
	metadataKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
)

func checkMetadataKey(key string) error {
	if !metadataKeyPattern.MatchString(key) {
		return abort(http.StatusBadRequest, "Invalid Key. Key must be URL safe.")
	}
	return nil
}

// findMetadatum refuses other methods before Pecan reads the Accept header.
func findMetadatum(c *call) error {
	if err := findSecret(c); err != nil {
		return err
	}
	switch c.r.Method {
	case http.MethodGet, http.MethodPut, http.MethodDelete:
		return nil
	default:
		return abort(http.StatusMethodNotAllowed, "")
	}
}

var showMetadata = action{
	offers:    anyMedia,
	operation: "Secret metadata retrieval", allowed: allowSecret("secret_meta:get"),
	serve: func(c *call) error {
		metadata := c.secret.Metadata
		if metadata == nil {
			metadata = map[string]string{}
		}
		return c.json(http.StatusOK, map[string]any{"metadata": metadata})
	},
}

var replaceMetadata = action{
	operation: "Secret metadata creation", allowed: allowSecret("secret_meta:put"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		body, err := c.readBody("SecretMetadata", metadataSchema)
		if err != nil {
			return err
		}
		metadata := map[string]string{}
		for key, value := range body["metadata"].(map[string]any) {
			if err := checkMetadataKey(key); err != nil {
				return err
			}
			text, ok := value.(string)
			if !ok {
				return abort(http.StatusBadRequest, "Invalid Metadata. Keys and Values must be Strings.")
			}
			metadata[pythontext.Lower(key)] = text
		}
		if err := c.service.ReplaceSecretMetadata(c.secret.ID, metadata); err != nil {
			return err
		}
		return c.json(http.StatusCreated, map[string]any{"metadata_ref": c.ref("secrets", c.secret.ID, "metadata")})
	},
}

func (c *call) readMetadatum() (key, value string, err error) {
	body, err := c.readBody("SecretMetadatum", metadatumSchema)
	if err != nil {
		return "", "", err
	}
	key = textValue(body, "key")
	return pythontext.Lower(key), textValue(body, "value"), checkMetadataKey(key)
}

func metadatumView(key, value string) map[string]any {
	return map[string]any{"key": key, "value": value}
}

var createMetadatum = action{
	operation: "Secret metadatum creation", allowed: allowSecret("secret_meta:post"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		key, value, err := c.readMetadatum()
		if err != nil {
			return err
		}
		if err := c.service.CreateSecretMetadatum(c.secret.ID, key, value); err != nil {
			return err
		}
		c.w.Header().Set("Location", c.ref("secrets", c.secret.ID, "metadata", key))
		return c.json(http.StatusCreated, metadatumView(key, value))
	},
}

func metadatumNotFound() error { return abort(http.StatusNotFound, "Secret metadata not found.") }

var showMetadatum = action{
	operation: "Secret metadatum retrieval", allowed: allowSecret("secret_meta:get"),
	serve: func(c *call) error {
		key := c.param("key")
		value, ok := c.secret.Metadata[key]
		if !ok {
			return metadatumNotFound()
		}
		return c.json(http.StatusOK, metadatumView(key, value))
	},
}

var updateMetadatum = action{
	offers:    anyMedia,
	operation: "Secret metadatum update", allowed: allowSecret("secret_meta:put"), contentTypes: jsonOnly,
	serve: func(c *call) error {
		key, value, err := c.readMetadatum()
		if err != nil {
			return err
		}
		if _, ok := c.secret.Metadata[c.param("key")]; !ok {
			return metadatumNotFound()
		}
		if key != c.param("key") {
			// Barbican drops the rest of this sentence.
			return abort(http.StatusConflict, "Key in request data does not match key in the ")
		}
		if err := c.service.UpdateSecretMetadatum(c.secret.ID, key, value); err != nil {
			return err
		}
		return c.json(http.StatusOK, metadatumView(key, value))
	},
}

var deleteMetadatum = action{
	offers:    anyMedia,
	operation: "Secret metadatum removal", allowed: allowSecret("secret_meta:delete"),
	serve: func(c *call) error {
		if err := c.service.DeleteSecretMetadatum(c.secret.ID, c.param("key")); err != nil {
			return err
		}
		return c.noContent()
	},
}

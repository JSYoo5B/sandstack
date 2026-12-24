package compute

import (
	"encoding/json"

	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// Nova forbids key pair generation from this microversion.
const keyPairImportOnlyMicroversion = 92

type keyPairRequest struct {
	name      string
	keyType   string
	userID    string
	publicKey *string
}

func keyPairRequestOf(body pyValue) keyPairRequest {
	keypair := body.fields["keypair"]
	request := keyPairRequest{
		name:    pythontext.TrimSpace(keypair.fields["name"].text),
		keyType: keypair.fields["type"].text,
		userID:  keypair.fields["user_id"].text,
	}
	if value, ok := keypair.field("public_key"); ok {
		request.publicKey = &value.text
	}
	return request
}

func jsonString(value json.RawMessage) (string, bool) {
	var text string
	if len(value) == 0 || value[0] != '"' || json.Unmarshal(value, &text) != nil {
		return "", false
	}
	return text, true
}

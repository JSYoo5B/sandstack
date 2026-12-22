package compute

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	domaincompute "github.com/JSYoo5B/sandstack/internal/domain/compute"
)

var (
	errKeyPairImportRequired = errors.New("'public_key' is a required property")
	errKeyPairRequest        = errors.New("expected one keypair object with a valid name and an optional public_key string")
	keyPairName              = regexp.MustCompile(`^[-_ a-zA-Z0-9]{1,255}$`)
	// https://github.com/openstack/nova/blob/441df858f0e2ac98f571143797c17c40e5bf21a4/nova/api/validation/parameter_types.py#L310-L320
	extendedKeyPairName = regexp.MustCompile(`^[-_@. a-zA-Z0-9]{1,255}$`)
)

// Nova forbids key pair generation from this microversion.
const keyPairImportOnlyMicroversion = 92

type keyPairRequest struct {
	name      string
	keyType   string
	userID    string
	publicKey *string
}

func parseKeyPairRequest(data []byte, version microversion) (keyPairRequest, error) {
	if !utf8.Valid(data) {
		return keyPairRequest{}, errKeyPairRequest
	}
	envelope, err := readUniqueObject(data)
	if err != nil || len(envelope) != 1 {
		return keyPairRequest{}, errKeyPairRequest
	}
	fields, err := readUniqueObject(envelope["keypair"])
	if err != nil {
		return keyPairRequest{}, errKeyPairRequest
	}
	var request keyPairRequest
	for field, value := range fields {
		text, ok := jsonString(value)
		if !ok {
			return keyPairRequest{}, errKeyPairRequest
		}
		switch field {
		case "name":
			request.name = text
		case "public_key":
			request.publicKey = &text
		case "type":
			if !version.atLeast(2) || (text != domaincompute.KeyPairTypeSSH && text != domaincompute.KeyPairTypeX509) {
				return keyPairRequest{}, errKeyPairRequest
			}
			request.keyType = text
		case "user_id":
			if !version.atLeast(10) {
				return keyPairRequest{}, errKeyPairRequest
			}
			request.userID = text
		default:
			return keyPairRequest{}, errKeyPairRequest
		}
	}
	names := keyPairName
	if version.atLeast(keyPairImportOnlyMicroversion) {
		if request.publicKey == nil {
			return keyPairRequest{}, errKeyPairImportRequired
		}
		names = extendedKeyPairName
	}
	if !names.MatchString(request.name) || strings.TrimSpace(request.name) != request.name {
		return keyPairRequest{}, errKeyPairRequest
	}
	return request, nil
}

func jsonString(value json.RawMessage) (string, bool) {
	var text string
	if len(value) == 0 || value[0] != '"' || json.Unmarshal(value, &text) != nil {
		return "", false
	}
	return text, true
}

package ec2sign

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// VerifyS3 mirrors Keystone S3Resource._check_signature at
// f6ee80e153b7309b04bca598846431fe9c4a7249. Signature computation precedes
// signature lookup. Native Unauthorized results are false,nil; other errors
// retain the same categories as Verify. This protocol has no host retry.
func VerifyS3(secret any, credentials Object) (bool, error) {
	value, err := required(credentials, "token")
	if err != nil {
		return false, err
	}
	text, err := DecodeS3Token(value)
	if err != nil {
		return false, err
	}
	var signature string
	if !strings.HasPrefix(string(text), "AWS4") {
		signature = signBase64(sha1.New, pythonString(secret), string(text))
	} else {
		lines := strings.Split(string(text), "\n")
		if len(lines) != 4 || lines[0] != "AWS4-HMAC-SHA256" {
			return false, nil
		}
		scope := strings.Split(lines[2], "/")
		if len(scope) != 4 || scope[3] != "aws4_request" {
			return false, nil
		}
		if scope[2] != "s3" && scope[2] != "iam" && scope[2] != "sts" {
			return false, nil
		}
		secretText, ok := secret.(string)
		if !ok {
			return false, &TypeError{Message: "can only concatenate str (not \"" + typeName(secret) + "\") to str"}
		}
		key := signSHA256([]byte("AWS4"+secretText), scope[0])
		key = signSHA256(key, scope[1])
		key = signSHA256(key, scope[2])
		key = signSHA256(key, "aws4_request")
		signature = hex.EncodeToString(signSHA256(key, string(text)))
	}
	provided, err := required(credentials, "signature")
	if err != nil {
		return false, err
	}
	// auth_str_equal only subscripts a dictionary when its length is nonzero.
	// Verify's separate falsey guard already handles this case for EC2.
	if object, ok := provided.(Object); ok && len(object) == 0 {
		return false, nil
	}
	return equalSignature(provided, signature)
}

// DecodeS3Token implements urlsafe_b64decode(str(value)) for the supported
// CPython 3.14.10 oracle. It accepts both Base64 alphabets and ignores unrelated
// ASCII characters, but requires terminal padding for incomplete quartets.
// The decoded bytes need not be UTF-8; timestamp extraction checks that later.
func DecodeS3Token(value any) ([]byte, error) {
	text := pythonString(value)
	data := make([]byte, 0, len(text))
	padding := 0
	for _, character := range []byte(text) {
		if character > 0x7f {
			return nil, &UnexpectedError{Message: "string argument should contain only ASCII characters"}
		}
		switch {
		case character >= 'A' && character <= 'Z', character >= 'a' && character <= 'z',
			character >= '0' && character <= '9', character == '+', character == '/':
			data = append(data, character)
			padding = 0
		case character == '-', character == '_':
			if character == '-' {
				character = '+'
			} else {
				character = '/'
			}
			data = append(data, character)
			padding = 0
		case character == '=':
			padding++
		}
	}
	remaining := len(data) % 4
	if remaining == 1 {
		return nil, &UnexpectedError{Message: fmt.Sprintf(
			"Invalid base64-encoded string: number of data characters (%d) cannot be 1 more than a multiple of 4", len(data),
		)}
	}
	if remaining != 0 && padding < 4-remaining {
		return nil, &UnexpectedError{Message: "Incorrect padding"}
	}
	decoded, err := base64.RawStdEncoding.DecodeString(string(data))
	if err != nil {
		return nil, &UnexpectedError{Message: "Incorrect padding"}
	}
	return decoded, nil
}

package identity

import (
	"strings"
	"unicode/utf8"

	domain "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

// AuthenticateS3 validates the signed request through the same stored identity
// and delegated-credential rules as EC2. S3 signature input and timestamp
// extraction are distinct from the EC2 canonical-request signing protocol.
func (s *Service) AuthenticateS3(caller string, read func() (ec2sign.Object, error)) (domain.Token, error) {
	return s.authenticateSignedExchange(caller, read, "identity:s3tokens_validate", verifyS3Signature, s.checkS3Timestamp)
}

// Stored credential blobs use the application's ordered object representation;
// the technical signer needs its own ordered objects to reproduce Python repr.
func verifyS3Signature(secret any, credentials ec2sign.Object) (bool, error) {
	return ec2sign.VerifyS3(s3SecretValue(secret), credentials)
}

func s3SecretValue(value any) any {
	switch typed := value.(type) {
	case blobObject:
		object := make(ec2sign.Object, 0, len(typed))
		for _, field := range typed {
			object = append(object, ec2sign.Field{Name: field.key, Value: s3SecretValue(field.value)})
		}
		return object
	case []any:
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = s3SecretValue(item)
		}
		return items
	default:
		return value
	}
}

func (s *Service) checkS3Timestamp(credentials ec2sign.Object) error {
	timestamp, err := explicitEC2Timestamp(credentials)
	if err != nil {
		return err
	}
	if !ec2ValueTruthy(timestamp) {
		token, _ := ec2Field(credentials, "token")
		timestamp = s3TokenTimestamp(token)
	}
	return s.checkSignedTimestamp(timestamp)
}

func s3TokenTimestamp(token any) any {
	decoded, err := ec2sign.DecodeS3Token(token)
	if err != nil || !utf8.Valid(decoded) {
		return nil
	}
	lines := strings.Split(string(decoded), "\n")
	if lines[0] == "AWS4-HMAC-SHA256" {
		if len(lines) < 2 {
			return nil
		}
		return pythontext.TrimSpace(lines[1])
	}
	if len(lines) > 3 {
		if timestamp := pythontext.TrimSpace(lines[3]); timestamp != "" {
			return timestamp
		}
	}
	for _, line := range lines[min(4, len(lines)):] {
		name, value, found := strings.Cut(line, ":")
		if found && strings.EqualFold(name, "x-amz-date") {
			return pythontext.TrimSpace(value)
		}
	}
	return nil
}

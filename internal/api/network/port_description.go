package network

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

const maxPortDescriptionLength = 255

type portDescriptionError struct {
	reason string
}

func (e portDescriptionError) Error() string {
	return "Invalid input for description. Reason: " + e.reason + "."
}

func parsePortDescription(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	var description string
	if !decodeCreateField(raw, &description) {
		return nil, portDescriptionError{
			reason: fmt.Sprintf("'%s' is not a valid string", pythonText(raw)),
		}
	}
	if utf8.RuneCountInString(description) > maxPortDescriptionLength {
		return nil, portDescriptionError{
			reason: fmt.Sprintf("'%s' exceeds maximum length of %d", description, maxPortDescriptionLength),
		}
	}
	return &description, nil
}

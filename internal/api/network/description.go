package network

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"
)

const maxDescriptionLength = 255

type descriptionError struct {
	reason string
}

func (e descriptionError) Error() string {
	return "Invalid input for description. Reason: " + e.reason + "."
}

func parseDescription(raw json.RawMessage) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	var description string
	if !decodeCreateField(raw, &description) {
		return nil, descriptionError{
			reason: fmt.Sprintf("'%s' is not a valid string", pythonText(raw)),
		}
	}
	if utf8.RuneCountInString(description) > maxDescriptionLength {
		return nil, descriptionError{
			reason: fmt.Sprintf("'%s' exceeds maximum length of %d", description, maxDescriptionLength),
		}
	}
	return &description, nil
}

func writeDescriptionError(w http.ResponseWriter, err error) bool {
	var invalid descriptionError
	if !errors.As(err, &invalid) {
		return false
	}
	writeError(w, http.StatusBadRequest, "HTTPBadRequest", invalid.Error())
	return true
}

package identity

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const maxPasswordChangeBytes = 64 * 1024

var errInvalidPasswordChange = errors.New("expected a user object with original_password and password strings")

func readPasswordChange(w http.ResponseWriter, r *http.Request) (string, string, error) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPasswordChangeBytes))
	var body map[string]json.RawMessage
	if err := decoder.Decode(&body); err != nil {
		return "", "", err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		if err == nil {
			err = errInvalidPasswordChange
		}
		return "", "", err
	}
	var user map[string]json.RawMessage
	if err := json.Unmarshal(body["user"], &user); err != nil || len(user) != 2 {
		return "", "", errInvalidPasswordChange
	}
	var originalPassword, newPassword *string
	if err := json.Unmarshal(user["original_password"], &originalPassword); err != nil || originalPassword == nil {
		return "", "", errInvalidPasswordChange
	}
	if err := json.Unmarshal(user["password"], &newPassword); err != nil || newPassword == nil {
		return "", "", errInvalidPasswordChange
	}
	return *originalPassword, *newPassword, nil
}

func (h handler) changePassword(w http.ResponseWriter, r *http.Request) {
	originalPassword, newPassword, err := readPasswordChange(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.writeError(w, r, http.StatusRequestEntityTooLarge, "The password change request is too large.")
			return
		}
		h.writeError(w, r, http.StatusBadRequest, "Expected a user object with original_password and password strings.")
		return
	}
	err = h.service.ChangePassword(pathParam(r, "userID"), originalPassword, newPassword)
	var disabled appidentity.UserDisabledError
	var invalid appidentity.ValidationError
	switch {
	case errors.Is(err, appidentity.ErrInvalidCredentials):
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
	case errors.As(err, &disabled):
		h.writeError(w, r, http.StatusUnauthorized, disabled.Error())
	case errors.As(err, &invalid):
		h.writeError(w, r, http.StatusBadRequest, invalid.Error())
	case err != nil:
		h.writeError(w, r, http.StatusInternalServerError, "Unable to change the password.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

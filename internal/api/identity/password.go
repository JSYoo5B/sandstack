package identity

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
)

const maxPasswordChangeBytes = 112 * 1024

var passwordChangeSchema = pyDict{
	{key: "type", value: "object"},
	{key: "properties", value: pyDict{
		{key: "original_password", value: stringSchema},
		{key: "password", value: stringSchema},
	}},
	{key: "required", value: []any{"original_password", "password"}},
	{key: "additionalProperties", value: false},
}

// https://github.com/openstack/keystone/blob/f6ee80e153b7309b04bca598846431fe9c4a7249/keystone/api/users.py#L367-L376
func (h handler) changePassword(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPasswordChangeBytes))
	if err != nil {
		h.writeError(w, r, http.StatusRequestEntityTooLarge, "The password change request is too large.")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	member, _ := readLegacyMember(w, r, "user")
	if err := legacyValidateObject(passwordChangeSchema, member); err != nil {
		h.writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	user := member.(*object)
	originalPassword, _ := user.values["original_password"].(string)
	newPassword, _ := user.values["password"].(string)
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

package identity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const (
	maxEC2CredentialRequestBytes = 64 * 1024
	malformedJSONMessage         = "Expecting to find valid JSON in request body. The server could not comply " +
		"with the request since it is either malformed or otherwise incorrect. The client is assumed to be in error."
	delegatedCredentialMessage = "You are not authorized to perform the requested action: " +
		"Delegated tokens cannot access credentials directly."
)

var errInvalidEC2CredentialRequest = errors.New("invalid EC2 credential request")

type ec2CredentialBody struct {
	UserID   string          `json:"user_id"`
	TenantID string          `json:"tenant_id"`
	Access   string          `json:"access"`
	Secret   string          `json:"secret"`
	TrustID  *string         `json:"trust_id"`
	Links    credentialLinks `json:"links"`
}

type ec2CredentialListLinks struct {
	Self     string  `json:"self"`
	Previous *string `json:"previous"`
	Next     *string `json:"next"`
}

func (h handler) ec2CredentialsPath(userID string) string {
	return identityPath + "/users/" + userID + "/credentials/OS-EC2"
}

func (h handler) createEC2Credential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	projectID, err := readEC2CredentialRequest(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.writeError(w, r, http.StatusRequestEntityTooLarge, "The EC2 credential request is too large.")
			return
		}
		h.writeError(w, r, http.StatusBadRequest, malformedJSONMessage)
		return
	}

	credential, err := h.service.CreateEC2Credential(token, pathParam(r, "userID"), projectID)
	if err != nil {
		missingProject := "None"
		if projectID != nil {
			missingProject = *projectID
		}
		h.writeEC2CredentialError(w, r, err, "identity:ec2_create_credential", missingProject)
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]ec2CredentialBody{
		"credential": h.ec2CredentialBody(r, credential),
	})
}

func (h handler) listEC2Credentials(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	credentials, err := h.service.ListEC2Credentials(token, pathParam(r, "userID"))
	if err != nil {
		h.writeEC2CredentialError(w, r, err, "identity:ec2_list_credentials", "")
		return
	}

	bodies := make([]ec2CredentialBody, 0, len(credentials))
	for _, credential := range credentials {
		bodies = append(bodies, h.ec2CredentialBody(r, credential))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Credentials []ec2CredentialBody    `json:"credentials"`
		Links       ec2CredentialListLinks `json:"links"`
	}{
		Credentials: bodies,
		Links:       ec2CredentialListLinks{Self: h.requestURL(r)},
	})
}

func (h handler) getEC2Credential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	credential, err := h.service.GetEC2Credential(token, pathParam(r, "userID"), pathParam(r, "credentialID"))
	if err != nil {
		h.writeEC2CredentialError(w, r, err, "identity:ec2_get_credential", "")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]ec2CredentialBody{
		"credential": h.ec2CredentialBody(r, credential),
	})
}

func (h handler) deleteEC2Credential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	err := h.service.DeleteEC2Credential(token, pathParam(r, "userID"), pathParam(r, "credentialID"))
	if err != nil {
		h.writeEC2CredentialError(w, r, err, "identity:ec2_delete_credential", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeEC2CredentialError(
	w http.ResponseWriter, r *http.Request, err error, action, projectID string,
) {
	switch {
	case errors.Is(err, appidentity.ErrInvalidToken):
		h.writeError(w, r, http.StatusUnauthorized, "A valid authentication token is required.")
	case errors.Is(err, appidentity.ErrForbidden):
		h.writeError(w, r, http.StatusForbidden,
			"You are not authorized to perform the requested action: "+action+".")
	case errors.Is(err, appidentity.ErrDelegatedCredentialAccess):
		h.writeError(w, r, http.StatusForbidden, delegatedCredentialMessage)
	case errors.Is(err, appidentity.ErrProjectNotFound):
		h.writeError(w, r, http.StatusNotFound, "Could not find project: "+projectID+".")
	case errors.Is(err, appidentity.ErrUserNotFound):
		h.writeError(w, r, http.StatusNotFound, "Could not find user: "+pathParam(r, "userID")+".")
	case errors.Is(err, appidentity.ErrEC2CredentialNotFound):
		digest := sha256.Sum256([]byte(pathParam(r, "credentialID")))
		h.writeError(w, r, http.StatusNotFound, "Could not find credential: "+hex.EncodeToString(digest[:])+".")
	default:
		h.writeError(w, r, http.StatusInternalServerError, "Unable to process the EC2 credential.")
	}
}

func (h handler) ec2CredentialBody(r *http.Request, credential domainidentity.EC2Credential) ec2CredentialBody {
	return ec2CredentialBody{
		UserID:   credential.UserID,
		TenantID: credential.ProjectID,
		Access:   credential.Access,
		Secret:   credential.Secret,
		Links: credentialLinks{
			Self: h.endpointURL(r, h.ec2CredentialsPath(credential.UserID)+"/"+credential.Access),
		},
	}
}

func readEC2CredentialRequest(w http.ResponseWriter, r *http.Request) (*string, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEC2CredentialRequestBytes))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var body map[string]json.RawMessage
	if err := decoder.Decode(&body); err != nil || body == nil {
		return nil, errInvalidEC2CredentialRequest
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, errInvalidEC2CredentialRequest
	}
	raw, present := body["tenant_id"]
	if !present || string(raw) == "null" {
		return nil, nil
	}
	var projectID string
	if err := json.Unmarshal(raw, &projectID); err != nil {
		return nil, errInvalidEC2CredentialRequest
	}
	return &projectID, nil
}

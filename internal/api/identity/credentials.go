package identity

import (
	"encoding/json"
	"net/http"

	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type credentialBody struct {
	ID        string       `json:"id"`
	UserID    string       `json:"user_id"`
	ProjectID string       `json:"project_id"`
	Type      string       `json:"type"`
	Blob      string       `json:"blob"`
	Links     projectLinks `json:"links"`
}

func (h handler) listCredentials(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	credentials, err := h.service.ListCredentials(token, domainidentity.CredentialFilter{
		UserIDs: query["user_id"],
		Types:   query["type"],
	})
	if err != nil {
		h.writeEC2CredentialError(w, r, err, "identity:list_credentials", "")
		return
	}
	bodies := make([]credentialBody, 0, len(credentials))
	for _, credential := range credentials {
		bodies = append(bodies, h.credentialBody(r, credential))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Credentials []credentialBody `json:"credentials"`
		Links       projectListLinks `json:"links"`
	}{Credentials: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getCredential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	credential, err := h.service.GetCredential(token, pathParam(r, "credentialID"))
	if err != nil {
		h.writeEC2CredentialError(w, r, err, "identity:get_credential", "")
		return
	}
	writeJSON(w, r, http.StatusOK, struct {
		Credential credentialBody `json:"credential"`
	}{Credential: h.credentialBody(r, credential)})
}

func (h handler) deleteCredential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteCredential(token, pathParam(r, "credentialID")); err != nil {
		h.writeEC2CredentialError(w, r, err, "identity:delete_credential", "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) credentialBody(r *http.Request, credential domainidentity.EC2Credential) credentialBody {
	id := credential.CredentialID()
	return credentialBody{
		ID:        id,
		UserID:    credential.UserID,
		ProjectID: credential.ProjectID,
		Type:      domainidentity.EC2CredentialType,
		Blob:      ec2Blob(credential),
		Links:     projectLinks{Self: h.endpointURL(r, identityPath+"/credentials/"+id)},
	}
}

func ec2Blob(credential domainidentity.EC2Credential) string {
	access, _ := json.Marshal(credential.Access)
	secret, _ := json.Marshal(credential.Secret)
	return `{"access": ` + string(access) + `, "secret": ` + string(secret) + `, "trust_id": null}`
}

package identity

import (
	"errors"
	"net/http"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

var (
	credentialProperties = []property{
		{name: "blob", schema: schema{types: []string{"string"}}},
		{name: "project_id", schema: schema{types: []string{"string", "null"}}},
		{name: "type", schema: schema{types: []string{"string"}}},
		{name: "user_id", schema: schema{types: []string{"string"}}},
	}

	credentialCreateSchema = credentialCreateRequest("blob", "type", "user_id")
	ec2CredentialSchema    = credentialCreateRequest("blob", "type", "user_id", "project_id")

	credentialUpdateSchema = schema{
		types: []string{"object"},
		properties: []property{{name: "credential", schema: schema{
			types:                []string{"object"},
			properties:           credentialProperties[:1],
			required:             []string{"blob"},
			additionalProperties: &closed,
			additionalFirst:      true,
		}}},
		required: []string{"credential"},
	}
)

func credentialCreateRequest(required ...string) schema {
	properties := append([]property{{name: "id", schema: schema{types: []string{"string"}}}}, credentialProperties...)
	return schema{
		types: []string{"object"},
		properties: []property{{name: "credential", schema: schema{
			types:      []string{"object"},
			properties: properties,
			required:   required,
		}}},
		required: []string{"credential"},
	}
}

func (h handler) listCredentials(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	query := requestQuery(r)
	credentials, page, err := h.service.ListCredentials(token, domainidentity.CredentialFilter{
		UserIDs: query["user_id"],
		Types:   query["type"],
	}, query.Get("limit"), appidentity.InexactListFilters(query, "user_id", "type")...)
	if err != nil {
		h.writeCredentialError(w, r, err, "identity:list_credentials")
		return
	}
	bodies := make([]map[string]any, 0, len(credentials))
	for _, credential := range credentials {
		bodies = append(bodies, h.credentialBody(r, credential))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Credentials []map[string]any `json:"credentials"`
		Links       projectListLinks `json:"links"`
		Truncated   bool             `json:"truncated,omitempty"`
	}{
		Credentials: bodies, Truncated: page.Truncated,
		Links: h.pageLinks(r, lastID(credentials, func(record domainidentity.CredentialRecord) string { return record.ID }), page),
	})
}

func (h handler) createCredential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	raw, message := readJSONObject(w, r)
	if message != "" {
		h.writeError(w, r, http.StatusBadRequest, message)
		return
	}
	requestSchema := credentialCreateSchema
	body := plain(raw).(map[string]any)
	if credential, _ := body["credential"].(map[string]any); credential["type"] == domainidentity.EC2CredentialType {
		requestSchema = ec2CredentialSchema
	}
	if detail, valid := requestSchema.validate(raw); !valid {
		h.writeError(w, r, http.StatusBadRequest, detail)
		return
	}
	created, err := h.service.CreateCredential(token, body)
	if err != nil {
		h.writeCredentialError(w, r, err, "identity:create_credential")
		return
	}
	writeJSON(w, r, http.StatusCreated, map[string]any{"credential": h.credentialBody(r, created)})
}

func (h handler) getCredential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	credential, err := h.service.GetCredential(token, pathParam(r, "credentialID"))
	if err != nil {
		h.writeCredentialError(w, r, err, "identity:get_credential")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"credential": h.credentialBody(r, credential)})
}

func (h handler) updateCredential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.bodyToken(w, r)
	if !ok {
		return
	}
	body, ok := h.readBody(w, r, credentialUpdateSchema)
	if !ok {
		return
	}
	credential, err := h.service.UpdateCredential(token, pathParam(r, "credentialID"), body)
	if err != nil {
		h.writeCredentialError(w, r, err, "identity:update_credential")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"credential": h.credentialBody(r, credential)})
}

func (h handler) deleteCredential(w http.ResponseWriter, r *http.Request) {
	token, ok := h.requireToken(w, r)
	if !ok {
		return
	}
	if err := h.service.DeleteCredential(token, pathParam(r, "credentialID")); err != nil {
		h.writeCredentialError(w, r, err, "identity:delete_credential")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) writeCredentialError(w http.ResponseWriter, r *http.Request, err error, action string) {
	if errors.Is(err, appidentity.ErrEC2CredentialsUnavailable) {
		h.writeError(w, r, http.StatusInternalServerError, "Unable to process the credential.")
		return
	}
	h.writeServiceError(w, r, err, action, "Unable to process the credential.")
}

func (h handler) credentialBody(r *http.Request, credential domainidentity.CredentialRecord) map[string]any {
	body := appidentity.CredentialTarget(credential)
	body["links"] = projectLinks{Self: h.endpointURL(r, identityPath+"/credentials/"+credential.ID)}
	return body
}

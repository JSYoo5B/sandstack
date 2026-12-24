package identity

import (
	"net/http"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	platformoauth1 "github.com/JSYoo5B/sandstack/internal/platform/oauth1"
	"github.com/go-chi/chi/v5"
)

const oauth1Path = identityPath + "/OS-OAUTH1"

var oauth1AuthorizeRoleSchema = pyDict{
	{key: "type", value: "object"},
	{key: "properties", value: pyDict{
		{key: "id", value: pyDict{
			{key: "type", value: "string"}, {key: "minLength", value: int64(1)},
			{key: "maxLength", value: int64(64)}, {key: "pattern", value: `^[a-zA-Z0-9-]+$`},
		}},
		{key: "name", value: pyDict{
			{key: "type", value: "string"}, {key: "minLength", value: int64(1)},
			{key: "maxLength", value: int64(255)}, {key: "pattern", value: `[\S]+`},
		}},
	}},
	{key: "minProperties", value: int64(1)},
	{key: "maxProperties", value: int64(1)},
	{key: "additionalProperties", value: false},
}

var oauth1AuthorizeSchema = pyDict{
	{key: "type", value: "array"}, {key: "items", value: oauth1AuthorizeRoleSchema},
}

func registerOAuth1(router chi.Router, h handler) {
	subject := router.With(h.checkSubject(appidentity.SubjectAlways))
	router.Post(oauth1Path+"/request_token", h.createOAuth1RequestToken)
	refusePostOnlyRead(router, oauth1Path+"/request_token")
	subject.Put(oauth1Path+"/authorize/{requestTokenID}", h.authorizeOAuth1RequestToken)
	router.Post(oauth1Path+"/access_token", h.createOAuth1AccessToken)
	refusePostOnlyRead(router, oauth1Path+"/access_token")
	collectionPath := identityPath + "/users/{userID}/OS-OAUTH1/access_tokens"
	memberPath := collectionPath + "/{accessTokenID}"
	getAndHead(subject, collectionPath, h.listOAuth1AccessTokens)
	getAndHead(subject, memberPath, h.getOAuth1AccessToken)
	router.Delete(memberPath, h.deleteOAuth1AccessToken)
	getAndHead(subject, memberPath+"/roles", h.listOAuth1AccessTokenRoles)
	getAndHead(subject, memberPath+"/roles/{roleID}", h.getOAuth1AccessTokenRole)
}

func (h handler) createOAuth1RequestToken(w http.ResponseWriter, r *http.Request) {
	proof := h.oauth1Proof(r, platformoauth1.RequestToken)
	err := proof.ReadError
	if err == nil && proof.ConsumerID == "" {
		err = missingOAuth1Parameter("oauth_consumer_key")
	}
	projectID := r.Header.Get("Requested-Project-Id")
	if err == nil && projectID == "" {
		err = missingOAuth1Parameter("Requested-Project-Id")
	}
	var token domainidentity.OAuth1RequestToken
	if err == nil {
		token, err = h.service.CreateOAuth1RequestToken(projectID, proof)
	}
	if err != nil {
		h.writeServiceError(w, r, err, "", "Unable to create an OAuth1 request token.")
		return
	}
	writeOAuth1FormToken(w, token.ID, token.Secret, token.ExpiresAt)
}

func (h handler) authorizeOAuth1RequestToken(w http.ResponseWriter, r *http.Request) {
	raw, readCheck := readLegacyMemberDefault(w, r, "roles", []any{})
	items, _ := raw.([]any)
	roles := make([]appidentity.OAuth1Role, 0, len(items))
	for _, item := range items {
		body, ok := item.(*object)
		if !ok {
			continue
		}
		id, _ := body.values["id"].(string)
		name, _ := body.values["name"].(string)
		roles = append(roles, appidentity.OAuth1Role{ID: id, Name: name})
	}
	verifier, err := h.service.AuthorizeOAuth1RequestToken(
		authToken(r), pathParam(r, "requestTokenID"), roles, func() error {
			if readCheck != nil {
				return readCheck()
			}
			return legacyValidateArray(oauth1AuthorizeSchema, raw)
		},
	)
	if err != nil {
		h.writeServiceError(w, r, err, "identity:authorize_request_token", "Unable to authorize the OAuth1 request token.")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"token": map[string]string{"oauth_verifier": verifier}})
}

func (h handler) createOAuth1AccessToken(w http.ResponseWriter, r *http.Request) {
	proof := h.oauth1Proof(r, platformoauth1.AccessToken)
	err := proof.ReadError
	for _, field := range []struct{ name, value string }{
		{"oauth_consumer_key", proof.ConsumerID}, {"oauth_token", proof.TokenID}, {"oauth_verifier", proof.Verifier},
	} {
		if err == nil && field.value == "" {
			err = missingOAuth1Parameter(field.name)
		}
	}
	var token domainidentity.OAuth1AccessToken
	if err == nil {
		token, err = h.service.CreateOAuth1AccessToken(proof)
	}
	if err != nil {
		h.writeServiceError(w, r, err, "", "Unable to create an OAuth1 access token.")
		return
	}
	writeOAuth1FormToken(w, token.ID, token.Secret, token.ExpiresAt)
}

func writeOAuth1FormToken(w http.ResponseWriter, id, secret string, expiresAt time.Time) {
	body := "oauth_token=" + id + "&oauth_token_secret=" + secret
	if !expiresAt.IsZero() {
		body += "&oauth_expires_at=" + expiresAt.UTC().Format(tokenTimeLayout)
	}
	w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte(body))
}

func missingOAuth1Parameter(name string) error {
	return appidentity.ValidationError{Message: "Expecting to find " + name + " in request." + clientErrorSuffix}
}

func (h handler) listOAuth1AccessTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := h.service.ListOAuth1AccessTokens(authToken(r), pathParam(r, "userID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_access_tokens", "Unable to list OAuth1 access tokens.")
		return
	}
	bodies := make([]oauth1AccessTokenBody, 0, len(tokens))
	for _, token := range tokens {
		bodies = append(bodies, h.oauth1AccessTokenBody(r, token))
	}
	writeJSON(w, r, http.StatusOK, struct {
		Tokens []oauth1AccessTokenBody `json:"access_tokens"`
		Links  projectListLinks        `json:"links"`
	}{bodies, projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getOAuth1AccessToken(w http.ResponseWriter, r *http.Request) {
	token, err := h.service.GetOAuth1AccessToken(authToken(r), pathParam(r, "userID"), pathParam(r, "accessTokenID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_access_token", "Unable to read the OAuth1 access token.")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"access_token": h.oauth1AccessTokenBody(r, token)})
}

func (h handler) deleteOAuth1AccessToken(w http.ResponseWriter, r *http.Request) {
	err := h.service.DeleteOAuth1AccessToken(authToken(r), pathParam(r, "userID"), pathParam(r, "accessTokenID"))
	h.writeNoContent(w, r, err, "identity:ec2_delete_credential")
}

func (h handler) listOAuth1AccessTokenRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := h.service.ListOAuth1AccessTokenRoles(authToken(r), pathParam(r, "userID"), pathParam(r, "accessTokenID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:list_access_token_roles", "Unable to list OAuth1 access token roles.")
		return
	}
	bodies := make([]map[string]any, 0, len(roles))
	for _, role := range roles {
		bodies = append(bodies, h.oauth1RoleBody(r, role))
	}
	writeJSON(w, r, http.StatusOK, roleList{Roles: bodies, Links: projectListLinks{Self: h.requestURL(r)}})
}

func (h handler) getOAuth1AccessTokenRole(w http.ResponseWriter, r *http.Request) {
	role, err := h.service.GetOAuth1AccessTokenRole(authToken(r), pathParam(r, "userID"),
		pathParam(r, "accessTokenID"), pathParam(r, "roleID"))
	if err != nil {
		h.writeServiceError(w, r, err, "identity:get_access_token_role", "Unable to read the OAuth1 access token role.")
		return
	}
	writeJSON(w, r, http.StatusOK, roleResponse{Role: h.oauth1RoleBody(r, role)})
}

func (h handler) oauth1RoleBody(r *http.Request, role domainidentity.RoleRecord) map[string]any {
	body := h.roleBody(r, role)
	delete(body, "description")
	delete(body, "enabled")
	return body
}

type oauth1AccessTokenBody struct {
	ID         string            `json:"id"`
	UserID     string            `json:"authorizing_user_id"`
	ConsumerID string            `json:"consumer_id"`
	ProjectID  string            `json:"project_id"`
	ExpiresAt  *string           `json:"expires_at"`
	Links      map[string]string `json:"links"`
}

func (h handler) oauth1AccessTokenBody(r *http.Request, token domainidentity.OAuth1AccessToken) oauth1AccessTokenBody {
	path := identityPath + "/users/" + token.UserID + "/OS-OAUTH1/access_tokens/" + token.ID
	var expiresAt *string
	if !token.ExpiresAt.IsZero() {
		text := token.ExpiresAt.UTC().Format(tokenTimeLayout)
		expiresAt = &text
	}
	return oauth1AccessTokenBody{
		ID: token.ID, UserID: token.UserID, ConsumerID: token.ConsumerID, ProjectID: token.ProjectID,
		ExpiresAt: expiresAt, Links: map[string]string{
			"self": h.endpointURL(r, path), "roles": h.endpointURL(r, path+"/roles"),
		},
	}
}

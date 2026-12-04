package identity

import (
	"errors"
	"mime"
	"net/http"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

type tokenResponse struct {
	Token tokenBody `json:"token"`
}

type tokenBody struct {
	AuditIDs  []string         `json:"audit_ids"`
	Methods   []string         `json:"methods"`
	IssuedAt  string           `json:"issued_at"`
	ExpiresAt string           `json:"expires_at"`
	User      tokenUser        `json:"user"`
	Project   *scopedResource  `json:"project,omitempty"`
	IsDomain  *bool            `json:"is_domain,omitempty"`
	Roles     []namedResource  `json:"roles,omitempty"`
	Catalog   []catalogService `json:"catalog,omitempty"`

	ApplicationCredential *tokenApplicationCredential `json:"application_credential,omitempty"`
}

type tokenApplicationCredential struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Restricted bool   `json:"restricted"`
}

type namedResource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type scopedResource struct {
	namedResource
	Domain namedResource `json:"domain"`
}

type tokenUser struct {
	scopedResource
	PasswordExpiresAt *time.Time `json:"password_expires_at"`
}

func (h handler) issueToken(w http.ResponseWriter, r *http.Request) {
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			h.writeError(w, r, http.StatusUnsupportedMediaType, "Expected an application/json request.")
			return
		}
	}
	grant, err := readTokenRequest(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		var incompleteScope incompleteScopeError
		switch {
		case errors.As(err, &tooLarge):
			h.writeError(w, r, http.StatusRequestEntityTooLarge, "The authentication request is too large.")
		case errors.Is(err, errScopedApplicationCredentialAuth):
			h.writeAuthenticationError(w, r,
				"Error authenticating with application credential: Application credentials cannot request a scope.")
		case errors.Is(err, errAmbiguousTokenScope):
			h.writeError(w, r, http.StatusBadRequest,
				"Expecting to find system, project, domain, OS-TRUST:trust or unscoped in scope. "+
					"The server could not comply with the request since it is either malformed or otherwise incorrect. "+
					"The client is assumed to be in error.")
		case errors.As(err, &incompleteScope):
			h.writeError(w, r, http.StatusBadRequest,
				"Invalid input for field scope/"+incompleteScope.field+": id or name must be present.")
		case errors.Is(err, errMissingTrustID):
			h.writeError(w, r, http.StatusBadRequest, "Expecting to find trust_id in trust. "+
				"The server could not comply with the request since it is either malformed or otherwise incorrect. "+
				"The client is assumed to be in error.")
		default:
			h.writeError(w, r, http.StatusBadRequest,
				"Expected a password, token, or application credential authentication request.")
		}
		return
	}

	var token domainidentity.Token
	if grant.password != nil {
		token, err = h.service.Authenticate(*grant.password)
	} else if grant.token != nil {
		token, err = h.service.AuthenticateToken(*grant.token)
	} else {
		token, err = h.service.AuthenticateApplicationCredential(*grant.applicationCredential)
	}
	switch {
	case errors.Is(err, appidentity.ErrEmptySubjectToken):
		h.writeError(w, r, http.StatusNotFound, "No token in the request")
		return
	case errors.Is(err, appidentity.ErrSubjectTokenNotFound):
		h.writeError(w, r, http.StatusNotFound, tokenValidationFailed)
		return
	case errors.Is(err, appidentity.ErrDelegatedToken):
		h.writeError(w, r, http.StatusForbidden, "Using a delegated token to create another token is not allowed.")
		return
	case errors.Is(err, appidentity.ErrInvalidCredentials), errors.Is(err, appidentity.ErrNoProjectAccess):
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
		return
	case errors.Is(err, appidentity.ErrApplicationCredentialNotFound):
		h.writeError(w, r, http.StatusNotFound,
			"Could not find Application Credential: "+grant.applicationCredential.ID+".")
		return
	case err != nil:
		h.writeError(w, r, http.StatusInternalServerError, "Unable to issue an authentication token.")
		return
	}

	w.Header().Set("X-Subject-Token", token.ID)
	writeJSON(w, r, http.StatusCreated, h.describeToken(r, token))
}

func (h handler) describeToken(r *http.Request, token domainidentity.Token) tokenResponse {
	user, project := token.Fixture.User, token.Fixture.Project
	response := tokenResponse{Token: tokenBody{
		AuditIDs:  []string{token.AuditID},
		Methods:   []string{"password"},
		IssuedAt:  tokenTime(token.IssuedAt),
		ExpiresAt: tokenTime(token.ExpiresAt),
		User: tokenUser{scopedResource: scopedResource{
			namedResource: namedResource{ID: user.ID, Name: user.Name},
			Domain:        namedResource{ID: user.Domain.ID, Name: user.Domain.Name},
		}},
	}}
	if !token.Unscoped {
		isDomain := false
		response.Token.Project = &scopedResource{
			namedResource: namedResource{ID: project.ID, Name: project.Name},
			Domain:        namedResource{ID: project.Domain.ID, Name: project.Domain.Name},
		}
		response.Token.IsDomain = &isDomain
		response.Token.Roles = make([]namedResource, 0, len(token.Roles))
		for _, role := range token.Roles {
			response.Token.Roles = append(response.Token.Roles, namedResource{ID: role.ID, Name: role.Name})
		}
		if !r.URL.Query().Has("nocatalog") {
			response.Token.Catalog = h.catalog(r, project.ID)
		}
	}
	if token.AuditChainID != "" {
		response.Token.AuditIDs = append(response.Token.AuditIDs, token.AuditChainID)
		response.Token.Methods = []string{"token", "password"}
	}
	if credential := token.ApplicationCredential; credential != nil {
		response.Token.Methods = []string{"application_credential"}
		response.Token.ApplicationCredential = &tokenApplicationCredential{
			ID: credential.ID, Name: credential.Name, Restricted: credential.Restricted(),
		}
	}

	return response
}

const tokenTimeLayout = "2006-01-02T15:04:05.000000Z"

func tokenTime(at time.Time) string {
	return at.UTC().Truncate(time.Second).Format(tokenTimeLayout)
}

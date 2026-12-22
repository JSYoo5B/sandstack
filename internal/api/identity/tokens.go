package identity

import (
	"errors"
	"net/http"
	"time"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	platformoauth1 "github.com/JSYoo5B/sandstack/internal/platform/oauth1"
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
	Domain    *namedResource   `json:"domain,omitempty"`
	Project   *scopedResource  `json:"project,omitempty"`
	System    *systemScope     `json:"system,omitempty"`
	IsDomain  *bool            `json:"is_domain,omitempty"`
	Trust     *tokenTrust      `json:"OS-TRUST:trust,omitempty"`
	Roles     []map[string]any `json:"roles,omitempty"`
	Catalog   []catalogService `json:"catalog,omitempty"`

	ApplicationCredential *tokenApplicationCredential `json:"application_credential,omitempty"`
	OAuth1                *tokenOAuth1                `json:"OS-OAUTH1,omitempty"`
	ServiceProviders      []tokenServiceProvider      `json:"service_providers,omitempty"`
}

type tokenServiceProvider struct {
	ID      string `json:"id"`
	AuthURL string `json:"auth_url"`
	SPURL   string `json:"sp_url"`
}

type tokenOAuth1 struct {
	AccessTokenID string `json:"access_token_id"`
	ConsumerID    string `json:"consumer_id"`
}

type tokenTrust struct {
	ID            string     `json:"id"`
	TrustorUser   resourceID `json:"trustor_user"`
	TrusteeUser   resourceID `json:"trustee_user"`
	Impersonation bool       `json:"impersonation"`
}

type resourceID struct {
	ID string `json:"id"`
}

type federatedToken struct {
	Groups           []resourceID `json:"groups"`
	IdentityProvider resourceID   `json:"identity_provider"`
	Protocol         resourceID   `json:"protocol"`
}

type systemScope struct {
	All bool `json:"all"`
}

type tokenApplicationCredential struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Restricted  bool             `json:"restricted"`
	AccessRules []accessRuleBody `json:"access_rules,omitempty"`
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
	PasswordExpiresAt any             `json:"password_expires_at,omitempty"`
	Federation        *federatedToken `json:"OS-FEDERATION,omitempty"`
}

func (h handler) issueToken(w http.ResponseWriter, r *http.Request) {
	grant, err := readTokenRequest(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		var incompleteScope incompleteScopeError
		var unsupported unsupportedAuthMethodError
		switch {
		case errors.As(err, &tooLarge):
			h.writeError(w, r, http.StatusRequestEntityTooLarge, "The authentication request is too large.")
		case errors.Is(err, errScopedApplicationCredentialAuth):
			h.writeAuthenticationError(w, r,
				"Error authenticating with application credential: Application credentials cannot request a scope.")
		case errors.As(err, &unsupported):
			h.writeUnsupportedAuthMethod(w, r, unsupported.Error())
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

	request := appidentity.AuthenticationRequest{
		Methods: grant.methods, Scope: &grant.scope,
		Password: grant.password, Token: grant.token, ApplicationCredential: grant.applicationCredential,
		ApplicationCredentialContext: grant.credentialContext,
		ReceiptID:                    r.Header.Get("Openstack-Auth-Receipt"),
	}
	if grant.oauth1 {
		proof := h.oauth1Proof(r, platformoauth1.ProtectedResource)
		request.OAuth1, request.OAuth1Scope = &proof, &grant.oauth1Scope
	}
	token, err := h.service.AuthenticateMethods(request)
	var authentication appidentity.AuthenticationError
	var insufficient appidentity.InsufficientAuthMethodsError
	switch {
	case errors.As(err, &insufficient):
		receipt, receiptErr := h.service.IssueAuthReceipt(insufficient.UserID, insufficient.Methods)
		if receiptErr != nil {
			h.writeServiceError(w, r, receiptErr, "", "Unable to issue an authentication receipt.")
			return
		}
		h.writeAuthReceipt(w, r, receipt)
		return
	case errors.As(err, &authentication):
		h.writeError(w, r, http.StatusUnauthorized, authentication.Error())
		return
	case errors.Is(err, appidentity.ErrEmptySubjectToken):
		h.writeError(w, r, http.StatusNotFound, "No token in the request")
		return
	case errors.Is(err, appidentity.ErrSubjectTokenNotFound):
		h.writeError(w, r, http.StatusNotFound, tokenValidationFailed)
		return
	case errors.Is(err, appidentity.ErrDelegatedToken):
		h.writeServiceError(w, r, appidentity.ForbiddenActionError{
			Action: "Using a delegated token to create another token is not allowed.",
		}, "", unexpectedMessage)
		return
	case errors.Is(err, appidentity.ErrInvalidCredentials), errors.Is(err, appidentity.ErrNoProjectAccess):
		h.writeError(w, r, http.StatusUnauthorized, unauthorizedMessage)
		return
	case errors.Is(err, appidentity.ErrApplicationCredentialNotFound):
		h.writeError(w, r, http.StatusNotFound,
			"Could not find Application Credential: "+grant.applicationCredential.ID+".")
		return
	case err != nil:
		h.writeServiceError(w, r, err, "", "Unable to issue an authentication token.")
		return
	}

	w.Header().Set("X-Subject-Token", token.ID)
	writeJSON(w, r, http.StatusCreated, h.describeToken(r, token))
}

func (h handler) describeToken(r *http.Request, token domainidentity.Token) tokenResponse {
	user := token.User
	response := tokenResponse{Token: tokenBody{
		AuditIDs:  []string{token.AuditID},
		Methods:   token.Methods,
		IssuedAt:  tokenTime(token.IssuedAt),
		ExpiresAt: tokenTime(token.ExpiresAt),
		User: tokenUser{scopedResource: scopedResource{
			namedResource: namedResource{ID: user.ID, Name: user.Name},
			Domain:        namedResource{ID: user.Domain.ID, Name: user.Domain.Name},
		}, PasswordExpiresAt: token.PasswordExpiresAt},
	}}
	if federation := token.Federation; federation != nil {
		groups := make([]resourceID, 0, len(federation.GroupIDs))
		for _, id := range federation.GroupIDs {
			groups = append(groups, resourceID{ID: id})
		}
		response.Token.User.PasswordExpiresAt = nil
		response.Token.User.Federation = &federatedToken{
			Groups:           groups,
			IdentityProvider: resourceID{ID: federation.IdentityProviderID},
			Protocol:         resourceID{ID: federation.ProtocolID},
		}
	}
	if token.AuditChainID != "" {
		response.Token.AuditIDs = append(response.Token.AuditIDs, token.AuditChainID)
	}
	switch {
	case token.System:
		response.Token.System = &systemScope{All: true}
	case token.Domain != nil:
		response.Token.Domain = &namedResource{ID: token.Domain.ID, Name: token.Domain.Name}
	case token.Project != nil:
		isDomain := false
		project := token.Project
		response.Token.Project = &scopedResource{
			namedResource: namedResource{ID: project.ID, Name: project.Name},
			Domain:        namedResource{ID: project.Domain.ID, Name: project.Domain.Name},
		}
		if token.TrustProject != nil {
			// Native trust rendering uses the trust project's ID/name, while
			// project_domain and catalog scope retain the raw token project.
			response.Token.Project.namedResource = namedResource{
				ID: token.TrustProject.ID, Name: token.TrustProject.Name,
			}
		}
		if token.Trust == nil {
			response.Token.IsDomain = &isDomain
		}
	}
	if trust := token.Trust; trust != nil {
		response.Token.Trust = &tokenTrust{
			ID:            trust.ID,
			TrustorUser:   resourceID{ID: trust.TrustorUserID},
			TrusteeUser:   resourceID{ID: trust.TrusteeUserID},
			Impersonation: trust.Impersonation,
		}
	}
	if !token.Unscoped() {
		response.Token.Roles = make([]map[string]any, 0, len(token.Roles))
		for _, role := range token.Roles {
			response.Token.Roles = append(response.Token.Roles, map[string]any{"id": role.ID, "name": role.Name})
		}
		if token.Trust != nil {
			response.Token.Roles = response.Token.Roles[:0]
			for _, role := range token.TrustRoles {
				response.Token.Roles = append(response.Token.Roles, appidentity.RoleTarget(role))
			}
		}
		if !r.URL.Query().Has("nocatalog") {
			projectID := ""
			if token.Project != nil {
				projectID = token.Project.ID
			}
			response.Token.Catalog = h.catalog(r, h.service.Catalog(token.User.ID, projectID))
		}
	}
	if credential := token.ApplicationCredential; credential != nil {
		response.Token.ApplicationCredential = &tokenApplicationCredential{
			ID: credential.ID, Name: credential.Name, Restricted: credential.Restricted(),
			AccessRules: accessRuleBodies(credential.AccessRules),
		}
	}
	if oauth1 := token.OAuth1; oauth1 != nil {
		response.Token.OAuth1 = &tokenOAuth1{AccessTokenID: oauth1.AccessTokenID, ConsumerID: oauth1.ConsumerID}
	}
	// Keystone renders global discovery from current state, including for
	// existing, unscoped and nocatalog tokens; these are not token snapshots.
	for _, provider := range h.service.EnabledServiceProviders() {
		response.Token.ServiceProviders = append(response.Token.ServiceProviders, tokenServiceProvider{
			ID: provider.ID, AuthURL: provider.AuthURL, SPURL: provider.SPURL,
		})
	}
	return response
}

const tokenTimeLayout = "2006-01-02T15:04:05.000000Z"

func tokenTime(at time.Time) string {
	return at.UTC().Truncate(time.Second).Format(tokenTimeLayout)
}

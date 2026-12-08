package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
)

const maxTokenRequestBytes = 64 * 1024

var (
	errInvalidTokenRequest = errors.New(
		"expected a password, token, application credential, or OAuth1 request",
	)
	errScopedApplicationCredentialAuth = errors.New("application credentials cannot request a scope")
	errAmbiguousTokenScope             = errors.New("expected exactly one scope")
	errMissingTrustID                  = errors.New("trust scope needs an id")
)

type incompleteScopeError struct {
	field string
}

func (e incompleteScopeError) Error() string {
	return e.field + " scope needs an id or a name"
}

type tokenRequest struct {
	Auth struct {
		Identity struct {
			Methods  []string        `json:"methods"`
			OAuth1   json.RawMessage `json:"oauth1"`
			Password *struct {
				User struct {
					selectorRequest
					Password *string `json:"password"`
				} `json:"user"`
			} `json:"password"`
			ApplicationCredential *struct {
				ID     string           `json:"id"`
				Name   string           `json:"name"`
				Secret string           `json:"secret"`
				User   *selectorRequest `json:"user"`
			} `json:"application_credential"`
			Token *struct {
				ID *string `json:"id"`
			} `json:"token"`
		} `json:"identity"`
		Scope json.RawMessage `json:"scope"`
	} `json:"auth"`
}

type tokenGrant struct {
	password              *domainidentity.Credentials
	applicationCredential *domainidentity.ApplicationCredentialAuth
	token                 *domainidentity.TokenAuth
	oauth1                bool
	oauth1Scope           domainidentity.Scope
}

type selectorRequest struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Domain *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"domain"`
}

func readTokenRequest(w http.ResponseWriter, r *http.Request) (tokenGrant, error) {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTokenRequestBytes))
	decoder.DisallowUnknownFields()
	var request tokenRequest
	if err := decoder.Decode(&request); err != nil {
		return tokenGrant{}, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		if err == nil {
			err = errInvalidTokenRequest
		}
		return tokenGrant{}, err
	}

	identity := request.Auth.Identity
	if len(identity.Methods) != 1 {
		return tokenGrant{}, errInvalidTokenRequest
	}
	scope := bytes.TrimSpace(request.Auth.Scope)
	if len(scope) > 0 && scope[0] != '{' && scope[0] != '"' {
		return tokenGrant{}, errInvalidTokenRequest
	}
	switch identity.Methods[0] {
	case "password":
		if identity.Password == nil || identity.ApplicationCredential != nil ||
			identity.Token != nil || len(identity.OAuth1) > 0 {
			return tokenGrant{}, errInvalidTokenRequest
		}
		user := identity.Password.User
		if user.Password == nil || !user.valid() {
			return tokenGrant{}, errInvalidTokenRequest
		}
		requested, err := parseTokenScope(scope)
		if err != nil {
			return tokenGrant{}, err
		}
		return tokenGrant{password: &domainidentity.Credentials{
			User: user.selector(), Password: *user.Password, Scope: requested,
		}}, nil
	case "application_credential":
		credential := identity.ApplicationCredential
		if credential == nil || identity.Password != nil || identity.Token != nil || len(identity.OAuth1) > 0 {
			return tokenGrant{}, errInvalidTokenRequest
		}
		if len(scope) > 0 {
			return tokenGrant{}, errScopedApplicationCredentialAuth
		}
		auth := domainidentity.ApplicationCredentialAuth{ID: credential.ID, Secret: credential.Secret}
		if auth.ID == "" {
			if credential.Name == "" || credential.User == nil || !credential.User.valid() {
				return tokenGrant{}, errInvalidTokenRequest
			}
			auth.Name = credential.Name
			auth.User = credential.User.selector()
		}
		return tokenGrant{applicationCredential: &auth}, nil
	case "oauth1":
		if len(identity.OAuth1) == 0 || identity.Password != nil || identity.Token != nil ||
			identity.ApplicationCredential != nil {
			return tokenGrant{}, errInvalidTokenRequest
		}
		requested, err := parseTokenScope(scope)
		if err != nil {
			return tokenGrant{}, err
		}
		return tokenGrant{oauth1: true, oauth1Scope: requested}, nil
	case "token":
		if identity.Token == nil || identity.Token.ID == nil || identity.Password != nil ||
			identity.ApplicationCredential != nil || len(identity.OAuth1) > 0 {
			return tokenGrant{}, errInvalidTokenRequest
		}
		requested, err := parseTokenScope(scope)
		if err != nil {
			return tokenGrant{}, err
		}
		return tokenGrant{token: &domainidentity.TokenAuth{ID: *identity.Token.ID, Scope: requested}}, nil
	}
	return tokenGrant{}, errInvalidTokenRequest
}

func parseTokenScope(value json.RawMessage) (domainidentity.Scope, error) {
	if len(value) == 0 {
		return domainidentity.Scope{}, nil
	}
	var mode string
	if json.Unmarshal(value, &mode) == nil {
		if mode == "unscoped" {
			return domainidentity.Scope{Unscoped: true}, nil
		}
		return domainidentity.Scope{}, errInvalidTokenRequest
	}
	var scope map[string]json.RawMessage
	if json.Unmarshal(value, &scope) != nil {
		return domainidentity.Scope{}, errInvalidTokenRequest
	}
	if len(scope) != 1 {
		return domainidentity.Scope{}, errAmbiguousTokenScope
	}
	if _, unscoped := scope["unscoped"]; unscoped {
		return domainidentity.Scope{Unscoped: true}, nil
	}
	if raw, found := scope["domain"]; found {
		var domain struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &domain) != nil {
			return domainidentity.Scope{}, errInvalidTokenRequest
		}
		if domain.ID == "" && domain.Name == "" {
			return domainidentity.Scope{}, incompleteScopeError{field: "domain"}
		}
		return domainidentity.Scope{Domain: domainidentity.Selector{ID: domain.ID, Name: domain.Name}}, nil
	}
	if raw, found := scope["system"]; found {
		var system map[string]json.RawMessage
		if json.Unmarshal(raw, &system) != nil || system == nil {
			return domainidentity.Scope{}, errInvalidTokenRequest
		}
		return domainidentity.Scope{System: true}, nil
	}
	if raw, found := scope["OS-TRUST:trust"]; found {
		var trust struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &trust) != nil {
			return domainidentity.Scope{}, errInvalidTokenRequest
		}
		if trust.ID == "" {
			return domainidentity.Scope{}, errMissingTrustID
		}
		return domainidentity.Scope{TrustID: trust.ID}, nil
	}
	raw, found := scope["project"]
	if !found {
		return domainidentity.Scope{}, errAmbiguousTokenScope
	}
	var project selectorRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&project) != nil {
		return domainidentity.Scope{}, errInvalidTokenRequest
	}
	if project.ID == "" && project.Name == "" {
		return domainidentity.Scope{}, incompleteScopeError{field: "project"}
	}
	if !project.valid() {
		return domainidentity.Scope{}, errInvalidTokenRequest
	}
	return domainidentity.Scope{Project: project.selector()}, nil
}

func (r selectorRequest) valid() bool {
	if r.ID != "" {
		return r.Name == "" && r.Domain == nil
	}
	return r.Name != "" && r.Domain != nil && (r.Domain.ID != "") != (r.Domain.Name != "")
}

func (r selectorRequest) selector() domainidentity.Selector {
	selector := domainidentity.Selector{ID: r.ID, Name: r.Name}
	if r.Domain != nil {
		selector.DomainID = r.Domain.ID
		selector.DomainName = r.Domain.Name
	}
	return selector
}

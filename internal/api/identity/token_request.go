package identity

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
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
		Identity map[string]json.RawMessage `json:"identity"`
		Scope    json.RawMessage            `json:"scope"`
	} `json:"auth"`
}

type passwordProofRequest struct {
	User struct {
		selectorRequest
		Password *string `json:"password"`
	} `json:"user"`
}

type applicationCredentialProofRequest struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Secret string           `json:"secret"`
	User   *selectorRequest `json:"user"`
}

type tokenProofRequest struct {
	ID *string `json:"id"`
}

type unsupportedAuthMethodError struct{}

func (unsupportedAuthMethodError) Error() string {
	return "Attempted to authenticate with an unsupported method."
}

type tokenGrant struct {
	methods               []string
	scope                 domainidentity.Scope
	password              *domainidentity.Credentials
	applicationCredential *domainidentity.ApplicationCredentialAuth
	credentialContext     *appidentity.ApplicationCredentialContext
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
	body, err := lastValueBody(w, r, maxTokenRequestBytes)
	if err != nil {
		return tokenGrant{}, err
	}
	decoder := json.NewDecoder(body)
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
	var supplied []string
	if json.Unmarshal(identity["methods"], &supplied) != nil || supplied == nil {
		return tokenGrant{}, errInvalidTokenRequest
	}
	scope := bytes.TrimSpace(request.Auth.Scope)
	if len(scope) > 0 && scope[0] != '{' && scope[0] != '"' {
		return tokenGrant{}, errInvalidTokenRequest
	}
	grant := tokenGrant{methods: []string{}}
	for _, method := range supplied {
		if !slices.Contains(grant.methods, method) {
			grant.methods = append(grant.methods, method)
		}
	}
	// AuthInfo requires all listed payloads before checking loaded methods.
	for _, method := range grant.methods {
		if _, exists := identity[method]; !exists {
			return tokenGrant{}, errInvalidTokenRequest
		}
	}
	for _, method := range grant.methods {
		if !slices.Contains([]string{"password", "token", "application_credential", "oauth1", "ec2credential"}, method) {
			return tokenGrant{}, unsupportedAuthMethodError{}
		}
	}
	if slices.Contains(grant.methods, "application_credential") && len(scope) > 0 {
		return tokenGrant{}, errScopedApplicationCredentialAuth
	}
	requested, err := parseTokenScope(scope)
	if err != nil {
		return tokenGrant{}, err
	}
	grant.scope = requested
	for _, method := range grant.methods {
		switch method {
		case "password":
			var proof *passwordProofRequest
			if decodeTokenProof(identity[method], &proof) != nil || proof == nil ||
				proof.User.Password == nil || !proof.User.valid() {
				return tokenGrant{}, errInvalidTokenRequest
			}
			grant.password = &domainidentity.Credentials{
				User: proof.User.selector(), Password: *proof.User.Password, Scope: requested,
			}
		case "token":
			var proof *tokenProofRequest
			if decodeTokenProof(identity[method], &proof) != nil || proof == nil || proof.ID == nil {
				return tokenGrant{}, errInvalidTokenRequest
			}
			grant.token = &domainidentity.TokenAuth{ID: *proof.ID, Scope: requested}
		case "application_credential":
			var proof *applicationCredentialProofRequest
			if decodeTokenProof(identity[method], &proof) != nil || proof == nil {
				return tokenGrant{}, errInvalidTokenRequest
			}
			auth := domainidentity.ApplicationCredentialAuth{ID: proof.ID, Secret: proof.Secret}
			if auth.ID == "" {
				if proof.Name == "" || proof.User == nil || !proof.User.valid() {
					return tokenGrant{}, errInvalidTokenRequest
				}
				auth.Name, auth.User = proof.Name, proof.User.selector()
			}
			grant.applicationCredential = &auth
		case "oauth1":
			grant.oauth1, grant.oauth1Scope = true, requested
		}
	}
	if raw, present := identity["application_credential"]; present && !slices.Contains(grant.methods, "application_credential") {
		grant.credentialContext = parseUnlistedApplicationCredential(raw)
	}
	return grant, nil
}

// A receipt can contribute this method without a fresh credential proof.
// Preserve context for delayed extraction after proof and receipt validation;
// malformed unused payloads must not fail ordinary password authentication.
func parseUnlistedApplicationCredential(raw json.RawMessage) *appidentity.ApplicationCredentialContext {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	_ = decoder.Decode(&value) // The containing request was already valid JSON.
	context := &appidentity.ApplicationCredentialContext{}
	if object, ok := value.(map[string]any); ok {
		context.ID, context.IDPresent = object["id"]
		return context
	}
	switch typed := value.(type) {
	case []any:
		context.InvalidPayloadMessage = "list indices must be integers or slices, not str"
	case string:
		context.InvalidPayloadMessage = "string indices must be integers, not 'str'"
	default:
		kind := "NoneType"
		switch value.(type) {
		case bool:
			kind = "bool"
		case json.Number:
			kind = "int"
			if strings.ContainsAny(string(typed.(json.Number)), ".eE") {
				kind = "float"
			}
		}
		context.InvalidPayloadMessage = "'" + kind + "' object is not subscriptable"
	}
	return context
}

func decodeTokenProof(data json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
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

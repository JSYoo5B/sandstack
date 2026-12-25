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

const maxTokenRequestBytes = 112 * 1024

var (
	errScopedApplicationCredentialAuth = errors.New("application credentials cannot request a scope")
	nowhere                            = domainidentity.Selector{DomainID: "\x00"}
)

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
	proofErrors           map[string]error
}

func expecting(attribute, target string) error {
	return appidentity.ValidationError{
		Message: "Expecting to find " + attribute + " in " + target + "." + clientErrorSuffix,
	}
}

func readTokenObject(w http.ResponseWriter, r *http.Request) (*object, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTokenRequestBytes))
	if err != nil {
		return nil, err
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	body, message := readJSONObject(w, r)
	if message != "" {
		return nil, appidentity.ValidationError{Message: message}
	}
	return body, nil
}

func readTokenRequest(w http.ResponseWriter, r *http.Request) (tokenGrant, error) {
	body, err := readTokenObject(w, r)
	if err != nil {
		return tokenGrant{}, err
	}
	auth, present := body.get("auth")
	if present && auth != nil {
		if err := validateDraft(tokenIssueSchema, orderedInstance(auth)); err != nil {
			return tokenGrant{}, err
		}
		if err := checkAuthSelectors(auth.(*object)); err != nil {
			return tokenGrant{}, err
		}
	}
	if auth == nil {
		return tokenGrant{}, expecting("auth", "request body")
	}

	members := auth.(*object)
	identity := subObject(members, "identity")
	grant := tokenGrant{methods: []string{}, proofErrors: map[string]error{}}
	for _, method := range identity.values["methods"].([]any) {
		if name := method.(string); !slices.Contains(grant.methods, name) {
			grant.methods = append(grant.methods, name)
		}
	}
	// AuthInfo requires all listed payloads before checking loaded methods.
	for _, method := range grant.methods {
		if _, exists := identity.get(method); !exists {
			return tokenGrant{}, expecting(method, "identity")
		}
	}
	for _, method := range grant.methods {
		if !slices.Contains([]string{"password", "token", "application_credential", "oauth1", "ec2credential"}, method) {
			return tokenGrant{}, unsupportedAuthMethodError{}
		}
	}
	scope, scoped := members.get("scope")
	if slices.Contains(grant.methods, "application_credential") {
		if scoped {
			return tokenGrant{}, errScopedApplicationCredentialAuth
		}
		credential, err := parseApplicationCredentialProof(identity.values["application_credential"])
		if err != nil {
			return tokenGrant{}, err
		}
		grant.applicationCredential = &credential
		if err := checkNamedCredentialUser(identity.values["application_credential"].(*object)); err != nil {
			grant.proofErrors["application_credential"] = err
		}
	} else if scoped {
		if grant.scope, err = parseTokenScope(scope); err != nil {
			return tokenGrant{}, err
		}
	}
	for _, method := range grant.methods {
		switch method {
		case "password":
			credentials, err := parsePasswordProof(subObject(identity, method))
			if err != nil {
				grant.proofErrors[method] = err
			}
			credentials.Scope = grant.scope
			grant.password = &credentials
		case "token":
			id, _ := subObject(identity, method).values["id"].(string)
			grant.token = &domainidentity.TokenAuth{ID: id, Scope: grant.scope}
		case "oauth1":
			grant.oauth1, grant.oauth1Scope = true, grant.scope
		}
	}
	if value, listed := identity.get("application_credential"); listed &&
		!slices.Contains(grant.methods, "application_credential") {
		grant.credentialContext = parseUnlistedApplicationCredential(value)
	}
	return grant, nil
}

func subObject(parent *object, key string) *object {
	child, _ := parent.values[key].(*object)
	return child
}

func checkAuthSelectors(auth *object) error {
	missing := func(value *object, field string) error {
		if value == nil {
			return nil
		}
		_, hasID := value.get("id")
		_, hasName := value.get("name")
		if hasID || hasName {
			return nil
		}
		return appidentity.ValidationError{
			Message: "Invalid input for field " + field + ": id or name must be present.",
		}
	}
	if password := subObject(subObject(auth, "identity"), "password"); password != nil {
		if user := subObject(password, "user"); user != nil {
			if err := missing(user, "identity/password/user"); err != nil {
				return err
			}
			if err := missing(subObject(user, "domain"), "identity/password/user/domain"); err != nil {
				return err
			}
		}
	}
	scope := subObject(auth, "scope")
	if scope == nil {
		return nil
	}
	if project := subObject(scope, "project"); project != nil {
		if err := missing(project, "scope/project"); err != nil {
			return err
		}
		if err := missing(subObject(project, "domain"), "scope/project/domain"); err != nil {
			return err
		}
	}
	return missing(subObject(scope, "domain"), "scope/domain")
}

// looseText renders an unvalidated selector value; Python's falsy values are empty.
func looseText(parent *object, key string) string {
	switch value := parent.values[key].(type) {
	case nil:
		return ""
	case bool:
		if !value {
			return ""
		}
	}
	return pythonStr(parent.values[key])
}

// Keystone looks a domain, user or project up by name whenever one is given.
func domainReference(domain *object) (string, string) {
	if name := looseText(domain, "name"); name != "" {
		return "", name
	}
	return looseText(domain, "id"), ""
}

func namedSelector(value, domain *object) domainidentity.Selector {
	if name := looseText(value, "name"); name != "" {
		selector := domainidentity.Selector{Name: name}
		selector.DomainID, selector.DomainName = domainReference(domain)
		return selector
	}
	if id := looseText(value, "id"); id != "" {
		return domainidentity.Selector{ID: id}
	}
	return nowhere
}

func parsePasswordProof(payload *object) (domainidentity.Credentials, error) {
	credentials := domainidentity.Credentials{}
	if _, present := payload.get("user"); !present {
		return credentials, expecting("user", "None")
	}
	user := subObject(payload, "user")
	credentials.Password = looseText(user, "password")
	name := looseText(user, "name")
	if name == "" && looseText(user, "id") == "" {
		return credentials, expecting("id or name", "user")
	}
	domain := subObject(user, "domain")
	if name != "" {
		if domain == nil {
			return credentials, expecting("domain", "user")
		}
		if looseText(domain, "id") == "" && looseText(domain, "name") == "" {
			return credentials, expecting("id or name", "domain")
		}
	}
	credentials.User = namedSelector(user, domain)
	return credentials, nil
}

func parseApplicationCredentialProof(value any) (domainidentity.ApplicationCredentialAuth, error) {
	auth := domainidentity.ApplicationCredentialAuth{}
	payload, ok := value.(*object)
	if !ok {
		return auth, appidentity.ErrUnexpected
	}
	auth.Secret = looseText(payload, "secret")
	if auth.ID = looseText(payload, "id"); auth.ID != "" {
		return auth, nil
	}
	if auth.Name = looseText(payload, "name"); auth.Name == "" {
		return auth, expecting("name or ID", "application credential")
	}
	raw := payload.values["user"]
	user, ok := raw.(*object)
	if raw == nil || (ok && len(user.keys) == 0) {
		return auth, expecting("user", "application credential")
	}
	if !ok {
		return auth, appidentity.ErrUnexpected
	}
	if id := looseText(user, "id"); id != "" {
		auth.User = domainidentity.Selector{ID: id}
		// checkNamedCredentialUser refuses a name without a usable domain.
		if domain := subObject(user, "domain"); domain != nil && looseText(user, "name") != "" {
			auth.NamedUser = namedSelector(user, domain)
		}
		return auth, nil
	}
	if _, present := user.get("domain"); !present {
		return auth, expecting("domain", "user")
	}
	domain := subObject(user, "domain")
	if domain == nil {
		return auth, appidentity.ErrUnexpected
	}
	_, named := user.get("name")
	auth.UserNameMissing = !named
	auth.User = domainidentity.Selector{Name: looseText(user, "name")}
	auth.User.DomainID, auth.User.DomainName = domainReference(domain)
	return auth, nil
}

// checkNamedCredentialUser covers a user with both an ID and a name: Keystone
// resolves the scope by the ID, then the plugin looks the user up by name.
// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/auth/plugins/core.py#L150-L177
func checkNamedCredentialUser(payload *object) error {
	user := subObject(payload, "user")
	if looseText(payload, "id") != "" || looseText(user, "id") == "" || looseText(user, "name") == "" {
		return nil
	}
	if _, present := user.get("domain"); !present {
		return expecting("domain", "user")
	}
	domain := subObject(user, "domain")
	if domain == nil {
		return appidentity.ErrUnexpected
	}
	if looseText(domain, "id") == "" && looseText(domain, "name") == "" {
		return expecting("id or name", "domain")
	}
	return nil
}

// A receipt can contribute this method without a fresh credential proof.
// Preserve context for delayed extraction after proof and receipt validation;
// malformed unused payloads must not fail ordinary password authentication.
func parseUnlistedApplicationCredential(value any) *appidentity.ApplicationCredentialContext {
	context := &appidentity.ApplicationCredentialContext{}
	if payload, ok := value.(*object); ok {
		context.ID, context.IDPresent = payload.get("id")
		return context
	}
	switch typed := value.(type) {
	case []any:
		context.InvalidPayloadMessage = "list indices must be integers or slices, not str"
	case string:
		context.InvalidPayloadMessage = "string indices must be integers, not 'str'"
	default:
		kind := "NoneType"
		switch number := typed.(type) {
		case bool:
			kind = "bool"
		case json.Number:
			kind = "int"
			if strings.ContainsAny(string(number), ".eE") {
				kind = "float"
			}
		}
		context.InvalidPayloadMessage = "'" + kind + "' object is not subscriptable"
	}
	return context
}

var scopeKinds = []string{"project", "domain", "unscoped", "system", "OS-TRUST:trust"}

func parseTokenScope(value any) (domainidentity.Scope, error) {
	scope, isObject := value.(*object)
	text, _ := value.(string)
	// Keystone applies Python's "in" to a string scope, which matches substrings.
	has := func(kind string) bool {
		if isObject {
			_, present := scope.get(kind)
			return present
		}
		return strings.Contains(text, kind)
	}
	found := 0
	for _, kind := range scopeKinds {
		if has(kind) {
			found++
		}
	}
	switch {
	case found != 1:
		return domainidentity.Scope{}, expecting("system, project, domain, OS-TRUST:trust or unscoped", "scope")
	case has("system"):
		return domainidentity.Scope{System: true}, nil
	case has("unscoped"):
		return domainidentity.Scope{Unscoped: true}, nil
	case !isObject:
		return domainidentity.Scope{}, appidentity.ValidationError{
			Message: "string indices must be integers, not 'str'",
		}
	case has("project"):
		project := subObject(scope, "project")
		domain := subObject(project, "domain")
		if looseText(project, "name") != "" && domain == nil {
			return domainidentity.Scope{}, expecting("domain", "project")
		}
		return domainidentity.Scope{Project: namedSelector(project, domain)}, nil
	case has("domain"):
		selector := nowhere
		if id, name := domainReference(subObject(scope, "domain")); id != "" || name != "" {
			selector = domainidentity.Selector{ID: id, Name: name}
		}
		return domainidentity.Scope{Domain: selector}, nil
	}
	id := looseText(subObject(scope, "OS-TRUST:trust"), "id")
	if id == "" {
		return domainidentity.Scope{}, expecting("trust_id", "trust")
	}
	return domainidentity.Scope{TrustID: id}, nil
}

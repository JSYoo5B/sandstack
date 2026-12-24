package identity

import (
	"errors"
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	domainidentity "github.com/JSYoo5B/sandstack/internal/domain/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	"github.com/go-chi/chi/v5"
)

const (
	ec2TokensPath = identityPath + "/ec2tokens"
	s3TokensPath  = identityPath + "/s3tokens"
)

type signedTokenExchange func(string, func() (ec2sign.Object, error)) (domainidentity.Token, error)

func registerSignedTokens(router chi.Router, h handler) {
	router.HandleFunc(ec2TokensPath, h.ec2TokenEndpoint)
	router.HandleFunc(s3TokensPath, h.s3TokenEndpoint)
}

func (h handler) ec2TokenEndpoint(w http.ResponseWriter, r *http.Request) {
	h.signedTokenEndpoint(w, r, h.service.AuthenticateEC2, "identity:ec2tokens_validate", true)
}

func (h handler) s3TokenEndpoint(w http.ResponseWriter, r *http.Request) {
	h.signedTokenEndpoint(w, r, h.service.AuthenticateS3, "identity:s3tokens_validate", false)
}

func (h handler) signedTokenEndpoint(
	w http.ResponseWriter, r *http.Request, authenticate signedTokenExchange,
	action string, exposeTokenID bool,
) {
	// Keystone's global JSON checker runs before resource policy and method
	// dispatch, while the legacy credential extraction happens after policy.
	body, message := readJSONObject(w, r)
	if message != "" {
		h.writeError(w, r, http.StatusBadRequest, message)
		return
	}
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Allow", "GET, HEAD, POST, OPTIONS")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		return
	case http.MethodGet, http.MethodHead:
		w.Header().Set("Allow", "POST")
		writeJSON(w, r, http.StatusMethodNotAllowed,
			map[string]string{"message": "The method is not allowed for the requested URL."})
		return
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST, OPTIONS")
		writeJSON(w, r, http.StatusMethodNotAllowed,
			map[string]string{"message": "The method is not allowed for the requested URL."})
		return
	}
	if !h.acceptSubject(w, r, appidentity.SubjectAlways) {
		return
	}
	token, err := authenticate(authToken(r), func() (ec2sign.Object, error) {
		return signedExchangeCredentials(body)
	})
	if err != nil {
		if errors.Is(err, appidentity.ErrEC2AccessKeyNotFound) {
			h.writeError(w, r, http.StatusNotFound, "EC2 access key not found.")
		} else {
			h.writeServiceError(w, r, err, action, unexpectedMessage)
		}
		return
	}
	if exposeTokenID {
		w.Header().Set("X-Subject-Token", token.ID)
	}
	// Only the token endpoints read "nocatalog".
	// https://github.com/openstack/keystone/blob/bd7019c1d0638e43773ceeb05b8e4455e0201bc5/keystone/api/ec2tokens.py#L64-L78
	writeJSON(w, r, http.StatusOK, h.describeToken(r, token, true))
}

func signedExchangeCredentials(body *object) (ec2sign.Object, error) {
	if len(body.keys) == 0 {
		return nil, appidentity.ValidationError{Message: "request must include a request body"}
	}
	var selected any
	for _, key := range []string{"credentials", "credential", "ec2Credentials"} {
		value, _ := body.get(key)
		if legacyJSONTruthy(value) {
			selected = value
			break
		}
	}
	if selected == nil {
		return ec2sign.Object{}, nil
	}
	if credentials, ok := selected.(*object); ok {
		return signedExchangeValue(credentials).(ec2sign.Object), nil
	}
	// Preserve Python membership/indexing errors for truthy legacy wrappers.
	switch value := selected.(type) {
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok && text == "access" {
				return nil, appidentity.ValidationError{Message: "list indices must be integers or slices, not str"}
			}
		}
		return ec2sign.Object{}, nil
	case string:
		if strings.Contains(value, "access") {
			return nil, appidentity.ValidationError{Message: "string indices must be integers, not 'str'"}
		}
		return ec2sign.Object{}, nil
	case bool:
		return nil, appidentity.ValidationError{Message: "argument of type 'bool' is not iterable"}
	default:
		kind := "int"
		if strings.ContainsAny(pythonRepr(selected), ".eE") {
			kind = "float"
		}
		return nil, appidentity.ValidationError{Message: "argument of type '" + kind + "' is not iterable"}
	}
}

func signedExchangeValue(value any) any {
	switch value := value.(type) {
	case *object:
		fields := make(ec2sign.Object, 0, len(value.keys))
		for _, name := range value.keys {
			fields = append(fields, ec2sign.Field{Name: name, Value: signedExchangeValue(value.values[name])})
		}
		return fields
	case []any:
		items := make([]any, len(value))
		for index, item := range value {
			items[index] = signedExchangeValue(item)
		}
		return items
	default:
		return value
	}
}

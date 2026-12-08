package identity

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	appidentity "github.com/JSYoo5B/sandstack/internal/app/identity"
	"github.com/JSYoo5B/sandstack/internal/platform/ec2sign"
	"github.com/go-chi/chi/v5"
)

const ec2TokensPath = identityPath + "/ec2tokens"

func registerEC2Tokens(router chi.Router, h handler) {
	router.HandleFunc(ec2TokensPath, h.ec2TokenEndpoint)
}

func (h handler) ec2TokenEndpoint(w http.ResponseWriter, r *http.Request) {
	// Keystone's global JSON checker runs before resource policy and method
	// dispatch, while the legacy credential extraction happens after policy.
	body, message := readEC2ExchangeJSON(w, r)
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
	token, err := h.service.AuthenticateEC2(authToken(r), func() (ec2sign.Object, error) {
		return ec2ExchangeCredentials(body)
	})
	if err != nil {
		if errors.Is(err, appidentity.ErrEC2AccessKeyNotFound) {
			h.writeError(w, r, http.StatusNotFound, "EC2 access key not found.")
		} else {
			h.writeServiceError(w, r, err, "identity:ec2tokens_validate", unexpectedMessage)
		}
		return
	}
	w.Header().Set("X-Subject-Token", token.ID)
	writeJSON(w, r, http.StatusOK, h.describeToken(r, token))
}

// keystone/server/flask/request_processing/json_body.py at f6ee80e1
// validates every nonempty request body as an object before EC2 policy.
func readEC2ExchangeJSON(w http.ResponseWriter, r *http.Request) (*object, string) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		return nil, malformedJSONMessage
	}
	if len(data) == 0 {
		return &object{values: map[string]any{}}, ""
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		mediaType, _, _ := mime.ParseMediaType(contentType)
		if mediaType != "application/json" &&
			!(strings.HasPrefix(mediaType, "application/") && strings.HasSuffix(mediaType, "+json")) {
			return nil, "Expecting to find application/json in Content-Type header." + clientErrorSuffix
		}
	}
	data, err = decodeIdentityJSONBytes(data)
	if err != nil {
		return nil, malformedJSONMessage
	}
	value, err := decodeOrdered(data)
	if err != nil {
		return nil, malformedJSONMessage
	}
	body, ok := value.(*object)
	if !ok {
		return nil, malformedJSONMessage
	}
	return body, ""
}

func ec2ExchangeCredentials(body *object) (ec2sign.Object, error) {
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
		return ec2SigningValue(credentials).(ec2sign.Object), nil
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

func ec2SigningValue(value any) any {
	switch value := value.(type) {
	case *object:
		fields := make(ec2sign.Object, 0, len(value.keys))
		for _, name := range value.keys {
			fields = append(fields, ec2sign.Field{Name: name, Value: ec2SigningValue(value.values[name])})
		}
		return fields
	case []any:
		items := make([]any, len(value))
		for index, item := range value {
			items[index] = ec2SigningValue(item)
		}
		return items
	default:
		return value
	}
}

package keymanager

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/keymanager"
	"github.com/JSYoo5B/sandstack/internal/platform/pythontext"
)

type faultKind int

const (
	// aborted faults carry their description as it is.
	aborted faultKind = iota
	// issues are wrapped with the operation that raised them.
	issue
	failure
	refused
	// bare faults have a null description.
	bare
)

// fault is an error response. Descriptions never quote secret payloads.
type fault struct {
	status      int
	kind        faultKind
	description string
}

func (f *fault) Error() string { return http.StatusText(f.status) }

func abort(status int, description string) error {
	return &fault{status: status, description: description}
}

func raise(status int, message string) error {
	return &fault{status: status, kind: issue, description: message}
}

// undescribed is an exception that Pecan raises without a detail.
func undescribed(status int) error { return &fault{status: status, kind: bare} }

func unexpected() error { return &fault{status: http.StatusInternalServerError, kind: failure} }

// https://github.com/openstack/barbican/blob/a65b3799cde32cba7aadba1b3dc16861518636e6/barbican/api/__init__.py#L77-L116
func (f *fault) message(operation string) string {
	switch f.kind {
	case issue:
		return fmt.Sprintf("%s issue seen - %s.", operation, f.description)
	case failure:
		return operation + " failure seen - please contact site administrator."
	case refused:
		return operation + " attempt not allowed - please review your user/project privileges"
	default:
		return f.description
	}
}

var serviceFaults = []struct {
	cause error
	fault error
}{
	{app.ErrSecretNotFound, abort(http.StatusNotFound, "Secret not found.")},
	{app.ErrSecretHasPayload, abort(http.StatusConflict, "Secret already has data, cannot modify it.")},
	{app.ErrSecretHasConsumers, raise(http.StatusBadRequest, "Secret cannot be deleted as it has consumers.")},
	{app.ErrMetadatumExists, abort(http.StatusConflict, "Conflict. Key in request is already in the secret metadata")},
	{app.ErrMetadatumNotFound, abort(http.StatusNotFound, "Secret metadata not found.")},
	{app.ErrContainerNotFound, abort(http.StatusNotFound, "Secrets container not found.")},
	{app.ErrContainerSecretExists, abort(http.StatusConflict, "Conflict. A secret with that name and ID is already "+
		"stored in this container. The same secret can exist in a container as long as the name is unique.")},
	{app.ErrContainerSecretNotFound, abort(http.StatusNotFound, "Secret provided is not in the container")},
	{app.ErrConsumerNotFound, abort(http.StatusNotFound, "Consumer not found.")},
	{app.ErrConsumerOwnershipMismatch, abort(http.StatusForbidden,
		"Not Allowed. Sorry, only the creator of a consumer can delete it.")},
	{app.ErrOrderNotFound, abort(http.StatusNotFound, "Order not found.")},
	{app.ErrProjectQuotasNotFound, abort(http.StatusNotFound, "Project quotas not found.")},
	{app.ErrTransportKeyNotFound, abort(http.StatusNotFound, "Not Found. Transport Key not found.")},
	{app.ErrStorePluginNotFound, raise(http.StatusBadRequest,
		"No plugin was found that could support your request")},
	{app.ErrQuotaReached, raise(http.StatusForbidden, "Creation not allowed because a quota has been reached")},
}

func (c *call) fail(operation string, err error) {
	for _, known := range serviceFaults {
		if errors.Is(err, known.cause) {
			err = known.fault
			break
		}
	}
	var answer *fault
	if !errors.As(err, &answer) {
		answer = &fault{status: http.StatusInternalServerError, kind: failure}
	}
	writeFault(c.w, answer, operation)
}

func writeFault(w http.ResponseWriter, answer *fault, operation string) {
	body := struct {
		Code        int     `json:"code"`
		Title       string  `json:"title"`
		Description *string `json:"description"`
	}{Code: answer.status, Title: http.StatusText(answer.status)}
	if answer.kind != bare {
		description := answer.message(operation)
		body.Description = &description
	}
	writeJSON(w, answer.status, body)
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (c *call) json(status int, body any) error {
	writeJSON(c.w, status, body)
	return nil
}

func (c *call) noContent() error {
	c.w.WriteHeader(http.StatusNoContent)
	return nil
}

var jsonOnly = []string{"application/json"}

func acceptsContentType(r *http.Request, allowed []string) bool {
	mediaType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	return slices.Contains(allowed, strings.TrimSpace(mediaType))
}

func unsupportedContentType(allowed []string) error {
	return abort(http.StatusUnsupportedMediaType,
		"Unexpected content type. Expected content types are: "+reprList(allowed))
}

func reprList(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = pythontext.Repr(value)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// textOrNone prints an optional name as Python's str.format does.
func textOrNone(value *string) string {
	if value == nil {
		return "None"
	}
	return *value
}

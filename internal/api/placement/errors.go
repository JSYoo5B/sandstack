package placement

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	app "github.com/JSYoo5B/sandstack/internal/app/placement"
	"github.com/JSYoo5B/sandstack/internal/platform/webob"
)

// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/errors.py
const (
	codeUndefined            = "placement.undefined_code"
	codeInventoryInUse       = "placement.inventory.inuse"
	codeConcurrentUpdate     = "placement.concurrent_update"
	codeDuplicateName        = "placement.duplicate_name"
	codeProviderInUse        = "placement.resource_provider.inuse"
	codeCannotDeleteParent   = "placement.resource_provider.cannot_delete_parent"
	codeProviderNotFound     = "placement.resource_provider.not_found"
	codeQueryDuplicateKey    = "placement.query.duplicate_key"
	codeQueryBadValue        = "placement.query.bad_value"
	codeQueryMissingValue    = "placement.query.missing_value"
	generationAlreadyChanged = "Resource provider's generation already changed. " +
		"Please update the generation and try again."
)

// apiError is an HTTP error that a handler raises.
type apiError struct {
	status int
	detail string
	code   string
	allow  string
	// outside marks an error that no handler raised. The microversion layer
	// does not add a Vary header to it.
	outside bool
}

func (e *apiError) Error() string { return e.detail }

func badRequest(format string, args ...any) *apiError {
	return &apiError{status: http.StatusBadRequest, detail: fmt.Sprintf(format, args...)}
}

func conflict(format string, args ...any) *apiError {
	return &apiError{status: http.StatusConflict, detail: fmt.Sprintf(format, args...)}
}

func notFound(format string, args ...any) *apiError {
	return &apiError{status: http.StatusNotFound, detail: fmt.Sprintf(format, args...)}
}

func notAcceptable(detail string) *apiError {
	return &apiError{status: http.StatusNotAcceptable, detail: detail}
}

func (e *apiError) coded(code string) *apiError {
	e.code = code
	return e
}

// raised turns what an operation returned into the response to send. An
// application error that no handler caught is a missing resource.
func raised(err error) *apiError {
	var known *apiError
	if errors.As(err, &known) {
		return known
	}
	if errors.Is(err, app.ErrNotFound) {
		return &apiError{status: http.StatusNotFound, detail: err.Error(), outside: true}
	}
	return &apiError{status: http.StatusInternalServerError, detail: err.Error(), outside: true}
}

// write renders the error as WebOb does with Placement's JSON formatter.
//
// https://github.com/openstack/placement/blob/0f8123b47fc6948164ada868907497d12da890fb/placement/util.py#L94-L133
func (e *apiError) write(w http.ResponseWriter, r *http.Request, at version, requestID string) {
	if at != unknownVersion {
		w.Header().Set(versionHeader, serviceType+" "+at.String())
		if !e.outside {
			w.Header().Set("Vary", versionHeader)
		}
	}
	if e.allow != "" {
		w.Header().Set("Allow", e.allow)
	}
	render := func(escape func(string) string) string {
		return e.template(r, escape)
	}
	webob.WriteFormatted(w, r, e.status, render(func(text string) string { return text }), render(webob.EscapeHTML),
		func(message, _, title string) string {
			type entry struct {
				Status     int    `json:"status"`
				Title      string `json:"title"`
				Detail     string `json:"detail"`
				Code       string `json:"code,omitempty"`
				RequestID  string `json:"request_id"`
				MaxVersion string `json:"max_version,omitempty"`
				MinVersion string `json:"min_version,omitempty"`
			}
			described := entry{
				Status: e.status, Title: title, Detail: webob.StripTags(message), RequestID: requestID,
			}
			if at >= 23 {
				described.Code = codeUndefined
				if e.code != "" {
					described.Code = e.code
				}
			}
			if e.status == http.StatusNotAcceptable && at == unknownVersion {
				described.MaxVersion, described.MinVersion = maxVersion.String(), "1.0"
			}
			return string(encode(map[string][]entry{"errors": {described}}))
		})
}

// template fills in the body of WebOb's exception class for the status.
//
// https://github.com/Pylons/webob/blob/c0d70f985ff6f04dcc59822ca5216cfd0ada666c/src/webob/exc.py
func (e *apiError) template(r *http.Request, escape func(string) string) string {
	const separator = "<br /><br />\n"
	detail := escape(e.detail)
	switch e.status {
	case http.StatusMethodNotAllowed:
		return "The method " + escape(r.Method) + " is not allowed for this resource. " + separator + detail
	case http.StatusNotAcceptable:
		return "The resource could not be generated that was acceptable to your browser\n(content of type " +
			escape(strings.Join(r.Header.Values("Accept"), ",")) + ". " + separator + detail
	case http.StatusUnsupportedMediaType:
		contentType := r.Header.Get("Content-Type")
		if contentType == "" {
			contentType = "None"
		}
		return "The request media type " + escape(contentType) + " is not supported by this server.\n" +
			separator + detail
	}
	explanation := map[int]string{
		http.StatusBadRequest: "The server could not comply with the request since\r\n" +
			"it is either malformed or otherwise incorrect.\r\n",
		http.StatusForbidden: "Access was denied to this resource.",
		http.StatusNotFound:  "The resource could not be found.",
		http.StatusConflict:  "There was a conflict when trying to complete your request.",
		http.StatusInternalServerError: "The server has either erred or is incapable of performing\r\n" +
			"the requested operation.\r\n",
	}[e.status]
	return escape(explanation) + separator + detail + "\n\n"
}
